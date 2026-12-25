# Zentik

An issue tracker where a software team and its AI agents share one queue, and
people keep the decisions that matter.

Agents do routine work without asking. Anything that changes what the team is
building waits for a person, who sees the exact change, old value beside new,
before it happens.

![A waiting change: an agent wants to raise an issue's priority, shown as a removed line and an added line](docs/images/review-desktop-change.png)

> **Status: phase 1, partly built.** The tracker API and the web app for
> people work: issues, the list, the issue page and Jira import. Nothing for
> agents is built yet. Phase 1's gate is not passed, because the Go port of
> the MCP server (in another repository) is not done, so phase 2 has not
> started. See [What exists today](#what-exists-today).

## Contents

- [Why](#why)
- [How it works](#how-it-works)
- [What agents can do](#what-agents-can-do)
- [The design](#the-design)
- [Architecture](#architecture)
- [What exists today](#what-exists-today)
- [Run it](#run-it)
- [Build plan](#build-plan)
- [Repository layout](#repository-layout)
- [Working in this repository](#working-in-this-repository)
- [Decisions still open](#decisions-still-open)
- [Related](#related)

## Why

Agents can now write code, open pull requests and work through a queue. The
tools teams plan in were made for people alone. So a team either watches its
agents closely, which wastes the help, or lets them run and finds out later
what changed.

Zentik removes that choice:

- **Five fixed statuses and a short list of fields.** Nothing to configure.
- **Agents are teammates on the board**, clearly marked as agents.
- **Risky changes wait in one place**, each shown as the old value beside the
  new one, never as the agent's description of it.

The interface has done its job when someone opens it, knows within five
seconds whether anything needs them, and closes it if nothing does.

**For:** software teams of about 2 to 20 people that already run coding
agents. The team size is an assumption, not yet tested.

**Not in the first version:** sprints, custom fields, custom workflows,
roadmaps, time tracking, SSO, built-in AI chat, native mobile apps.

## How it works

### Five statuses

The same five for people and agents. They cannot be changed.

```mermaid
stateDiagram-v2
    direction LR
    state "In progress" as InProgress
    state "In review" as InReview
    Backlog --> Ready: person decides
    Ready --> InProgress: claimed
    InProgress --> InReview: PR opened
    InReview --> Done: PR merged
    InProgress --> Ready: claim runs out
    InReview --> InProgress: changes requested
```

### Claims

- One agent holds an issue at a time, for 30 minutes. Any activity by that
  agent renews the claim. An agent holds one issue at once.
- When a claim runs out, the issue returns to Ready with its history, so the
  next agent sees what was tried.
- An agent can ask a person a question at any point. Its claim pauses until
  someone answers.
- A person can take work back from an agent. That ends the claim at once.

### GitHub

- A pull request that names the issue key links itself. Opening it moves the
  issue to In review; merging moves it to Done.
- Zentik never merges. The repository's branch rules decide who can.

### Approvals

1. The agent proposes one exact change. Nothing is written.
2. A person approves or rejects it. Rejecting needs a note, which goes back to
   the agent.
3. On approval, the server applies the change itself. The agent never receives
   a token.
4. If a field in the proposal changed in the meantime, the proposal is void
   and the agent must propose again. A new comment does not void it.
5. An unanswered proposal expires after 72 hours.

There is no "approve all". Someone approving in bulk is not reading.

Issue text is treated as untrusted. An instruction hidden in a description
can, at worst, make an agent propose something a person then sees.

## What agents can do

Agents reach Zentik through an MCP server and nothing else. They do routine
work freely, propose anything that changes what the team is building, and can
never delete.

| MCP tool | What it does | Approval |
| --- | --- | --- |
| `find_ready_issues` | Lists unblocked issues open to agents | None |
| `search_issues`, `get_issue` | Reads issues in the agent's projects | None |
| `claim_issue`, `release_issue` | Takes an issue or gives it back | None |
| `add_comment` | Posts progress on its own issue | None |
| `submit_for_review` | Links the pull request and moves its own issue to In review | None |
| `ask_person` | Flags a question and pauses the claim | None |
| `propose_change` | Creates or closes an issue; changes assignee, priority, description, criteria or blockers | A person |
| `check_change` | Says whether a proposal is waiting, applied, rejected or void | None |

Deleting, changing permissions and reading other workspaces are not tools at
all.

These tools are planned, not built. See [the design doc](docs/design-doc.md).

## The design

The chosen direction is called **Review**. Everything that changes is shown
the way software teams already read change: a removed line and an added line.
A proposal from an agent, an approval by a person and the history of an issue
are the same notation at three moments.

| A waiting change, on a phone | The list, on a phone |
| --- | --- |
| ![Phone: one change, with the button "Raise to Urgent" under it](docs/images/review-phone-change.png) | ![Phone: what needs you, then In review, In progress and Ready](docs/images/review-phone-list.png) |

![An issue page: fields, acceptance criteria, and history shown as removed and added lines](docs/images/review-desktop-issue.png)

Rules that hold on every screen:

| Rule | Detail |
| --- | --- |
| Amber means "a person is needed" | It appears nowhere else. If nothing needs you, nothing is amber |
| Red means blocked, green means checks pass | Always with words or an icon as well |
| People are round, agents are square | They can be told apart in black and white |
| Buttons say the result | "Raise to Urgent", not "Approve" |
| Two sheets, no cards | A grey-green list beside a paper sheet; the selected row joins them. No shadows |
| One type family | Fira Sans, with Fira Code for issue keys and the plus and minus signs only |
| Accessibility | WCAG 2.2 AA; every action works from the keyboard; touch targets at least 44 px |
| Speed | A change shows within 100 ms; nothing waits for an animation |

The full system, with every colour, size and component, is in
[DESIGN.md](DESIGN.md). The same values are in
[.impeccable/design.json](.impeccable/design.json) for tools to read.

The pictures above are from the prototype in [prototype/](prototype/), with
invented sample data.

## Architecture

Three services and one PostgreSQL database, with a single door for agents.

```mermaid
flowchart TD
    P["People<br/>browser, phone or desktop"] --> W["Web app, Next.js<br/>board, issue page, approval inbox"]
    A["Agents<br/>each with its own login"] --> M["MCP server, Go<br/>permissions, proposals, approvals, audit log"]
    W --> T["Tracker API, Go<br/>issues, claims, history, GitHub webhooks"]
    W -- "approve, reject" --> M
    M -- "allowed or approved writes" --> T
    T --> DB[("PostgreSQL")]
    M --> DB
```

- **No side door.** Agents never get a tracker API key. The API accepts agent
  writes only from the MCP server's own identity.
- **Second check.** The API refuses a delete by an agent, and any risky change
  that arrives without an approver on record, even from the MCP server.
- **One owner each.** The tracker owns issues and claims. The MCP server owns
  permissions, proposals and the audit log, in its own schema.
- **Layout.** Both Go services are hexagonal: domain, ports and adapters. HTTP,
  PostgreSQL and GitHub are adapters.

| Part | Technology |
| --- | --- |
| Tracker API | Go, hexagonal |
| MCP server | Go, ported from [the Python server](https://github.com/NandoSerrano85/permission-aware-MCP-server) |
| Web app | Next.js |
| Database | PostgreSQL, with row-level security on every tenant table |
| Sign-in | A hosted OpenID Connect provider (not chosen) |

The tables the tracker stores, and the rule the database enforces on each, are
in [the design doc](docs/design-doc.md#data-the-tracker-stores).

## What exists today

- [x] Product definition: [PRODUCT.md](PRODUCT.md)
- [x] Proposal and design brief: [docs/proposal-and-design-brief.md](docs/proposal-and-design-brief.md)
- [x] MVP design doc with phases and gates: [docs/design-doc.md](docs/design-doc.md)
- [x] Design system for the Review direction: [DESIGN.md](DESIGN.md)
- [x] Working prototype of the round 1 screens, light theme, desktop, tablet and phone
- [x] Plan to port the MCP server to Go: [docs/mcp-server-go-port.md](docs/mcp-server-go-port.md)
- [x] Tracker API, in [tracker/](tracker/): workspaces, projects, issues with
  criteria and blockers, comments, a history that cannot be edited, and Jira
  CSV import. PostgreSQL with row-level security on every table
- [x] Web app, in [web/](web/): the list beside the open issue, find, write an
  issue, import from Jira, first run. Light theme, desktop, tablet and phone
- [x] Error states: a refused change says why and what to do, and the screen
  goes back to what is stored
- [ ] Sign-in for the web app through an OpenID Connect provider. The API
  already checks such tokens; the web app has only a development sign-in,
  because no provider is chosen
- [ ] Dark theme
- [ ] Loading and offline states beyond a plain message
- [ ] Command menu
- [ ] Anything for agents: the MCP server port, claims, proposals, the
  approval inbox (phase 2), and GitHub (phase 3)

What people can do today: write an issue, move it between the five statuses,
set its priority and who holds it, mark it blocked by another issue, tick its
criteria, comment, and read every change as a removed and an added line.

## Run it

You need Go 1.26 or newer, Node 22.18 or newer, and PostgreSQL 16.

```bash
export ZENTIK_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:5432/zentik_dev?sslmode=disable'
```

```bash
ZENTIK_SEED=1 make dev
```

Open http://127.0.0.1:3000 and sign in as `Ana` to see the invented sample
team, or under any other name to set up a workspace of your own. This is the
development sign-in: it asks for a name and no proof, so it must never be
reachable by anyone else. How to run the two services properly is in
[tracker/README.md](tracker/README.md) and [web/README.md](web/README.md).

Run the checks:

```bash
export ZENTIK_TEST_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:5432/zentik_test?sslmode=disable'
```

```bash
make test
```

```bash
make e2e
```

`make test` runs the tracker's tests against the database and the web app's
unit tests. `make e2e` starts both services and drives them in a real browser.

## Build plan

Four phases. None starts until the gate before it passes. Inside a phase, the
lanes can run in parallel.

### Phase 1: core and board

**Lanes:** database and API; board and list; issue page; Jira CSV import; Go
port of the MCP server.

**Gate**
- [x] Tests that try to read or change another workspace's data fail to, on every endpoint and table.
- [x] A person can create, move, block and finish an issue using only the keyboard.
- [x] A 1,000-row Jira CSV imports, and the summary lists every row it skipped and why.
- [ ] An automated accessibility check finds no violations on the three screens.
- [ ] The Go MCP server passes all 65 of the Python server's eval cases, and each verifies the other's audit log.

A box is ticked only where a test in this repository proves it:

| Gate | Proof |
| --- | --- |
| Another workspace's data | `tracker/internal/adapters/httpapi/tenancy_test.go` walks the route table and fails if a route has no cross-workspace case. `tracker/internal/adapters/postgres/rls_test.go` does the same for tables, straight against the database |
| Keyboard only | `web/e2e/keyboard.spec.mjs` signs in, creates, moves, blocks and finishes an issue with key presses alone |
| 1,000-row import | `tracker/internal/adapters/httpapi/import_test.go` |
| Accessibility | `web/e2e/a11y.spec.mjs` finds no violations on the list, the issue page and every other screen built, at three widths. The box stays open because the third screen, the approval inbox, is built in phase 2 |
| MCP server port | Not started. It lives in another repository |

### Phase 2: agents and approvals

**Lanes:** tracker adapter and tools; automatic tier and self-applying
approvals; approval inbox.

**Gate**
- [ ] When 50 agents claim one issue at the same moment, exactly one succeeds.
- [ ] The MCP server's existing prompt-injection tests pass against the tracker, along with new ones for the automatic tier.
- [ ] An agent's login is refused by the tracker API directly.
- [ ] Editing a proposed field voids the proposal; adding a comment does not.

### Phase 3: GitHub and first real use

**Lanes:** webhooks; claim expiry and renewal; connection to our own agent
swarm.

**Gate**
- [ ] Our own swarm finishes 20 real issues from Ready to Done.
- [ ] The audit log shows no risky change without an approver.
- [ ] An agent stopped mid-task loses its claim, and another agent finishes the issue.
- [ ] Receiving the same webhook twice changes nothing the second time.

### Phase 4: one outside team

**Work:** onboarding, plus fixes from their first two weeks.

**Gate**
- [ ] They still use it daily after two weeks, and agree to pay a named price.

If it fails, stop and decide whether the approval layer is worth more as an
add-on to Jira.

## Repository layout

```
README.md                         this file
PRODUCT.md                        who it is for, what it must do, what it must not look like
DESIGN.md                         the Review design system: colours, type, layout, components
.impeccable/design.json           the same system as data, with component snippets
Makefile                          test, e2e and dev
scripts/                          run both services for development or for the browser checks
tracker/                          the tracker API, in Go
  cmd/tracker/                    the program: migrate, serve, add-member, seed-sample
  internal/domain/                issues, statuses, changes and their rules; no I/O
  internal/app/                   what a person can do, each inside one transaction
  internal/ports/                 what the application needs from outside
  internal/adapters/              HTTP, PostgreSQL (with the migrations), Jira CSV, sign-in tokens
web/                              the web app, in Next.js
  app/                            pages, sign-in, the proxy that carries the session to the API
  components/                     the list, the issue page, write an issue, import
  lib/                            wording, history and list logic, with unit tests in test/
  e2e/                            keyboard and accessibility checks in a real browser
docs/
  design-doc.md                   MVP scope, permissions, architecture, data, phases and gates
  proposal-and-design-brief.md    the brief the design work started from
  direction-contract.md           the short contract the Review screens were built against
  mcp-server-go-port.md           plan for porting the MCP server (lives in another repository)
  images/                         pictures of the prototype
prototype/
  README.md                       what the prototype does and how to check it
  canvas/                         the screens, in Claude design canvas format
  test/review.test.js             logic checks for the Review prototype
```

`PRODUCT.md`, `DESIGN.md` and `.impeccable/design.json` follow the file layout
of the [Impeccable](https://github.com/pbakaus/impeccable) design skill, so a
design agent using that skill picks them up without being told.

## Working in this repository

For a person or an agent starting work here.

**Which file wins when two disagree**

1. `PRODUCT.md` for what the product is and who it is for.
2. `DESIGN.md` for how anything looks or is laid out.
3. `docs/design-doc.md` for scope, permissions, architecture, data and gates.
4. `docs/proposal-and-design-brief.md` is history. It describes a board of
   columns; the Review design replaced that with a list beside the open item.

**Rules**

- Do not start a phase until every box in the gate before it is ticked.
- Do not add a feature, screen, field or status that these files do not name.
  The list of what is left out is deliberate.
- Do not loosen a permission rule without its own entry in the threat model
  and its own injection tests.
- All content in the prototype is invented. Do not cite it as usage data.

**Decisions taken while building phase 1**

The docs left these open. Each is the smallest choice that fits them, and can
be changed.

- The code lives in this repository, under `tracker/` and `web/`.
- A person may move an issue to any of the five statuses. The arrows in the
  diagram above describe what agents and GitHub will do. Blockers do not
  limit a move: an issue counts as blocked while something it waits on is
  not Done, whatever its own status, and a person may still move it. A test
  walks every pair of statuses and checks the history and the blockers.
- Only a person can be assigned by hand. An agent holds an issue through a
  claim, which arrives in phase 2.
- Issues have no labels and nothing can be deleted, because neither the
  design nor the data model names them.
- Nothing is amber yet. Amber means a person is needed, and until agents can
  propose or ask, the list truthfully says "Nothing needs you".
- No single-key shortcuts. Every action is reached with Tab, Enter, Space,
  the arrow keys and Escape.

**One change to the design system**

A text field's border was `rule-strong`, which is 2.65 to 1 on paper. WCAG
2.2 asks 3 to 1 for the edge of a control. Fields now use a new colour,
`rule-control` (3.9 to 1 on paper, 3.3 to 1 on ground), in `DESIGN.md`,
`.impeccable/design.json` and the web app. `rule-strong` is unchanged
everywhere else. The prototype and the pictures above still show the old
border. `web/test/contrast.test.ts` holds the ratios, because the browser
check tests text only.

**Known gaps**

- **Text cannot be removed.** No issue or comment can be deleted, and the
  history keeps the old value of every edit, in full. If someone types a
  password or a person's private details into an issue, editing it out
  leaves it readable in the history. The database refuses to change history
  even for its owner, so removing it today means an operator lifting that
  rule by hand. See "Decisions still open".
- **The development sign-in proves nothing.** It is refused unless the
  tracker listens on this machine only and the request to the web app came
  from this machine. A proxy that hides itself completely would get past
  the second check, so the rule stays: never run it where others can reach it.
- **Nothing checks this repository against the MCP server's.** The tracker's
  routes and field names are pinned by a test here
  (`tracker/internal/adapters/httpapi/contract_test.go`), so a change is
  deliberate. A check that runs both together belongs to phase 2, when the
  MCP server's tracker adapter exists.

**Check the prototype's logic**

```bash
node prototype/test/review.test.js
```

Node 18 or newer, no install step. See [prototype/README.md](prototype/README.md).

## Decisions still open

| Decision | Recommendation | Why it matters |
| --- | --- | --- |
| Can anyone on the team approve, or only named people? | Named people; everyone else sees the item without the buttons | It changes the approval screen and the permission model |
| Can agents merge their own pull requests? | No, until phase 3 passes | Merging moves an issue to Done, so an agent that can merge can finish work nobody reviewed |
| Sign-in provider | A hosted OpenID Connect provider that supports logins for programs | People and agents both need accounts |
| How is text removed when it must be, such as a leaked secret or a person's private details? | One operator command that blanks the text of a named issue or comment in place, in history too, and records who ran it and when. No delete button | History keeps every old value and nothing can be deleted. Without this, a privacy request cannot be met without editing the database by hand |
| How does an approver learn something is waiting when the app is closed? | One email per proposal, with a link to it | A proposal expires after 72 hours |
| Cedar policies in the Go MCP server | Ship without, add back when the Go validator is stable | The Go library's schema validator is still experimental |
| How long a claim lasts | 30 minutes | Too short interrupts long test runs; too long leaves crashed work stuck |
| Logo | Before phase 4 | Until then the name is set as plain text |
| License | Not chosen | Until one is added, the default is all rights reserved |

## Related

- [permission-aware-MCP-server](https://github.com/NandoSerrano85/permission-aware-MCP-server):
  the server agents will connect through. It is in Python today, works
  without Zentik, and has adapters for ServiceNow, Jira and Zendesk. It stays
  in its own repository.
