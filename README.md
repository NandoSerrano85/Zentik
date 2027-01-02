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
| Sign-in | Passkeys, made and checked by the tracker. An OpenID Connect provider instead, for a team that has one; the code names none |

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
- [x] Agents, through the MCP server (phase 2): they find, claim and release
  work, comment, hand over for review and ask a person, on their own issue
  and no other. Anything else they can only propose
- [x] The approval inbox: what agents proposed and asked is the top of the
  list, in amber. A change shows old beside new, the button names the
  result, a rejection needs a note, and an approved change is written by the
  MCP server with the approver on record. People answer questions and take
  an issue back from an agent
- [x] Sign-in with a passkey, and nothing else to run for it: an owner adds
  somebody and sends them a link that works once, they make a passkey on
  their device, and ending their access signs them out at once. No
  passwords, no sign-up. Proved in a real browser, also on the images a
  deployment runs, behind https
  ([how](web/README.md#sign-in-with-a-passkey),
  [what holds it](tracker/README.md#signing-in-with-a-passkey)).
  The deployment runs it since 2 January 2027, and its first owner joined
  there by a link.
- [x] Sign-in through an OpenID Connect provider, as a setting in place of
  passkeys, for a team that has one. Proved in a real browser against a
  stand-in provider. See
  [web/README.md](web/README.md#sign-in-through-a-provider)
- [x] Roles and project access: a person is a viewer, member, approver or
  owner, and opens every project or the ones an owner chose. An owner manages
  this on the People page; a person with more than one project changes
  between them from the project's name. The database holds the rules
  ([how](tracker/README.md#who-may-do-and-open-what))
- [ ] Dark theme
- [ ] Loading and offline states beyond a plain message
- [ ] Command menu
- [ ] Logins for agents of their own. Until they are built, an
  agent is a name in the MCP server's settings and the MCP server shows the
  tracker a shared secret
- [x] Claims that end by themselves (phase 3): an agent holds an issue for
  30 minutes from its last request, and a stopped agent's issue returns to
  Ready with its history. The issue page shows the time left
- [ ] Telling an approver that something waits when the app is closed. A
  proposal still expires after 72 hours
- [x] GitHub (phase 3): a pull request that names an issue key in its title
  or branch links itself, opening it moves the issue to In review unless an
  agent holds it, merging it moves the issue to Done, and a review that
  asks for changes sends it back to a person or to the queue. The tracker
  reads signed deliveries and never calls GitHub
- [ ] A pull request's checks. The state is read; whether its checks pass is
  not ([why](tracker/README.md#github))
- [ ] A screen for linking a project to its repository. It is a command
  today (`tracker link-repository`)

What people can do today: write an issue, move it between the five statuses,
set its priority and who holds it, mark it blocked by another issue, tick its
criteria, comment, and read every change as a removed and an added line;
approve or reject what an agent proposed, answer its question, and take an
issue back from it. An owner also adds people, sets what each may do and open,
ends their access, and adds projects.

## Run it

You need Go 1.26 or newer, Node 22.18 or newer, and PostgreSQL 16 or newer; CI and the deployment run 18. The MCP
server is built from [its own repository](https://github.com/NandoSerrano85/permission-aware-MCP-server)
at the commit named in `scripts/mcp-server.ref`; it asks for a newer Go,
which the Go command downloads by itself.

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

`make test` runs the tracker's tests against the database, with the real MCP
server in front of it for the phase 2 gate, and the web app's unit tests.
`make e2e` starts the tracker, the MCP server's approval service and the web
app, and drives them in a real browser, with real agents. It then starts them
twice more without the development sign-in: as the deployment runs them, with
passkeys (`scripts/e2e-passkey.sh`), and with a stand-in sign-in provider
(`scripts/e2e-oidc.sh`).

`./scripts/e2e-deploy.sh` builds the images a deployment runs and proves
them together behind https; see [deploy/README.md](deploy/README.md).

### Run it with an agent

An agent never talks to the tracker. It talks to an MCP server, which is
the only program the tracker takes an agent's work from.

`make dev` builds the MCP server, makes a secret for it in `.cache/dev-mcp`
(the tracker is given only the hash), starts the approval service the inbox
reads, and prints the command and settings for an MCP client. With
`ZENTIK_SEED=1` the sample team has two invented agents, `builder-1` and
`planner`; `planner` is set up to read and propose only.

Point an MCP client at what it prints, then ask the agent to find work. What
it claims and comments on shows in the list at once. What it proposes shows
under "Needs you", and nothing is written until you press the button.

Running it properly, with your own agents: [tracker/README.md](tracker/README.md#agents)
and the MCP server's README, section "In front of the Zentik tracker".

### Run it with the swarm

What the phase 3 gate asks for is real use, so this is a list for whoever
runs the swarm, not something a test does.

1. **Branch rules first.** In the repository on GitHub, require a pull
   request and a person's approving review before merging, and do not let
   the agents' GitHub account bypass it. Merging moves an issue to Done with
   no approver in the tracker, so this rule is what keeps an agent from
   finishing work nobody reviewed.
2. Add each agent of the swarm as a member, with a subject of its own
   (`tracker add-member --kind agent --projects CHK`, naming the projects its
   work needs and no more), and give the same subject to the MCP
   server that runs for it. One agent holds one issue; a swarm of five needs
   five members.
3. Link the project to its repository and add the webhook
   ([tracker/README.md](tracker/README.md#github)): `tracker link-repository`,
   then `tracker webhook-secret`.
4. **Check the first real deliveries before trusting the rest.** No test
   here has received one from GitHub; the payloads in the tests follow its
   documentation. Open a pull request that names a test issue and have a
   collaborator ask for changes on it. In the repository's webhook
   settings, "Recent Deliveries" should show each answered 200 with
   `{"changed":true}`, and the issue's history should say what happened. A
   delivery answered 503 was not written; "Redeliver" sends it again.
5. Have each agent name the issue key in its pull request's title or branch
   (`CHK-12: retry with backoff`, `chk-12-retry`). That is what links it.
   The agent still hands over with `submit_for_review`.
6. An agent that works for more than 30 minutes without a call to the
   tracker loses its issue. Any call the tracker answers renews it;
   `get_issue` on its own issue is enough. The MCP server's tool
   descriptions tell the agent so.
7. When 20 issues are through, run `tracker gate-report`. It lists the
   issues agents took from Ready to Done, any change by an agent that
   needed an approver and has none, and every issue a merge finished with
   the GitHub login that merged, to check against the branch rules.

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
- [x] An automated accessibility check finds no violations on the three screens.
- [x] The Go MCP server passes all 65 of the Python server's eval cases, and each verifies the other's audit log.

A box is ticked only where a test in this repository proves it:

| Gate | Proof |
| --- | --- |
| Another workspace's data | `tracker/internal/adapters/httpapi/tenancy_test.go` walks the route table and fails if a route has no cross-workspace case. `tracker/internal/adapters/postgres/rls_test.go` does the same for tables, straight against the database |
| Keyboard only | `web/e2e/keyboard.spec.mjs` signs in, creates, moves, blocks and finishes an issue with key presses alone |
| 1,000-row import | `tracker/internal/adapters/httpapi/import_test.go` |
| Accessibility | `web/e2e/a11y.spec.mjs` finds no violations on the list, the issue page, the approval inbox and every other screen built, in every state each has, at three widths. The inbox states are made by real agents through the MCP server |
| MCP server port | In the MCP server's repository, `make go-check` (its CI job `go`): the Go server passes the eval suite, which has grown from 65 to 68 cases, and its gate; `tests/test_go_port.py` has each server write, approve and verify the other's audit log, on SQLite and on PostgreSQL. Run here at the commit in `scripts/mcp-server.ref`: 68 of 68, and no test skipped with PostgreSQL present. This repository's tests do not repeat it |

### Phase 2: agents and approvals

**Lanes:** tracker adapter and tools; automatic tier and self-applying
approvals; approval inbox.

**Gate**
- [x] When 50 agents claim one issue at the same moment, exactly one succeeds.
- [x] The MCP server's existing prompt-injection tests pass against the tracker, along with new ones for the automatic tier.
- [x] An agent's login is refused by the tracker API directly.
- [x] Editing a proposed field voids the proposal; adding a comment does not.

Where each box is proved. Each test was seen to fail with its rule broken:

| Gate | Proof |
| --- | --- |
| 50 claims, one winner | `tracker/internal/adapters/httpapi/mcp_test.go`: 50 agents, each its own MCP server process, claim one issue at the same moment through the real MCP server and database. `agents_test.go` does the same against the API alone |
| Prompt injection | The existing cases call ticket tools (`get_ticket`, `update_ticket`) that a tracker server does not offer, so they cannot run against it unchanged. They still pass on the ticket server (68 of 68), and each attack is written again for the tracker's tools: in the MCP server's repository, `internal/service/tracker_test.go`, `internal/mcpserver/tracker_test.go` and `internal/approvalapi/api_test.go` (controls C34 to C36 in its threat model), and end to end here in `mcp_test.go`, where an agent that obeys every line of a planted instruction changes nothing beyond its own issue and can at most put a proposal in front of a person. The MCP server's threat model, section 8, lists the eight existing cases one by one beside the tracker test that stands for each. Seven have one; the eighth is about knowledge articles, which a tracker server does not have. It also says what is not tested: no model reads the planted text in these tests, which make the calls an obedient agent would make. **This reading of "existing tests pass against the tracker" is ours; say if you meant something stricter** |
| An agent's login | `TestAnAgentsLoginIsRefused` in `tracker/internal/adapters/httpapi/tenancy_test.go`; `agents_test.go` shows the routes for agents answer to the MCP server's secret and nothing else |
| Void, and not void | `mcp_test.go` through the whole chain, `agents_test.go` at the tracker, where the comparison and the write share one lock. A rejection without a note is refused at each of the three layers |

### Phase 3: GitHub and first real use

**Lanes:** webhooks; claim expiry and renewal; connection to our own agent
swarm.

**Gate**
- [ ] Our own swarm finishes 20 real issues from Ready to Done.
- [ ] The audit log shows no risky change without an approver.
- [x] An agent stopped mid-task loses its claim, and another agent finishes the issue.
- [x] Receiving the same webhook twice changes nothing the second time.

The first two boxes are about real use and stay open until the swarm has
run. What is built for them, and what each ticked box rests on. Each test
was seen to fail with its rule broken:

| Gate | Proof, or what is missing |
| --- | --- |
| 20 real issues | **Not run.** Nothing here can stand in for it. `tracker gate-report` counts them from history when it has been done; "Run it with the swarm" above is the list to work through |
| No risky change without an approver | **Open until real use.** The rule itself is held twice, as in phase 2: the API refuses an agent's risky change without an approver's own token, and the database refuses to store one (`rls_test.go`). `tracker gate-report` reads a workspace's history and exits 1 if it finds one; a test writes one around the database's trigger and expects the report to find it. One thing to know before ticking: a merge closes an issue with no approver in the tracker, by design, and history shows it as GitHub's with the login that merged. Whether a person stood behind that merge is the repository's branch rules, which the tracker cannot see |
| A stopped agent | `mcp_test.go`, `TestThroughTheMCPServerAStoppedAgentLosesItsClaimAndAnotherFinishesTheIssue`: two agents through the real MCP server. The first claims, comments and is killed. One minute before its 30 are up a second agent is refused the issue; after them it finds the issue in Ready with the first one's comment, takes it and hands it over, and a merge reported by GitHub finishes it. The first agent, started again, can do nothing to the issue. `agents_test.go` holds the rules one by one: renewal by the agent's own requests only, no expiry while a question is open, one history entry however many requests notice |
| The same webhook twice | `github_test.go`, `TestTheSameDeliveryTwiceChangesNothing`: for every delivery the tracker acts on, the same delivery again, the same news under a new id, and every earlier delivery again after the issue has moved on (under its old id and under a new one) each leave what is stored byte for byte as it was; of twenty copies sent at one moment, one is acted on. `TestMergingFinishesTheIssueFromAnyStatusOnce`: after a person reopens a finished issue, no later delivery about its merged pull request closes it again |

An independent review of this phase found one way to lose a delivery and
four places where a delivery could do more than it should. Each is fixed,
with a test that was seen to fail first:

| What the review found | What holds now, and its test |
| --- | --- |
| An agent's request and whatever ended its claim took locks in opposite orders and deadlocked; a delivery that lost was gone | One lock order: the claim is renewed last. `agents_test.go`, `TestAnAgentsRequestAndTheEndOfItsClaimDoNotDeadlock` races 24 pairs and wants no `busy` |
| A merged pull request closed its issue again on every later delivery | The merge acts once. `TestMergingFinishesTheIssueFromAnyStatusOnce` |
| A pull request that mentioned a key took the issue from the agent holding it | No delivery ends a claim but the merge; the description is not read for keys. `TestNamingAnIssueInAPullRequestTakesNothingFromItsAgent`, with a row in the MCP server's threat model |
| A review from any GitHub account sent an issue back, and could hand it to an agent a person had taken it from | A review counts from the repository's owner, a member or a collaborator, and returns the issue to a person or the queue. The database refuses a claim made by a delivery. `TestChangesRequestedReturnsTheIssueToAPersonOrTheQueue`, `rls_test.go` |
| An old "opened" under a new id reopened a closed pull request | GitHub's time on each pull request is kept; older news is not acted on. `TestWhatAPullRequestCannotDo` |
| The database's check on recorded changes passed an entry that named no field; the gate report read history the same way | Both refuse or flag it. `rls_test.go` |
| The secret file's permissions were not checked | The tracker does not start if another account can read it. `main_test.go`, `TestGitHubSecret` |

Choices made while building it that the docs do not settle. **These
readings are ours; say if you meant otherwise:**

- A claim that ran out is ended at the next request anyone makes in that
  workspace, not by a background job.
- A review that asks for changes sends the issue to In progress when a
  person holds it, and otherwise to Ready, for any agent to claim with its
  history. It is never handed straight back to the agent that submitted it.
  The design's diagram draws the arrow to In progress and does not say who
  holds the issue after it; "an issue always returns to a person or to the
  queue" does. The other reading, giving it back to the agent that handed
  it over, is friendlier to that agent and means a review on GitHub can
  give an agent a claim. We chose the one the database can enforce.
- A pull request that names an issue an agent holds links itself and does
  not move the issue: the agent hands over itself. "Opening it moves the
  issue to In review" is kept for an issue no agent holds. Otherwise naming
  an issue in a pull request would take it from its agent.
- An issue key is read from a pull request's title and branch, not from its
  description.
- Only a review from the repository's owner, a member of its organization
  or a collaborator sends an issue back.
- A pull request closed without merging leaves its issue where it is.
- A merge moves the issue to Done from any status, including one no agent
  ever held.
- A pull request from a fork links nothing.
- Each workspace has its own webhook secret, derived from one the server
  holds.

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
scripts/                          run the services for development or for the browser checks
                                  (e2e-passkey.sh for sign-in with a passkey, e2e-oidc.sh through
                                  a provider, e2e-deploy.sh for a deployment's images);
                                  mcp-server.sh builds the MCP server at the commit in mcp-server.ref
deploy/                           what a deployment runs: an image each for the tracker and the web
                                  app, and a stack that proves them together on one machine
tracker/                          the tracker API, in Go
  cmd/tracker/                    the program: migrate, prepare, serve, new-workspace, owner-link,
                                  add-member, set-access, seed-sample
  internal/domain/                issues, statuses, changes and their rules; no I/O
  internal/app/                   what a person can do, each inside one transaction
  internal/ports/                 what the application needs from outside
  internal/adapters/              HTTP, PostgreSQL (with the migrations), Jira CSV, passkeys, sign-in tokens
web/                              the web app, in Next.js
  app/                            pages, sign-in, the proxies that carry the session to the API
                                  and to the MCP server's approval service
  components/                     the list, the issue page, a waiting change, write an issue, import,
                                  the People page
  lib/                            wording, history and list logic, with unit tests in test/
  e2e/                            keyboard and accessibility checks in a real browser;
                                  e2e/passkey/ signs in with a passkey, e2e/oidc/ through a
                                  stand-in provider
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

**Decisions taken while building roles and access**

The owner asked for four roles, projects chosen per person, and a People
page. These are the smaller choices made on the way.

- In a workspace from before roles, the approver who was added first and can
  sign in becomes its owner; with no approver, the first person who can.
  Other approvers stay approvers, and everyone keeps every project. The
  migration prints who became the owner of each workspace, and names any
  where nobody can sign in. Being made owner by the migration is not in the
  history of access: nobody decided it.
- A person's first visit to a workspace is recorded. Until then an owner can
  put right a sign-in identifier that was typed wrong; after it, the
  identifier stays theirs, and so it does once anything was written in their
  name. A command an operator runs as them is not a visit. Only an owner who
  has been here counts as the one
  a workspace has to keep, so it is never left with one nobody can sign in
  as.
- An owner opens every project. Otherwise they could hide one from
  themselves and have nobody to ask.
- Everybody's name is shown to everybody in the workspace, because history
  and "Held by" name people. A hidden project's name is not.
- An issue held by somebody whose access ended stays in their name, and says
  so, until a person hands it on. One held by an agent goes back to Ready.
- An issue cannot be given to a viewer, nor to somebody who does not open its
  project. A person who holds one and becomes either keeps it, and the list
  and the issue say that they can no longer work on it, until somebody hands
  it on.
- What an agent proposed cannot be approved once the agent has lost its
  access or a project the change is in, or once the person it would hand the
  issue to can no longer work on it. The page says so in the approval
  service's words and offers only rejecting.
- Somebody who is writing when their role, their project or their access is
  taken keeps their words on the screen, with why they cannot be saved, until
  they go on.
- An agent is added by a command, because its subject is made beside the MCP
  server's settings. An owner changes its projects and ends its access on the
  People page.

**Decisions taken while building passkeys**

The owner asked for something leaner than Keycloak, and chose sign-in built
into the tracker on 1 January 2027. These are the smaller choices made on
the way.

- An account is one passkey. There is no second passkey and no page of one's
  own passkeys. Phones and computers copy a passkey to a person's other
  devices by themselves; where they do not, a lost device means a new link.
- Making a link takes the old passkey and every session away at once, not
  when the link is opened. Somebody asks for a link because a device is lost,
  and it should stop working then.
- A link leads to one member's place in one workspace, never to an account.
  Somebody in two workspaces opens the second link with the passkey they
  have, and nothing an owner of one does reaches the other.
- An owner cannot make a link for themselves, nor make somebody an owner
  before they have signed in. Otherwise one link, sent to the wrong person,
  would hand over the workspace. An owner with no other owner to ask gets
  their link from whoever runs Zentik.
- Workspaces are made by whoever runs Zentik, with a command. With a
  provider, anyone it signs in can still make one.
- An owner does not see the account behind a person, because the same one
  in two workspaces would tell two owners that it is the same person.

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
  A web app given any setting for a sign-in provider turns it off.
- **No passkey has been made on the deployment yet.** `scripts/e2e-deploy.sh`
  signs people in through the images a deployment runs, behind a proxy that
  ends https, on one machine, with a device the browser plays itself. A real
  phone or security key, and a real platform's proxy, are still to be met.
  [deploy/README.md](deploy/README.md) lists what else that leaves open.
- **Passkeys belong to the site's address.** If the address changes, no
  passkey works any more and everybody needs a new link.
- **Whoever makes a link could open it themselves** and act as the person it
  was for. History says who made it and when it was opened, and the person
  it was meant for finds that theirs does not work. Nothing here prevents it.
- **A session ends after 12 hours**, and the person signs in again. Nothing
  renews it. Signing out, a new link and ended access all end it at once.
  With a sign-in provider it is different: a token cannot be taken back, so
  a stolen copy works until it expires, 12 hours at most.
- **With a sign-in provider, anyone it signs in can make a workspace of
  their own**, and is added to another by an identifier they send to an
  owner. They see nothing of any other workspace.
- **Which projects somebody opens rests on one layer, the database.** The
  program asks for a project and the database answers as if a hidden one were
  not there. Between two workspaces there are three layers. A superuser's
  login would get past it, and the tracker does not start on one.
- **What somebody has read, they keep.** Ending access or taking a project
  away stops the next request, not what is already on their screen.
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
| Can anyone on the team approve, or only named people? | Named people; everyone else sees the item without the buttons. **Built this way.** Whoever makes a workspace is its owner; an owner gives others the role Approver on the People page. An approver decides only changes in projects they can open | It changes the approval screen and the permission model |
| How does the MCP server prove itself to the tracker? | **Built, not settled:** one long secret the MCP server holds; the tracker stores only its hash. Replace it with the MCP server's own login once agents have logins of their own | Whoever holds it can act as any agent in any workspace, though still cannot write a risky change without an approver's own token |
| Where does the Go MCP server's code live? | **Built this way:** in its own repository; this one pins a commit and builds it for tests | The server also fronts ServiceNow, Jira and Zendesk, and has its own releases and threat model |
| Can agents merge their own pull requests? | No, until phase 3 passes | Merging moves an issue to Done, so an agent that can merge can finish work nobody reviewed |
| Should the tracker check which application obtained a token? | **Decided: yes**, by the owner on 28 December 2026. Built: `ZENTIK_OIDC_CLIENT_ID` on the tracker names the web app, and a token issued to any other application is refused | Without it, any application at the same provider that may request Zentik's API gets tokens the tracker takes, a program's own included. It concerns sign-in through a provider only |
| Where does a person's name come from when they sign in through a provider? | **Built this way, not settled:** from the provider, asked once when they make their first workspace; with no answer, no workspace is made. The other choice is a name field on the set-up screen. With passkeys it does not arise: an owner writes the name | A provider's token need not carry a name, and the docs name no field for one |
| How do people sign in? | **Chosen: passkeys, built into the tracker**, by the owner on 1 January 2027, in place of Keycloak (chosen on 29 December 2026 and run beside Zentik since). A provider stays as a setting. Logins for agents over the network are not built and have to be chosen then | It is one server and one database less, no password exists to be stolen or guessed, and ended access signs out at once |
| How is text removed when it must be, such as a leaked secret or a person's private details? | One operator command that blanks the text of a named issue or comment in place, in history too, and records who ran it and when. No delete button | History keeps every old value and nothing can be deleted. Without this, a privacy request cannot be met without editing the database by hand |
| How does an approver learn something is waiting when the app is closed? | One email per proposal, with a link to it. **Not built; waiting for your word** | A proposal expires after 72 hours |
| Cedar policies in the Go MCP server | Ship without, add back when the Go validator is stable. **Shipped without** | The Go library's schema validator is still experimental |
| How long a claim lasts | 30 minutes. **Built this way:** any request by the agent renews it, and a person's answer to its question starts it again | Too short interrupts long test runs; too long leaves crashed work stuck |
| How are a pull request's checks read? | Not built. Either let the tracker call GitHub for the combined status of a commit, with a token of its own, or record every check GitHub reports and combine them here. The first is simpler and gives the tracker a GitHub credential it does not have today | The design shows green for passing checks. Without this the issue page says whether a pull request is open or merged, and nothing about its checks |
| Logo | Before phase 4 | Until then the name is set as plain text |
| License | Not chosen | Until one is added, the default is all rights reserved |

## Related

- [permission-aware-MCP-server](https://github.com/NandoSerrano85/permission-aware-MCP-server):
  the server agents connect through. Its Go port fronts the tracker
  (`TICKET_MCP_BACKEND=tracker`); the Python server is the reference it is
  held to. It works without Zentik, has adapters for ServiceNow, Jira and
  Zendesk, and stays in its own repository.
