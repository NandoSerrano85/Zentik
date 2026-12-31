# Zentik MVP: design doc

Dec 24, 2026 · Fernando

> Copied from the working doc on 2026-12-24. The layout in "What it looks like" describes the first idea, a board of columns. The chosen design, Review, shows the same work as a list beside the open item: see [DESIGN.md](../DESIGN.md). Everything else here still stands.

## Summary

A fast issue board where people and AI agents work the same queue. Agents claim work, link a pull request and hand it back for review. Risky changes wait in an approval inbox until a person decides.

- **For:** software teams that already run coding agents and want one place to see and control them.
- **First user:** our own agent swarm. **First outside user:** one engineering team, for two weeks.
- **Different because:** an approval covers one exact change, is given where the agent can’t reach it, and is kept in a tamper-evident log.
- **Not in the MVP:** sprints, custom fields, custom workflows, roadmaps, time tracking, SSO, mobile apps, built-in AI chat.

## What it looks like

Three screens carry the product, and one rule runs through them: **amber appears only where a person is needed.** Someone who opens the board sees what is waiting on them before reading a card.

### Board

- People have round avatars and agents have square ones, so nobody relies on color to tell them apart.
- The bar under an agent’s card is its claim running down. At zero, the issue goes back to Ready.
- Backlog and Done stay folded to a count, which leaves the width for live work.

### Issue page

![The issue page in the Review design](images/review-desktop-issue.png)

- Acceptance criteria are their own field, because they are what an agent works to and what a reviewer checks.
- People and agents share one activity history.
- **Take it back** ends an agent’s claim at once.

### Approval inbox

![A waiting change in the Review design](images/review-desktop-change.png)

- Each item shows the exact change that will be written, old value beside new. The agent’s reason sits below it, marked as unchecked.
- The button names the result (“Raise to Urgent”), not a bare “Approve”.
- There is no “approve all”. Someone approving in bulk is not reading.

### Rules for every screen

| Rule | Target |
| --- | --- |
| Accessibility | WCAG 2.2 AA; every action works from the keyboard |
| Speed | A drag, claim or edit shows on screen within 100 ms |
| Desktop | Three open columns, with Backlog and Done folded |
| Tablet | Columns scroll sideways; the issue opens as a side panel |
| Phone | One column at a time; the approval inbox is the start page |
| Touch | Buttons at least 44 px high |
| Color | Neutral, plus amber for “needs you”, red for blocked, green for passing checks; always with words or a shape |
| Type | One sans-serif for text, one monospace for issue keys |
| Theme | Light and dark, following the device |

## How work moves

Five fixed statuses, the same for people and agents.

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

An issue always returns to a person or to the queue.

- **Claiming:** one agent holds an issue at a time, for 30 minutes. Any activity by that agent renews the claim. An agent holds one issue at once.
- **Running out:** the issue returns to Ready with its history, so the next agent sees what was tried.
- **Asking a person:** an agent can flag a question at any point. The card turns amber and its claim pauses until someone answers.
- **GitHub:** a pull request that names the issue key links itself. Opening it moves the issue to In review, and merging moves it to Done.
- **Merging stays in GitHub:** the tracker never merges. The repository’s branch rules decide who can.

## Agent permissions and approvals

Agents do routine work freely, propose anything that changes what the team is building, and can never delete.

| MCP tool | What it does | Approval |
| --- | --- | --- |
| `find_ready_issues` | Lists unblocked issues open to agents | None |
| `search_issues`, `get_issue` | Reads issues in the agent’s projects | None |
| `claim_issue`, `release_issue` | Takes an issue or gives it back | None |
| `add_comment` | Posts progress on its own issue | None |
| `submit_for_review` | Links the pull request and moves its own issue to In review | None |
| `ask_person` | Flags a question and pauses the claim | None |
| `propose_change` | Creates or closes an issue; changes assignee, priority, description, criteria or blockers | A person |
| `check_change` | Says whether a proposal is waiting, applied, rejected or void | None |

Deleting, changing permissions and reading other workspaces are not tools at all.

**How a proposal is approved**

