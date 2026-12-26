# Web app

What people use: the list of work beside the open issue. Next.js, in the
Review design from [DESIGN.md](../DESIGN.md).

Built so far: the list with find, the issue page, the approval inbox, write
an issue, import from Jira, first run and sign in.

The top of the list is what waits on a person: changes agents proposed and
questions they asked. It is the only place amber appears. When nothing
waits it says "Nothing needs you"; when the approval service cannot be
reached it says so, and never "nothing".

## Layout

```
app/                  pages and the stylesheet (design tokens at the top of globals.css)
app/api/t/            the proxy to the tracker API. It adds the session's token on the server
app/api/a/            the same for the approval inbox: list, approve one, reject one with a note
components/           Workbench (both panes and all state), IssueList, IssuePane, ChangePane, NewIssuePane, ImportPane
lib/format.ts         wording: statuses, button names, times
lib/history.ts        turns a stored change into the sentence and lines shown
lib/proposals.ts      turns a stored proposal into its heading, lines and the name of its button
lib/list.ts           where a changed issue sits in the list before the server answers
test/                 unit tests for lib/
e2e/                  keyboard and accessibility checks in a real browser
```

The session token is kept in a cookie that scripts cannot read. The browser
never talks to the tracker itself; it calls `/api/t/...` on this app, which
refuses requests from other origins.

A change shows at once and is saved after. If the tracker refuses it, the
screen goes back to what is stored and says why.

A decision on a proposal is the one exception: pressing the button shows at
once that it was sent, and "Applied" only when the server says so. The
server may find the proposal void, and the screen must not have claimed
otherwise.

### What an approver is shown

The lines of a waiting change are built from the proposal the MCP server
stored: the old value it recorded and the new value it would write. The
agent's reason is shown under them, labelled "reason, not checked", and is
never used for the heading, the lines or the button. The button names the
result. There is no way to decide more than one change at a time, here or
in the route behind it.

This app does not decide who may approve. It passes the signed-in person's
own token to the MCP server's approval service, which asks the tracker who
that is; the tracker checks the same token again before it writes. Someone
who is not an approver sees the change and no buttons, and is refused if
they call the route anyway.

If the tracker cannot be reached while an approved change is being written,
the change stays in the list. The screen says the approval did not finish and
offers only to approve it again, which writes it once. While an operator has
the MCP server paused (`ticket-mcp mode paused`), nothing is listed or
decided, and the list says so in place of "Nothing needs you".

Questions come from the tracker's own list of issues that wait on an answer,
not from the rows this screen has loaded, so one on an issue far down a long
section is still shown. `e2e/outage.spec.mjs` stops the approval service and
checks what a person then sees: a decision that could not be sent is not
shown as made, the list says it could not check, and the proposal is still
there to decide when the service is back.

A proposed new issue names the project it would go to, in the heading, in
the lines and on the button. A decision the server refuses is shown in the
server's own words, and what waits is read again, so no button offers what
would be refused. An answer, and taking an issue back, show at once and are
called done ("Answered.", "Taken back.") only when the tracker has recorded
them; an answer that was not recorded comes back in its field. Where a team
has agents and this site has no approval service configured, the list says
that proposed changes cannot be shown here, not "Nothing needs you".

### Claims and GitHub

While an agent holds an issue, its page shows the claim meter: the minutes
left over a 2px bar, 96px wide, filled by the share of 30 minutes that
remains. The time comes from the tracker (`claim.expires_at`); the page only
counts it down, and shows no meter while the agent waits on an answer, when
no time is running. The words carry it, the bar is hidden from a screen
reader, and it is not a live region.

History tells what GitHub reported as GitHub's: "octocat, on GitHub, merged
the pull request". The login is GitHub's name for whoever did that, not a
member, so such an entry has no member's mark. Where the tracker does not
know who did it (a pull request retitled or reopened, or news heard late)
the line names nobody: "GitHub reported a pull request". A claim that ran out reads
"builder-1's claim ran out". A linked pull request shows its state: open,
merged, or closed without merging.

## Run

Easiest from the repository root, which starts the tracker as well:

```bash
make dev
```

By itself:

```bash
npm ci
```

```bash
ZENTIK_TRACKER_URL=http://127.0.0.1:8080 npm run dev
```

| Setting | Meaning |
| --- | --- |
| `ZENTIK_TRACKER_URL` | Where the tracker API is. Default `http://127.0.0.1:8080` |
| `ZENTIK_APPROVALS_URL` | Where the MCP server's approval service is (`ticket-mcp approvals`). It is sent people's sign-in tokens, so it must be `https`, or `http` on this machine; any other address is refused and nothing is sent. Unset: this site cannot show or decide what agents propose. Agents can still propose through the MCP server, so where a team has agents the list says that proposed changes cannot be shown, never "Nothing needs you" |
| `ZENTIK_DEV_SIGNIN=1` | Turns on the development sign-in: a name, no proof. Needs `ZENTIK_DEV_AUTH_SECRET`, the same value the tracker has |
| `ZENTIK_INSECURE_COOKIE=1` | Lets the session cookie travel over plain HTTP, for a production build on localhost |

The development sign-in answers only requests that reached this app from
the machine it runs on: the address is `localhost` or `127.0.0.1` and no
proxy header names another caller. Anyone else is told to open it locally.

Without `ZENTIK_DEV_SIGNIN` the sign-in page says that sign-in is not set
up. Sign-in through an OpenID Connect provider is not built, because the
provider is not chosen.

`next dev` can write an `AGENTS.md` here with rules for coding agents. Both
generated blocks are switched off in `next.config.ts`, so the only
instructions for agents in this repository are ones its owner wrote.

## Test

```bash
npm run typecheck
```

```bash
npm test
```

The browser checks need the tracker, the MCP server's approval service and
this app running, so run them from the root. They add agents of their own,
each a real MCP server process:

```bash
make e2e
```

- `e2e/keyboard.spec.mjs`: sign in, create, move, block and finish an issue
  with key presses alone, then approve, reject with a note, answer and take
  back the same way; a change paints within 100 ms; on a phone, one pane at
  a time and every control of the inbox 44 px or more.
- `e2e/a11y.spec.mjs`: axe-core finds no WCAG 2.2 AA violations on any
  screen or state, at desktop, tablet and phone widths; and with nothing
  waiting, nothing on the page is amber.
- `test/contrast.test.ts`: text and edges meet WCAG 2.2 AA, and the
  stylesheet uses amber only on what waits on a person.
- `test/proposals.test.ts`: the words an approver reads come from the
  stored values.

One check by itself:

```bash
scripts/e2e.sh --test-name-pattern="approval inbox, phone" e2e/a11y.spec.mjs
```
