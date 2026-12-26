package httpapi_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/NandoSerrano85/Zentik/tracker/internal/testdb"
)

// A request that finds its issue locked by another does not wait without
// end, holding a connection and whoever queues behind it. It gives up after
// the store's limit, writes nothing, and says so in a way a caller can retry.
func TestARequestBehindALockGivesUpAndWritesNothing(t *testing.T) {
	h := newHarness(t)
	h.store.LockWait = 150 * time.Millisecond
	tm := h.team("Checkout")
	tm.newIssue("Locked by someone", map[string]any{"status": "ready", "priority": "high"})
	one := tm.agent("builder-1")

	ctx := context.Background()
	other, err := pgx.Connect(ctx, testdb.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close(ctx)
	holding, err := other.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var locked int
	if err := holding.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM issues WHERE title = 'Locked by someone' FOR UPDATE) held`).Scan(&locked); err != nil || locked == 0 {
		t.Fatalf("could not hold the issue's row: %d %v", locked, err)
	}

	for what, try := range map[string]func() reply{
		"a person's edit":  func() reply { return tm.patch("CHK-1", map[string]any{"version": 1, "priority": "low"}) },
		"an agent's claim": func() reply { return one.do("PUT", "/v1/agent/issues/CHK-1/claim", nil) },
	} {
		began := time.Now()
		r := try()
		if r.status != http.StatusServiceUnavailable || r.json(t)["error"].(map[string]any)["code"] != "busy" {
			t.Errorf("%s behind a lock: %d %s", what, r.status, r.body)
		}
		if waited := time.Since(began); waited > 3*time.Second {
			t.Errorf("%s waited %s for the lock", what, waited)
		}
	}
	if err := holding.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	// Nothing was written, and the same requests now go through.
	if got := tm.issue("CHK-1"); got["priority"] != "high" || got["status"] != "ready" || got["version"] != float64(1) {
		t.Fatalf("a request that gave up wrote: %v", got)
	}
	if r := tm.patch("CHK-1", map[string]any{"version": 1, "priority": "low"}); r.status != http.StatusOK {
		t.Errorf("after the lock went: %d %s", r.status, r.body)
	}
	one.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-1/claim", nil)
}
