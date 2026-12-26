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

Agents' sign-ins are refused on every route. Agents reach the tracker only
through the MCP server; see [Agents](#agents).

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
| `DELETE /v1/workspaces/{workspace}/issues/{issue}/claim` | Takes an issue back from the agent holding it, at once |
| `POST /v1/workspaces/{workspace}/issues/{issue}/answer` | Answers the question an agent is waiting on; its claim runs again |

There is no route that deletes an issue.

### Agents

An agent is a member of exactly one workspace, of kind `agent`, with a
sign-in subject. That subject can never sign in: every route above refuses
it. The agent's work arrives from the MCP server, on routes that answer to
the MCP server's secret and to nothing else, with no workspace in the
address (the agent's own is used).

| Route | What it does |
| --- | --- |
| `GET /v1/agent/me` | The agent, its workspace, members and projects |
| `GET /v1/agent/ready` | Issues open to agents: Ready, held by nobody, with no open blocker |
| `GET /v1/agent/issues`, `GET /v1/agent/issues/{issue}` | Finds and reads issues |
| `PUT`, `DELETE /v1/agent/issues/{issue}/claim` | Claims an issue (one at a time; of many at once, one wins) or lets it go |
| `POST /v1/agent/issues/{issue}/comments`, `/review`, `/question` | Comments, hands over for review with a pull request, or asks a person. Only on the issue the agent holds |
| `POST /v1/agent/changes` | Writes a change a person approved. Refused without that person's own sign-in token |

Each request carries `Authorization: Bearer <the MCP server's secret>` and
`Zentik-Agent: <the agent's subject>`. `POST /v1/agent/changes` also carries
`Zentik-Approver: Bearer <the approver's own token>`. The tracker checks
that token as it checks any sign-in, and that the person is an approver in
the agent's workspace; it does not take the MCP server's word. The database
refuses the same write again if no approver is recorded on it.

A change names the values it expects to replace. They are compared and the
write is made under one lock on the issue, so a field edited since the
proposal makes it void (409, code `void`) and nothing is written. A comment
is not a field and voids nothing. A proposal already written answers 409 on
`proposal_id`, never a second write, and the answer names the issue that was
written (`issue`) and the approver on record (`approved_by`). One proposal is
applied by one request at a time: the same proposal sent twice at once is
written by one, and the other waits and hears "already applied", not "void".
A change that carries something its kind does not take (a title on an
update, a field on a blocker) is refused whole (422); nothing is dropped
while the rest is written.

Set-up:

```bash
head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' > mcp-secret
```

```bash
ZENTIK_MCP_TOKEN_SHA256="$(tracker hash-secret < mcp-secret)" tracker serve
```

```bash
tracker add-member --workspace checkout-team --as <your subject> --kind agent --name builder-1 --subject <the agent's subject>
```

The secret must be 32 characters or more, and only its SHA-256 is given to
the tracker. Without `ZENTIK_MCP_TOKEN_SHA256` the routes for agents refuse
everyone; a value that is not 64 hex digits stops the server. Whoever holds
the secret can act as any agent in any workspace, so keep it where only the
MCP server reads it. It cannot write a risky change: that needs a person.

Two limits of this arrangement, which stand until a sign-in provider is
chosen:

- An approver's sign-in token passes through the web app and the MCP server
  each time they decide something, and it is good for this whole API, not
  for one proposal. Code running in either at that moment could use it as
  that person until it expires.
- The tracker holds one hash. To change the secret, give the tracker the new
  hash and the MCP server the new secret and restart both; between the two
  restarts every agent call is refused, and none is accepted on the old
  secret afterwards.

The secret is compared in constant time, as its SHA-256.

The same subject and secret go in the MCP server's settings; its README
says how, under "In front of the Zentik tracker". Approvers are named with
`add-member --approver`; whoever makes a workspace is one.

The list of a project's issues (`GET .../projects/{project}/issues`) returns
`waiting` beside its sections: every issue whose agent waits on a person's
answer, whatever page of its section it is on, so a question cannot go
unseen below the rows a screen has loaded.

No request waits without end on another. A statement that waits more than
5 seconds for a lock, or runs more than 30, is given up: the transaction is
rolled back, nothing is written, and the answer is 503 with code `busy` and
`Retry-After`. Each write locks one issue's row; a change to what blocks
what takes one lock for the workspace's blockers first, always in that
order, and PostgreSQL ending a deadlock is reported the same way.

Not built: a claim does not end by itself (phase 3), and nothing reads the
state of a linked pull request (phase 3).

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
- `internal/adapters/httpapi/agents_test.go`: the routes for agents answer
  to the MCP server's secret alone; 50 agents claim one issue and one wins;
  routine work stops at the agent's own issue; a risky change needs an
  approver, at the API and again in the database; a proposal is void once a
  field it touches changes.
- `internal/adapters/httpapi/mcp_test.go`: the phase 2 gate through the real
  MCP server. It needs `ZENTIK_MCP_BIN` (`make test-tracker` builds the
  server and sets it); without it these tests are skipped, and with
  `ZENTIK_REQUIRE_MCP=1` a missing server is a failure.
- `internal/adapters/httpapi/issues_test.go`: the life of an issue, refused
  input, and many people changing one issue at once.
- `internal/adapters/httpapi/import_test.go`: a 1,000-row Jira export.