1. The agent proposes one exact change. Nothing is written.
2. A person approves or rejects it in the inbox.
3. On approval, the server applies the change itself. The agent never receives a token.
4. If one of the fields involved changed in the meantime, the proposal is void and the agent must propose again. A new comment does not void it.
5. An unanswered proposal expires after 72 hours.

Issue text is treated as untrusted. An instruction hidden in a description can, at worst, make an agent propose something a person then sees.

## Setting up a workspace from the web

Added on 31 December 2026, by the owner's decision. Before it, people were added and repositories linked only with a command on the server, by whoever runs it. A route for either lets more people do it, so what that opens is written down here, with the test that holds each rule. The tests are in `tracker/internal/adapters/httpapi/settings_test.go` unless another file is named.

| What could go wrong | What stops it | Held by |
| --- | --- | --- |
| A member names themselves, or a friend, an approver, and so gets a say over what agents change | Only an approver may add people, link a repository, or read the settings or the webhook's secret. The tracker checks; the screen only says so | `TestOnlyAnApproverSetsUpTheWorkspace` |
| Someone names another person's sign-in as an agent of their own workspace. A sign-in that is an agent's anywhere is refused everywhere, so that person is shut out | No route adds an agent, and a request that says `kind` is refused. Adding agents stays with whoever runs the server | `TestNobodyAddsAnAgentFromTheWeb` |
| Someone names an agent's sign-in as a person of their own workspace, and the MCP server no longer finds that agent | A sign-in added from the web always begins with the sign-in provider's address, which an agent's subject does not unless the operator gave it one | `identity/subject_test.go` |
| A mistyped ID makes a member who can never sign in | The likely mistakes are refused: an email address, another provider's ID, half of one. What is left cannot be told from a right one, and the screen says to check it | `identity/subject_test.go` |
| Another workspace's settings or secret are read | The tenancy tests walk every route, these four among them | `tenancy_test.go` |
| The webhook's secret leaks | It is this workspace's own, never the server's. It is in no other answer, and the page asks for it only when an approver presses the button. Whoever holds it can move the status of issues in this workspace's linked projects, which an approver can do anyway | `TestTheWebhookSecretIsTheWorkspacesOwn` |

What is left:

- **Nobody is asked before they are added.** Someone who knows a person's ID can put them in a workspace, and it is then among the workspaces that person sees. Nothing of theirs is shown to it.
- **A member's role cannot be changed, and a member cannot be removed,** from the web or by a command. An approver added by mistake stays one.
- **Who added whom is not recorded.** History is about issues.

## MCP server: port to Go

