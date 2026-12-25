# Tracker API

The service that owns issues: workspaces, projects, issues with criteria and
blockers, comments, history, and Jira CSV import. Go, PostgreSQL 16.

This is phase 1 of [the design doc](../docs/design-doc.md). Claims,
proposals and GitHub are later phases; their tables exist and nothing writes
to them yet.

## Layout

Hexagonal. Dependencies point inward only.

```
cmd/tracker/                 the program: migrate, serve, add-member, seed-sample
internal/domain/             issues, statuses, changes and their rules. No I/O
internal/app/                what a signed-in person can do. One transaction each
internal/ports/              what the application needs: a store, a token verifier
internal/adapters/httpapi/   the HTTP API
internal/adapters/postgres/  the store, and the migrations it embeds
internal/adapters/jiracsv/   reads a Jira CSV export
internal/adapters/identity/  checks sign-in tokens: OpenID Connect, or a shared secret for development
```

## Run

```bash
export ZENTIK_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:5432/zentik_dev?sslmode=disable'
```

```bash
go run ./cmd/tracker migrate
```

```bash
ZENTIK_AUTH=oidc ZENTIK_OIDC_ISSUER=https://issuer.example ZENTIK_OIDC_AUDIENCE=zentik go run ./cmd/tracker serve
```

`go run ./cmd/tracker help` lists every command and setting.

`migrate` connects as the role that owns the schema and creates a second
role, `zentik_app`, with no login and the least it needs. `serve` switches
every connection to that role and refuses to start if it could bypass
row-level security.

### The database login

`SET ROLE` can be undone with `RESET ROLE`, so the login `serve` connects
with matters too. Every statement the server sends is parameterised; this is
the layer behind that. Give `serve` a login that can become `zentik_app` and
has nothing else, created once by an administrator:

```sql
CREATE ROLE zentik_login LOGIN NOINHERIT PASSWORD '...' IN ROLE zentik_app;
```

Then run `migrate` with the owner's address in `ZENTIK_MIGRATE_DATABASE_URL`
and `serve` with this login's address in `ZENTIK_DATABASE_URL`.

`serve` refuses to start on a login that is a superuser, can bypass
row-level security, or owns the tables. With `ZENTIK_AUTH=dev` it starts
and logs a warning instead, so that one local address is enough on a
laptop.

`ZENTIK_AUTH` has no default: without it, `serve` does not start.

`ZENTIK_AUTH=dev` accepts tokens signed with `ZENTIK_DEV_AUTH_SECRET`
instead of a provider's. In this mode `serve` listens on this machine only
and refuses any other `ZENTIK_LISTEN_ADDR`; no setting lifts that. It exists for development and for the browser
checks. Do not use it anywhere people depend on.

## How one workspace is kept from another

Three layers, each tested on its own.

1. **The API.** Every route under `/v1/workspaces/{workspace}` first checks
   that the caller is a member. A workspace you are not in answers exactly as
   one that does not exist: 404.
2. **Row-level security.** Each transaction sets the workspace it is for.
   Every table has a policy on `workspace_id`, forced even for the table's
   owner, so a query that forgets its `WHERE` still sees one workspace.
3. **Keys.** Foreign keys include `workspace_id`, so a row cannot point at
   another workspace's row.

The server role cannot delete issues, comments or history at all, and the
history table refuses updates and deletes from anyone.

Agents' sign-ins are refused on every route. Agents will reach the tracker
only through the MCP server, from phase 2.

## The API

All bodies are JSON. Errors are `{"error": {"code", "field", "message"}}`,
and the message is written to be shown to a person.

| Route | What it does |
| --- | --- |
| `GET /healthz` | Says the service is up |
| `GET /v1/me` | Who you are and the workspaces you are in |
| `POST /v1/workspaces` | Creates a workspace with you as its first member |
| `GET /v1/workspaces/{workspace}` | Its members and projects |
| `POST /v1/workspaces/{workspace}/projects` | Creates a project |
| `GET /v1/workspaces/{workspace}/projects/{project}/issues` | The list, by status. `q` finds, `status`, `offset` and `limit` page |
| `POST /v1/workspaces/{workspace}/projects/{project}/issues` | Writes an issue |
| `POST /v1/workspaces/{workspace}/projects/{project}/imports/jira-csv` | Imports a Jira CSV export, sent as the body |
| `GET /v1/workspaces/{workspace}/issues/{issue}` | One issue with its blockers and history |
| `PATCH /v1/workspaces/{workspace}/issues/{issue}` | Changes fields. Needs the `version` you read; a stale one gets 409 |
| `PUT`, `DELETE /v1/workspaces/{workspace}/issues/{issue}/blockers/{blocker}` | Adds or removes a blocker. A loop is refused |
| `POST /v1/workspaces/{workspace}/issues/{issue}/comments` | Adds a comment |

There is no route that deletes an issue.

### Import limits

One import is one request and one transaction: either every usable row is
added or nothing is.

| Limit | Value | Over it |
| --- | --- | --- |
| File size | 20 MiB | The file is refused (413) |
| Rows | 10,000 | The file is refused, with nothing imported |
| Columns | 2,000 | The file is refused; a single wider row is skipped |
| Title, description | 255 and 50,000 characters | The row is skipped, with the reason |

A row that cannot be used is skipped and listed with its row number and the
reason. Text that looks like a spreadsheet formula (`=SUM(...)`) is stored
and shown as the text it is; the tracker never runs it and has no export. If
a CSV export is ever added, it must escape such cells.

## Test

The database tests need PostgreSQL. Without the address they are skipped;
with `ZENTIK_REQUIRE_DB=1` a missing address is a failure.

```bash
export ZENTIK_TEST_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:5432/zentik_test?sslmode=disable'
```

```bash
go test ./...
```

The tests that matter most:

- `internal/adapters/httpapi/tenancy_test.go` and
  `internal/adapters/postgres/rls_test.go`: another workspace's data cannot
  be read or changed, on every route and every table. Both fail if a new
  route or table is added without a case. The first also sends every route
  nine kinds of bad token and an agent's login.
- `rls_test.go` also checks that the workspace set for one transaction is
  gone from the connection afterwards, that nothing in the schema runs with
  its owner's rights, and that the server's role cannot switch any of this
  off.
- `internal/adapters/httpapi/contract_test.go`: the routes and field names
  other programs read.
- `internal/adapters/httpapi/issues_test.go`: the life of an issue, refused
  input, and many people changing one issue at once.
- `internal/adapters/httpapi/import_test.go`: a 1,000-row Jira export.
