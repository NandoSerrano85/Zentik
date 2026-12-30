# Checks and local runs. The database ones need PostgreSQL 16 or newer (CI runs 18):
#   export ZENTIK_TEST_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:5432/zentik_test?sslmode=disable'

.PHONY: test test-tracker test-web e2e e2e-keycloak dev

test: test-tracker test-web

# ZENTIK_REQUIRE_DB makes a missing database a failure, not a skip, and
# ZENTIK_REQUIRE_MCP does the same for the MCP server: the phase 2 gate runs
# the real one (scripts/mcp-server.sh) in front of the tracker. The tests run
# under Go's race detector: several of them send many requests at one moment.
test-tracker:
	export ZENTIK_MCP_BIN="$$(./scripts/mcp-server.sh)" && cd tracker && go vet ./... && go vet -tags deployment ./cmd/tracker && \
		ZENTIK_REQUIRE_DB=1 ZENTIK_REQUIRE_MCP=1 go test -race -count=1 ./...

test-web:
	cd web && npm run typecheck && npm test

# Starts the tracker and the web app, then drives them with a real browser.
# Then once more as a deployment runs: a sign-in provider (a stand-in), the
# tracker with ZENTIK_AUTH=oidc, and no development sign-in.
e2e:
	./scripts/e2e.sh
	ZENTIK_E2E_SKIP_BUILD=1 ./scripts/e2e-oidc.sh

# Sign-in against a real Keycloak, set up from deploy/keycloak. Needs Java
# 21. Keycloak itself is fetched once (174 MB) unless KEYCLOAK_HOME names
# the folder of one already unpacked.
e2e-keycloak:
	KEYCLOAK_HOME="$${KEYCLOAK_HOME:-$$(./scripts/keycloak.sh)}" ./scripts/e2e-keycloak.sh

dev:
	./scripts/dev.sh
