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
| `ZENTIK_DEV_SIGNIN=1` | Turns on the development sign-in: a name, no proof. Needs `ZENTIK_DEV_AUTH_SECRET`, the same value the tracker has. Off whenever any `ZENTIK_OIDC_` setting is present |
| `ZENTIK_INSECURE_COOKIE=1` | Lets the session cookie travel over plain HTTP, for a production build on localhost with the development sign-in. A fault beside a sign-in provider |
| `ZENTIK_OIDC_ISSUER` | The sign-in provider, exactly as it names itself. Auth0's ends in a slash. The same value the tracker has |
| `ZENTIK_OIDC_AUDIENCE` | The identifier of Zentik's API at the provider. The same value the tracker has |
| `ZENTIK_OIDC_CLIENT_ID` | This app's client ID at the provider |
| `ZENTIK_OIDC_CLIENT_SECRET` | This app's client secret at the provider, 32 characters or more. It is sent to the provider's token address and nowhere else |
| `ZENTIK_PUBLIC_URL` | This app's own address as people open it, with nothing after it: `https://zentik.example.com` |

The development sign-in answers only requests that reached this app from
the machine it runs on: the address is `localhost` or `127.0.0.1` and no
proxy header names another caller. Anyone else is told to open it locally.

With neither sign-in set up, the sign-in page says so.

### Sign-in through a provider

The five settings above come together. With all five, the sign-in page is one
button. With some and not others, or with the development sign-in beside
them, the page says that sign-in is set up wrongly and nobody can sign in:
this app never falls back to asking for a name.

What happens when a person presses the button:

1. This app makes a state and a PKCE verifier, keeps both in a cookie
   scripts cannot read, and sends the browser to the provider.
2. The person signs in there. The provider sends the browser back to
   `/sign-in/callback` with a code.
3. This app checks that the state is the one this browser was given, then
   trades the code, the verifier and its client secret for an access token.
4. It asks the tracker whether it takes that token. Only then does a session
   begin: the token goes into a cookie scripts cannot read, and is sent to
   the tracker with each request.

This app never decides whether a token is good. The tracker checks its
signature, issuer, audience and expiry on every request. Signing out removes
the cookie and sends the browser to the provider's own sign-out, so the next
person at that browser is asked who they are.

| Rule | Held by |
| --- | --- |
| The development sign-in is off beside any provider setting, a wrong one included | `test/signin.test.ts` |
| A half-made set-up signs nobody in | `test/oidc.test.ts`, "a half-made or unsafe set-up" |
| The provider's addresses must be `https`, or `http` on this machine, and its description must name the configured issuer letter for letter | `test/oidc.test.ts`, "a description that is not this provider's" |
| An answer whose state is not this browser's starts no session and sends the provider nothing; an error is believed no sooner than a code | `test/oidc.test.ts`, "an answer that does not match"; `e2e/oidc/signin.spec.mjs`, "an answer nobody in this browser asked for" |
| Only a signed token of a size a cookie holds starts a session; an opaque one does not | `test/oidc.test.ts`, "only a token the tracker could check" |
| A token the tracker refuses starts no session | `e2e/oidc/signin.spec.mjs`, "a token the tracker will not take" |
| The token is never where a script can read it | `test/signin.test.ts`; `e2e/oidc/signin.spec.mjs`, the first check |
| Nothing the provider or the address bar says is shown: each problem is one of five fixed sentences | `test/oidc.test.ts`, "what the provider says went wrong"; `e2e/oidc/signin.spec.mjs` |
| A sign-in starts only from this site's own page | `e2e/oidc/signin.spec.mjs`, "a sign-in starts only from Zentik's own page" |
| Answers from the provider are read to 64 KB, in 10 seconds, with no redirect followed | `test/oidc.test.ts` |
| A name from the provider is one line of 80 characters at most, with no control characters | `test/oidc.test.ts`, "a name from the provider" |

Each was broken once to see its test fail.

**Setting up Auth0.** These steps have not been run against a real tenant,
and Auth0's documentation could not be opened from where they were written.
Check each against Auth0's own pages.

1. In Auth0, make an **API**. Its identifier is `ZENTIK_OIDC_AUDIENCE`. Keep
   RS256 as the signing algorithm.
2. Make an **Application** of the kind "Regular Web Application". Its client
   ID and client secret are the two settings above.
3. On the application, set **Allowed Callback URLs** to
   `https://your-address/sign-in/callback` and **Allowed Logout URLs** to
   `https://your-address/sign-in`.
4. `ZENTIK_OIDC_ISSUER` is `https://` then the tenant's domain then `/`.
5. Decide who may have an account. Unless sign-ups are turned off at Auth0,
   anyone can make one.

What is known not to be covered:

- **Auth0 itself.** The stand-in follows the standard, and shapes its tokens
  as Auth0 is understood to. A real tenant may differ, for one in whether
  its description offers a sign-out address at all; without one, signing
  out ends the session here and leaves the person signed in at the provider.
- **The name.** Auth0's token for an API carries no name, so when a person
  makes their first workspace this app asks the provider what to call them.
  Where an account has no name of its own, a provider may give the email
  address, and that is what the workspace will show.
- **Many sign-ins at once.** Each finished sign-in costs the provider one
  request, and nothing here limits how many a caller starts.
- **Renewal.** A session lasts as long as its token, 12 hours at most.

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

`make e2e` then runs `scripts/e2e-oidc.sh`, which starts a stand-in sign-in
provider (`e2e/oidc/provider.mjs`), the tracker with `ZENTIK_AUTH=oidc` on a
database login that owns nothing, and this app with no development sign-in,
and runs `e2e/oidc/signin.spec.mjs`. It needs `psql`.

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
