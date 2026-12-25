# Checks and local runs. The database ones need PostgreSQL 16:
#   export ZENTIK_TEST_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:5432/zentik_test?sslmode=disable'

.PHONY: test test-tracker test-web e2e dev

test: test-tracker test-web

# ZENTIK_REQUIRE_DB makes a missing database a failure, not a skip.
test-tracker:
	cd tracker && go vet ./... && ZENTIK_REQUIRE_DB=1 go test -count=1 ./...

test-web:
	cd web && npm run typecheck && npm test

# Starts the tracker and the web app, then drives them with a real browser.
e2e:
	./scripts/e2e.sh

dev:
	./scripts/dev.sh
