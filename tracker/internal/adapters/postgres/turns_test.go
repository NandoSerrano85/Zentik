package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// Two requests that meet: one is held half way in a transaction of the
// test's own, the other is the program's, and it is seen to wait.

// meet runs first in a transaction, starts second, waits until the database
// says second waits for it, then runs rest and lets the transaction end. It
// gives back what second said. A second that did not wait fails the test.
func meet(t *testing.T, s *Store, ws, subject string, first func(*txStore) error, second func() error, rest func(*txStore) error) error {
	t.Helper()
	ctx := context.Background()
	done := make(chan error, 1)
	waited := false
	if err := actingAs(s, ws, subject, func(tx pgx.Tx) error {
		own := &txStore{ctx: ctx, tx: tx, ws: ws}
		if err := first(own); err != nil {
			return err
		}
		var pid int
		if err := tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
			return err
		}
		go func() { done <- second() }()
		for until := time.Now().Add(5 * time.Second); time.Now().Before(until) && !waited && len(done) == 0; time.Sleep(5 * time.Millisecond) {
			if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks l WHERE NOT l.granted AND $1 = ANY (pg_blocking_pids(l.pid)))`, pid).Scan(&waited); err != nil {
				return err
			}
		}
		return rest(own)
	}); err != nil {
		t.Fatal(err)
	}
	if !waited {
		t.Error("the second did not wait for the first")
	}
	return <-done
}

func kindOf(err error) domain.Kind {
	var e *domain.Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return -1
}

// opened gives an owner, and an agent that opens every project, with an
// issue nobody holds.
func opened(t *testing.T, s *Store) (*app.Service, split, app.Actor, app.AgentActor) {
	t.Helper()
	tn := fillSplit(t, s)
	svc := app.New(s, nil)
	owner, err := svc.ActorIn(context.Background(), domain.Identity{Subject: tn.owner}, "rls-"+strings.ReplaceAll(tn.ws, "-", "")[:20])
	if err != nil {
		t.Fatal(err)
	}
	agent, err := svc.AgentBySubject(context.Background(), tn.builder)
	if err != nil {
		t.Fatal(err)
	}
	return svc, tn, owner, agent
}

var nothingMore = func(*txStore) error { return nil }

// An agent that takes an issue as an owner closes its project to the agent
// ends without the issue, whichever of the two is first.
func TestAnAgentNeverKeepsAnIssueItLost(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	some := false
	loses := app.AccessChange{AllProjects: &some, Projects: []string{"PAY"}}
	holder := func(tn split) int {
		return number(t, s, tn.ws, tn.owner, `SELECT count(*) FROM claims WHERE issue_id = $1`, tn.free)
	}

	t.Run("the agent is first", func(t *testing.T) {
		svc, tn, owner, agent := opened(t, s)
		err := meet(t, s, tn.ws, tn.builder, func(tx *txStore) error {
			if stands, err := tx.StandsStill(agent.Member.ID); err != nil || !stands {
				t.Errorf("the agent's access: %v, %v", stands, err)
			}
			_, err := tx.InsertClaim(domain.Claim{IssueID: tn.free, AgentID: agent.Member.ID, ExpiresAt: time.Now().Add(time.Hour)})
			return err
		}, func() error {
			_, err := svc.ChangeAccess(ctx, owner, agent.Member.ID, 1, loses)
			return err
		}, nothingMore)
		if err != nil {
			t.Fatal(err)
		}
		if holder(tn) != 0 {
			t.Error("the agent still holds an issue it can no longer open")
		}
	})
	t.Run("the owner is first", func(t *testing.T) {
		svc, tn, _, agent := opened(t, s)
		err := meet(t, s, tn.ws, tn.owner, func(tx *txStore) error {
			m := agent.Member
			m.Version, m.AllProjects, m.Projects = 2, false, []string{"PAY"}
			return tx.UpdateAccess(m)
		}, func() error {
			_, err := svc.Claim(ctx, agent, "CHK-3")
			return err
		}, nothingMore)
		if kindOf(err) != domain.NotFound {
			t.Errorf("the agent took an issue it can no longer open: %v", err)
		}
		if holder(tn) != 0 {
			t.Error("the agent holds an issue it can no longer open")
		}
	})
	t.Run("the owner ends its access first", func(t *testing.T) {
		svc, tn, _, agent := opened(t, s)
		err := meet(t, s, tn.ws, tn.owner, func(tx *txStore) error {
			m, now := agent.Member, time.Now()
			m.Version, m.Projects, m.EndedAt = 2, []string{"CHK"}, &now
			return tx.UpdateAccess(m)
		}, func() error {
			_, err := svc.Claim(ctx, agent, "CHK-3")
			return err
		}, nothingMore)
		if kindOf(err) != domain.NotFound || holder(tn) != 0 {
			t.Errorf("an agent whose access ended took an issue: %v", err)
		}
		// Told of itself, as its next request will be, and not of the issue.
		if err == nil || !strings.Contains(err.Error(), "No agent has that sign-in") {
			t.Errorf("an agent whose access ended was told: %v", err)
		}
	})
}

// Somebody takes an issue back from an agent as an owner closes its project
// to the agent. It is taken back once.
func TestAnIssueIsTakenBackOnce(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	svc, tn, owner, agent := opened(t, s)
	if _, err := svc.Claim(ctx, agent, "CHK-3"); err != nil {
		t.Fatal(err)
	}
	no := false
	if err := meet(t, s, tn.ws, tn.owner, func(tx *txStore) error {
		_, err := tx.IssueByID(tn.free)
		return err
	}, func() error {
		_, err := svc.ChangeAccess(ctx, owner, agent.Member.ID, 1, app.AccessChange{AllProjects: &no, Projects: []string{"PAY"}})
		return err
	}, func(tx *txStore) error {
		_, err := tx.tx.Exec(ctx, `DELETE FROM claims WHERE issue_id = $1`, tn.free)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := number(t, s, tn.ws, tn.owner, `SELECT count(*) FROM events WHERE issue_id = $1 AND kind = 'taken_back'`, tn.free); n != 0 {
		t.Errorf("history says %d more times that it was taken back", n)
	}
}

// Two owners who both looked at the same access cannot both change it.
func TestTheSecondOfTwoChangesIsStale(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	svc, tn, owner, _ := opened(t, s)
	viewer := domain.RoleViewer
	err := meet(t, s, tn.ws, tn.owner, func(tx *txStore) error {
		return tx.UpdateAccess(domain.Member{ID: tn.plain, Name: "Plain", Subject: "rls-plain:" + tn.ws, Role: domain.RoleApprover, AllProjects: true, Version: 2})
	}, func() error {
		_, err := svc.ChangeAccess(ctx, owner, tn.plain, 1, app.AccessChange{Role: &viewer})
		return err
	}, nothingMore)
	if kindOf(err) != domain.Stale {
		t.Errorf("the second change: %v, want it to be stale", err)
	}
	// The store asks the same of the row it writes.
	if err := s.InWorkspace(ctx, tn.ws, tn.owner, func(tx ports.Tx) error {
		return tx.UpdateAccess(domain.Member{ID: tn.plain, Name: "Plain", Subject: "rls-plain:" + tn.ws, Role: viewer, AllProjects: true, Version: 2})
	}); kindOf(err) != domain.Stale {
		t.Errorf("a change built on an old version was stored: %v", err)
	}
	if n := number(t, s, tn.ws, tn.owner, `SELECT (role = 'approver')::int FROM members WHERE id = $1`, tn.plain); n != 1 {
		t.Error("the first change did not stand")
	}
}

// An owner puts a sign-in right as that person signs in with it. It is
// theirs, and stays so.
func TestASignInInUseIsNotPutRight(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	svc, tn, owner, _ := opened(t, s)
	plain, other := "rls-plain:"+tn.ws, "put-right:"+tn.ws
	err := meet(t, s, tn.ws, plain, func(tx *txStore) error {
		_, err := tx.SignIn(domain.Member{ID: tn.plain, Subject: plain}, time.Now())
		return err
	}, func() error {
		_, err := svc.ChangeAccess(ctx, owner, tn.plain, 1, app.AccessChange{Subject: &other})
		return err
	}, nothingMore)
	if kindOf(err) != domain.Conflict {
		t.Errorf("changing a sign-in just used: %v, want a conflict", err)
	}
	// The other way round, whoever has the old one is not let in.
	svc, tn, _, _ = opened(t, s)
	plain, other = "rls-plain:"+tn.ws, "put-right:"+tn.ws
	err = meet(t, s, tn.ws, tn.owner, func(tx *txStore) error {
		return tx.UpdateAccess(domain.Member{ID: tn.plain, Name: "Plain", Subject: other, Role: domain.RoleMember, AllProjects: true, Version: 2})
	}, func() error {
		_, err := svc.ActorIn(ctx, domain.Identity{Subject: plain}, "rls-"+strings.ReplaceAll(tn.ws, "-", "")[:20])
		return err
	}, nothingMore)
	if kindOf(err) != domain.NotFound {
		t.Errorf("somebody opened a workspace with a sign-in just taken from them: %v", err)
	}
}

// Somebody an older tracker let in, without saying so, has written here. The
// owner who would put their sign-in right is told why not.
func TestASignInWithWordsToItsNameIsNotPutRight(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	svc, tn, owner, _ := opened(t, s)
	if err := s.InWorkspace(ctx, tn.ws, tn.owner, func(tx ports.Tx) error {
		_, err := tx.InsertComment(domain.Comment{IssueID: tn.issue, AuthorID: tn.plain, Text: "Hello", At: time.Now()})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	other := "put-right:" + tn.ws
	if _, err := svc.ChangeAccess(ctx, owner, tn.plain, 1, app.AccessChange{Subject: &other}); kindOf(err) != domain.Conflict || !strings.Contains(err.Error(), "has written here") {
		t.Errorf("giving somebody's words to another sign-in: %v, want a conflict that says so", err)
	}
}

// What a transaction may no longer write is refused in words, and is no
// fault of the server's.
func TestAccessLostHalfWayIsSaidInWords(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fillSplit(t, s)
	for what, c := range map[string]struct {
		want domain.Kind
		do   func(ports.Tx) error
	}{
		"numbers in a hidden project": {domain.NotFound, func(tx ports.Tx) error { _, err := tx.AllocateNumbers(tn.pay, 1); return err }},
		"an issue in a hidden project": {domain.Forbidden, func(tx ports.Tx) error {
			_, err := tx.InsertIssue(domain.Issue{ProjectID: tn.pay, Number: 70, Title: "New", Status: domain.Ready})
			return err
		}},
	} {
		if err := s.InWorkspace(ctx, tn.ws, tn.member, c.do); kindOf(err) != c.want {
			t.Errorf("%s: %v, want kind %v", what, err, c.want)
		}
	}
}

// Somebody from before roles may be here with no way to sign in. They cannot
// be the owner everybody else is told to ask.
func TestSomebodyWhoCannotSignInIsNotMadeAnOwner(t *testing.T) {
	s := open(t)
	svc, tn, owner, _ := opened(t, s)
	var id string
	if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `INSERT INTO members (workspace_id, kind, name, role) VALUES ($1, 'person', 'From before', 'member') RETURNING id`, tn.ws).Scan(&id)
	}); err != nil {
		t.Fatal(err)
	}
	role, all := domain.RoleOwner, true
	_, err := svc.ChangeAccess(context.Background(), owner, id, 1, app.AccessChange{Role: &role, AllProjects: &all})
	var e *domain.Error
	if !errors.As(err, &e) || e.Kind != domain.Invalid || !strings.Contains(e.Message, "no sign-in identifier") {
		t.Errorf("an owner who cannot sign in: %v", err)
	}
}

// An agent's requests that write have its row one at a time, so an owner who
// wants to end its access stands in the same line and gets their turn.
// Shared, the row would pass from one of its requests to the next for as long
// as it kept asking.
func TestABusyAgentDoesNotKeepAnOwnerWaiting(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	svc, tn, _, agent := opened(t, s)
	still := func(tx *txStore) error {
		stands, err := tx.StandsStill(agent.Member.ID)
		if err == nil && !stands {
			t.Error("the agent is not here")
		}
		return err
	}
	// The second is another request of the same agent, and waits.
	if err := meet(t, s, tn.ws, tn.builder, still, func() error {
		_, err := svc.Claim(ctx, agent, "CHK-3")
		return err
	}, nothingMore); err != nil {
		t.Fatal(err)
	}
	// What only reads takes no place in the line.
	if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		if err := (&txStore{ctx: ctx, tx: tx, ws: tn.ws}).LockMember(agent.Member.ID); err != nil {
			return err
		}
		short, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		_, err := svc.IssueForAgent(short, agent, "CHK-1")
		return err
	}); err != nil {
		t.Errorf("reading waited for an owner: %v", err)
	}
}

// Changing somebody's access waits for them before it holds any issue. The
// other way round, an agent at work on an issue whose claim ran out and an
// owner would each hold what the other wants.
func TestAccessIsChangedBeforeAnyIssueIsHeld(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	svc, tn, owner, agent := opened(t, s)
	if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE claims SET expires_at = now() - interval '1 minute' WHERE issue_id = $1`, tn.issue)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	some := false
	if err := meet(t, s, tn.ws, tn.builder, func(tx *txStore) error {
		_, err := tx.StandsStill(agent.Member.ID)
		return err
	}, func() error {
		_, err := svc.ChangeAccess(ctx, owner, agent.Member.ID, 1, app.AccessChange{AllProjects: &some, Projects: []string{"PAY"}})
		return err
	}, func(tx *txStore) error {
		_, err := tx.tx.Exec(ctx, `SELECT 1 FROM issues WHERE id = $1 FOR NO KEY UPDATE NOWAIT`, tn.issue)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// An issue in a project somebody cannot open is missed the way one that was
// never there is: without a look at any issue. The time it takes would tell
// the two apart.
func TestAHiddenIssueIsMissedWithoutALookAtIssues(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fillSplit(t, s)
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Whoever looks at an issue now waits. Only a table's owner can do this.
		if _, err := tx.Exec(ctx, `RESET ROLE; LOCK TABLE issues IN ACCESS EXCLUSIVE MODE`); err != nil {
			return err
		}
		for what, key := range map[string]struct {
			project string
			number  int
		}{"one that is there": {"PAY", 1}, "one that is not": {"PAY", 999}, "one in no project": {"NOPE", 1}} {
			short, cancel := context.WithTimeout(ctx, 2*time.Second)
			err := s.InWorkspace(short, tn.ws, tn.member, func(tx ports.Tx) error {
				_, err := tx.IssueByKey(key.project, key.number, false)
				return err
			})
			cancel()
			if kindOf(err) != domain.NotFound {
				t.Errorf("%s: %v, want it missed without a look", what, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