[The Python server](https://github.com/NandoSerrano85/permission-aware-MCP-server) is ported to Go first with no change in behavior, then extended for the tracker. Both backend services are then in one language, and the server installs as a single binary.

- **Cost:** 9,781 lines of source, plus 13,055 lines of tests and evals to port or re-point.
- **Timing:** version 0.3.0 has no release tag yet, so there are no installed users to migrate.
- **Not a speed gain:** the Python server’s own time is about 2.3 ms per call at the median, in the repository’s quick benchmark with an in-memory backend.
- **SDK:** Go is [Tier 1](https://modelcontextprotocol.io/docs/sdk), the same as Python and Rust.
- **Proof of a faithful port:** the same 65 eval cases run against both servers, and each can verify the other’s audit log.

### What the tracker needs from the port

| Part of the server | Needed for |
| --- | --- |
| Core, SQLite and the four existing tools | Phase 2 |
| Remote mode, agent logins and PostgreSQL | Phase 2 |
| Approval page and its API | Phase 2 |
| Tenants | Phase 4, when a second workspace joins |
| ServiceNow, Jira, Zendesk, Slack, push, Cedar | Not needed by the tracker |

### What changes after the port

1. A tracker adapter beside the ServiceNow, Jira and Zendesk ones, plus the new tools above.
2. An automatic tier for routine agent actions. The Python server makes every change from an agent with its own login wait for a person.
3. Approved changes apply themselves. In the Python server the agent still has to commit, usually with a one-time token a person passes back.
4. Proposals last 72 hours instead of 10 minutes.
5. An approval depends on the fields it touches, not on every edit to the issue.

Items 2 and 3 loosen or rework existing controls, so each needs its own entry in the threat model and its own injection tests before it merges.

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

Agents have one way in, and it goes through the MCP server.

- **No side door:** agents never get a tracker API key. The API accepts agent writes only from the MCP server’s own identity.
- **Second check:** the API refuses a delete by an agent, and any risky change that arrives without an approver on record, even from the MCP server.
- **One owner each:** the tracker owns issues and claims. The MCP server owns permissions, proposals and the audit log, in its own schema.
- **Layout of both Go services:** hexagonal, with domain, ports and adapters. HTTP, PostgreSQL and GitHub are adapters. They stay separate programs, because the MCP server also works without the tracker.

### Data the tracker stores

| Table | Holds | Rule the database enforces |
| --- | --- | --- |
| `workspaces`, `members` | Teams, and who belongs | Row-level security on every table below |
| `projects` | Name, key, linked repository | Key unique in a workspace |
| `issues` | Title, description, criteria, status, priority, assignee, version | Status is one of the five |
| `blockers` | Which issue waits on which | No issue blocks itself |
| `claims` | Agent, issue, expiry | One row per issue, so two agents cannot both hold it |
| `comments` | Text, author, person or agent | Author required |
| `events` | Every change: who, what, old and new value | Rows can be added, never edited |
| `pull_requests` | Repository, number, state, checks | One row per pull request |

## Build phases

Four phases. None starts until the gate before it passes; inside a phase, the lanes can run in parallel.

### Phase 1: core and board

- **Lanes:** database and API; board and list; issue page; Jira CSV import; Go port of the MCP server.
- **Gate:**
  - Tests that try to read or change another workspace’s data fail to, on every endpoint and table.
  - A person can create, move, block and finish an issue using only the keyboard.
  - A 1,000-row Jira CSV imports, and the summary lists every row it skipped and why.
  - An automated accessibility check finds no violations on the three screens.
  - The Go MCP server passes all 65 of the Python server’s eval cases, and each verifies the other’s audit log.

### Phase 2: agents and approvals

- **Lanes:** tracker adapter and tools; automatic tier and self-applying approvals; approval inbox.
- **Gate:**
  - When 50 agents claim one issue at the same moment, exactly one succeeds.
  - The server’s existing prompt-injection tests pass against the tracker, along with new ones for the automatic tier.
  - An agent’s login is refused by the tracker API directly.
  - Editing a proposed field voids the proposal; adding a comment does not.

### Phase 3: GitHub and first real use

- **Lanes:** webhooks; claim expiry and renewal; connection to our own agent swarm.
- **Gate:**
  - Our own swarm finishes 20 real issues from Ready to Done.
  - The audit log shows no risky change without an approver.
  - An agent stopped mid-task loses its claim, and another agent finishes the issue.
  - Receiving the same webhook twice changes nothing the second time.

### Phase 4: one outside team

- **Work:** onboarding, plus fixes from their first two weeks.
- **Gate:** they still use it daily after two weeks, and agree to pay a named price.
- **If it fails:** stop and decide whether the approval layer is worth more as an add-on to Jira. The Python server already has a Jira adapter, not yet run against a real site.

## Decisions to make before the swarm starts

| Decision | Recommendation | Why it matters |
| --- | --- | --- |
| Can agents merge their own pull requests? | No, until phase 3 passes | Merging moves an issue to Done, so an agent that can merge can finish work nobody reviewed |
| Sign-in provider | **Chosen: Keycloak, run by us beside Zentik** (29 December 2026, in place of Auth0, chosen the day before and never tried). An OpenID Connect provider that supports logins for programs | People and agents both need accounts, and the MCP server expects an outside provider |
| Where the code lives | One new repository for the tracker; the MCP server stays in its own | The MCP server is public and useful without the tracker |
| Typeface and logo | Typeface chosen (Fira Sans, see DESIGN.md); logo before phase 4 | The name is Zentik. Phases 1 to 3 can use the name as plain text |
| How long a claim lasts | 30 minutes | Too short interrupts long test runs; too long leaves crashed work stuck |
