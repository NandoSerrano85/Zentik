# Web app

What people use: the list of work beside the open issue. Next.js, in the
Review design from [DESIGN.md](../DESIGN.md).

Built so far: the list with find, the issue page, the approval inbox, write
an issue, import from Jira, the People page, first run and sign in.

The top of the list is what waits on a person: changes agents proposed and
questions they asked. Someone who is not an approver finds the changes apart,
under "Waiting for an approver", and only the questions under "Needs you"; a
viewer finds nothing there.
What waits is the only place amber appears, apart from the front page's
labelled example. When nothing waits on them it says "Nothing needs you";
when the approval service cannot be reached it says so, and never "nothing".

## Layout

```
app/                  pages and the stylesheet (design tokens at the top of globals.css)
app/api/t/            the proxy to the tracker API. It adds the session's token on the server
app/api/a/            the same for the approval inbox: list, approve one, reject one with a note
app/register/         the page about accounts: nobody can register, and it takes nothing in
app/healthz/          says the app is up, for the hosting platform
components/           Workbench (both panes and all state), IssueList, IssuePane, ChangePane, NewIssuePane, ImportPane
components/PeopleDesk.tsx  who is here, and what each may do and open. For owners
components/ProjectSwitcher.tsx  the project's name, and the other projects this person opens
components/Front.tsx  the shell of every page outside a project; Landing.tsx is the front page
lib/access.ts         roles in words, who can hold an issue, and the history of access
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

A change of access waits the same way: the People page says that somebody's
access ended only once the tracker has ended it.

### Roles on the screen

The tracker decides what a person may do and which projects they open, and
sends them nothing about a project they cannot. The screen only leaves out
what would be refused: a viewer has no field, button or form that changes
anything, "People" and "Add a project" are an owner's, and an issue is
offered only to people who can work in its project. Leaving a control out is
never what keeps somebody from something.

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
they call the route anyway. Which heading a change is listed under is only a
matter of what the screen says; it decides nothing.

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
| `ZENTIK_TRACKER_URL` | Where the tracker API is. Default `http://127.0.0.1:8080`. With a sign-in provider it must be `https`, or `http` on this machine: it is sent people's tokens |
| `ZENTIK_APPROVALS_URL` | Where the MCP server's approval service is (`ticket-mcp approvals`). It is sent people's sign-in tokens, so it must be `https`, or `http` on this machine; any other address is refused and nothing is sent. Unset: this site cannot show or decide what agents propose. Agents can still propose through the MCP server, so where a team has agents the list says that proposed changes cannot be shown, never "Nothing needs you" |
| `ZENTIK_DEV_SIGNIN=1` | Turns on the development sign-in: a name, no proof. Needs `ZENTIK_DEV_AUTH_SECRET`, the same value the tracker has. Off whenever any setting whose name starts with `ZENTIK_OIDC_` is present |
| `ZENTIK_INSECURE_COOKIE=1` | Lets the session cookie travel over plain HTTP, for a production build on localhost with the development sign-in. A fault beside a sign-in provider |
| `ZENTIK_AUTH=passkey` | People sign in with a passkey. The same value the tracker has. It needs `ZENTIK_PUBLIC_URL` and nothing else; beside any setting of another way in, sign-in is closed |
| `ZENTIK_OIDC_ISSUER` | The sign-in provider, exactly as it names itself. The same value the tracker has |
| `ZENTIK_OIDC_AUDIENCE` | The identifier of Zentik's API at the provider. The same value the tracker has. Never the client ID |
| `ZENTIK_OIDC_CLIENT_ID` | This app's client ID at the provider. The same value the tracker has: it takes tokens issued to this application and no other |
| `ZENTIK_OIDC_CLIENT_SECRET` | This app's client secret at the provider, 32 characters or more. It is sent to the provider's token address and nowhere else |
| `ZENTIK_PUBLIC_URL` | This app's own address as people open it, with nothing after it: `https://zentik.example.com` |

The development sign-in answers only requests that reached this app from
the machine it runs on: the address is `localhost` or `127.0.0.1` and no
proxy header names another caller. Anyone else is told to open it locally.

With no sign-in set up, the sign-in page says so.

### Sign-in with a passkey

This is how the deployment is meant to run. The tracker makes and checks
everything; this app carries it between the tracker and the browser, and
keeps the session away from scripts.
[What holds it](../tracker/README.md#signing-in-with-a-passkey) is in the
tracker's threat model.

- `/sign-in` is one button. The browser's own window asks which passkey and
  for a face, a fingerprint or a PIN.
- `/join#…` is where a link leads. The secret part is after the `#`, which a
  browser sends to no server, so it is in no log on the way. The page takes
  it out of the address bar and the Back list at once, says whom and which
  workspace it is for, and spends it only when a passkey has been made or
  shown. The browser's own list of pages visited keeps the address as it was
  opened, and may copy it to the person's other devices: no page can change
  that. Until the link is used, whoever reads that list can use it.
- `/sign-in/passkey/…` takes the four questions behind those pages.

| Rule | Held by |
| --- | --- |
| The session goes into a cookie that scripts cannot read and is never in an answer | `e2e/passkey/signin.spec.mjs`, the first check |
| Every cookie is `HttpOnly`, `Secure`, `SameSite=Lax` and named `__Host-…` | `test/signin.test.ts`; the first check |
| The four questions answer this site's own pages only, judged against `ZENTIK_PUBLIC_URL`, and read 24 KB at most | `e2e/passkey/signin.spec.mjs`, "the four steps answer this site's own pages" |
| Passkeys beside another way in, an unknown `ZENTIK_AUTH`, or an address no passkey can belong to: nobody signs in, and the log says why | `test/signin.test.ts`, "passkeys beside another way in" |
| Signing out ends the session at the tracker, not only here. So does signing in again | `e2e/passkey/signin.spec.mjs`, the first check and "somebody who has a passkey here" |
| A link, once read, is in neither the address bar nor the Back list | `e2e/passkey/signin.spec.mjs`, the first check |
| A link that stops working while its page is open says so, and the keyboard is on what is said | `e2e/passkey/signin.spec.mjs`, "a link that dies while its page is open" |
| Access that ended and was given back is for the next sign-in, and a link stopped with it is offered no more | `e2e/passkey/signin.spec.mjs`, "an owner adds somebody by a link" |
| An owner reads how each person signs in, and who needs a link | `test/access.test.ts`, "an owner reads how each person signs in" |
| A device that does not say who is there signs nobody in, and the link still works after | `e2e/passkey/signin.spec.mjs`, "a device that does not say" |
| What a device or browser says went wrong is never shown; each is a fixed sentence | `test/passkey.test.ts` |
| Joining and signing in work from the keyboard alone, have controls of 44 px and no WCAG 2.2 AA violation axe-core finds | `e2e/passkey/signin.spec.mjs`, "from the keyboard alone and on a phone" |

What is known not to be covered: the checks use a device that Chromium plays
itself (`WebAuthn.addVirtualAuthenticator`), which Firefox and WebKit do not
have. One person has joined with a device of their own, on the deployment;
which devices and browsers work has not been gone through.

To try it on one machine, start the tracker and this app with
`ZENTIK_AUTH=passkey ZENTIK_PUBLIC_URL=http://localhost:3000` and open
`http://localhost:3000`, not `127.0.0.1`: a passkey belongs to a name.

### Sign-in through a provider

For a team that has a sign-in provider of its own. The five `ZENTIK_OIDC_…`
and `ZENTIK_PUBLIC_URL` settings above come together. With all five, the sign-in page is one
button. With some and not others, with a name Zentik does not have, or with
the development sign-in beside them, the page says that sign-in is set up
wrongly and nobody can sign in. The reason goes to the server's log, not to
the page. This app never falls back to asking for a name.

What happens when a person presses the button:

1. This app makes a state and a PKCE verifier, keeps both in a cookie
   scripts cannot read, with its own mark on them, and sends the browser to
   the provider.
2. The person signs in there. The provider sends the browser back to
   `/sign-in/callback` with a code.
3. This app checks that the cookie is one it wrote and that the state is the
   one in it. Only then does it ask the provider anything: it trades the
   code, the verifier and its client secret for an access token.
4. It asks the tracker whether it takes that token. Only then does a session
   begin: the token goes into a cookie scripts cannot read, and is sent to
   the tracker with each request.

This app never decides whether a token is good. The tracker checks its
signature, issuer, audience, expiry and lifetime on every request, and that
it was issued to this application. Signing
out removes the cookie and sends the browser to the provider's own sign-out,
so the next person at that browser is asked who they are. A provider that
offers no sign-out address is not used for sign-in at all. The address is
kept with the session, in a cookie with this app's mark on it, so signing
out does not depend on reaching the provider's description on the day.

| Rule | Held by |
| --- | --- |
| The development sign-in is off beside any `ZENTIK_OIDC_` setting, a wrong or mistyped one included | `test/signin.test.ts` |
| A half-made set-up signs nobody in. Nor does one whose audience is the client ID, or whose tracker is reached over plain http | `test/oidc.test.ts`, "a half-made or unsafe set-up" |
| The provider's description must name the configured issuer letter for letter, offer a sign-out address, and name only `https` addresses (or `http` on this machine when the provider itself is there) | `test/oidc.test.ts`, "a description that is not this provider's" |
| An answer whose state is not this browser's starts no session, sends the provider nothing, not even a read of its description, and leaves a sign-in in progress as it was. An error is believed no sooner than a code | `test/oidc.test.ts`, "an answer that does not match"; `e2e/oidc/signin.spec.mjs`, "an answer nobody in this browser asked for" |
| A sign-in cookie this app did not write is not one, whatever its shape | `test/oidc.test.ts`, "only a cookie this app wrote"; `e2e/oidc/signin.spec.mjs`, "a caller with a cookie of their own making" |
| One sign-in trades one code, however many times and however close together its answer arrives. The server trades 60 a minute at most | `test/oidc.test.ts`, "one sign-in trades one code" and "the same answer arriving twice at one moment"; `e2e/oidc/signin.spec.mjs`, "a caller with a cookie of their own making" |
| One caller trades 20 a minute at most, so it takes three to keep everyone else out. A caller is the address the nearest proxy wrote, the last in `X-Forwarded-For`; what a caller writes at the front of that list counts for nothing | `test/oidc.test.ts`, "one caller cannot use the whole server's share" and "who is asking"; `e2e/oidc/signin.spec.mjs`, "one caller is let trade so many codes a minute" |
| Signing out goes to the provider's sign-out address as it was when the session began, whether or not the provider's description can be read now. Only this app's own note of that address is believed | `test/oidc.test.ts`, "signing out does not depend on reaching the provider's description" and "the sign-out address is kept with the session". That the cookie is set and removed: `e2e/oidc/signin.spec.mjs`, the first check. The one line that hands the cookie to that function is held by reading it, in `app/actions.ts` |
| No token, code, verifier, cookie or secret is in anything written to the log | `test/oidc.test.ts`, "nothing secret is in a reason written to the log". The log has no other source: `logOnce` in `lib/server.ts` is the one place this app writes to it |
| A name this app sends is one the tracker takes unchanged: the two count 80 characters the same way | `test/oidc.test.ts`, "a name this app sends is one the tracker takes as it is" |
| However many ask, the provider's description is read once at a time, and a failed read waits five seconds | `test/oidc.test.ts`, "however many ask" |
| Only a signed token of a size a cookie holds starts a session; an opaque one does not | `test/oidc.test.ts`, "a token this server will never take" |
| A token that lasts longer than 12 hours starts no session, and the tracker refuses it wherever it came from | `test/oidc.test.ts`, the same; `e2e/oidc/signin.spec.mjs`, "the tracker itself refuses a token that lasts a day"; `TestOIDCAcceptsAGoodTokenAndRefusesTheRest` in the tracker |
| A token for the right API, issued to another application, starts no session | `e2e/oidc/signin.spec.mjs`, "a token this server will not take"; `TestOIDCAcceptsAGoodTokenAndRefusesTheRest` and `TestOIDCTakesATokenShapedLikeAuth0s` in the tracker |
| A token the tracker refuses starts no session. Only the tracker's own answers count | `test/oidc.test.ts`, "a session begins only when the tracker itself takes the token"; `e2e/oidc/signin.spec.mjs`, "a token this server will not take" |
| Every cookie is `HttpOnly`, `Secure`, `SameSite=Lax` and named `__Host-…`, so no script reads it and no other site under the same parent domain can plant one | `test/signin.test.ts`; `e2e/oidc/signin.spec.mjs`, the first check. The browser check runs on this machine, where a browser treats plain http as secure; that a cookie stays off plain http elsewhere is the browser's doing |
| Nothing the provider or the address bar says is shown: each problem is one of seven fixed sentences, and the page title says it too | `test/oidc.test.ts`, "what the provider says went wrong"; `e2e/oidc/signin.spec.mjs` |
| A sign-in starts only from this site's own page, judged against `ZENTIK_PUBLIC_URL` and no header a proxy writes | `test/oidc.test.ts`, "a sign-in is begun from this app's own page"; `e2e/oidc/signin.spec.mjs` |
| Answers from the provider are read to 64 KB, in 10 seconds for the whole answer, with no redirect followed | `test/oidc.test.ts`, "the provider is given ten seconds" and the two before it |
| Neither sign-in route is kept by a cache | `e2e/oidc/signin.spec.mjs` |
| A name from the provider is one line of 80 characters at most, with nothing unseen in it. With no name, no workspace is made | `test/oidc.test.ts`, "a name from the provider"; `e2e/oidc/signin.spec.mjs`, the first check and "when the provider gives no name" |
| The provider is asked for a name only after the tracker has taken the token | `e2e/oidc/signin.spec.mjs`, the last check |

Each was broken once to see its test fail.

**Behind a proxy.** This app is meant to sit behind one proxy that ends
TLS, as on Railway. Nothing in sign-in reads `X-Forwarded-Proto` or
`X-Forwarded-Host`: every redirect is built from `ZENTIK_PUBLIC_URL`, and
cookies are `Secure` whatever the proxy says, so a proxy that writes those
headers wrongly cannot cause a loop or a plain-http cookie. If
`ZENTIK_PUBLIC_URL` is not the address people open, sign-in fails at the
provider, which refuses the callback address, and nobody is signed in.

**Which provider.** The code names none, so any that follows the standard
needs settings and no code. What it must do: publish an
`end_session_endpoint`; give a signed (JWT) access token for Zentik's API
that says in `azp` which application it was issued to; and let that token's
life be set to 12 hours or less. It must refuse every callback address but
`/sign-in/callback` and every sign-out address but `/sign-in`, both here.
Who may have an account is decided there.

Keycloak 26.8 was set up and checked against this code until 1 January 2027,
when passkeys took its place; its set-up is in this repository's history,
before `deploy/keycloak` was removed. Nothing tries a real provider now, and
no other ever was.

**The first sign-in on a new deployment.** Do this before anyone else is
given the address: against a real provider this is the only test there is.
It can be tried on one machine first: the tracker and this app started as above,
`ZENTIK_PUBLIC_URL=http://localhost:3000`, and
`http://localhost:3000/sign-in/callback` and `http://localhost:3000/sign-in`
allowed at the provider as the callback and sign-out addresses. Use
Chrome or Firefox for it: a browser that will not keep a `Secure` cookie
from plain http, even on this machine, cannot hold the session.

| Step | What should happen | If not |
| --- | --- | --- |
| Start the tracker | It starts | It names the setting that is wrong. "read the provider's configuration" means `ZENTIK_OIDC_ISSUER` is not the provider's address exactly as it writes it |
| Open `/sign-in` | One "Sign in" button | "Sign-in is set up wrongly": the reason is in this app's log, once |
| Press it | The provider's own sign-in page | "not set up to work together": this app's log names what the provider's description of itself lacks, such as `end_session_endpoint`. An error page at the provider: the callback address is not allowed there |
| Sign in there | The set-up page, with your sign-in identifier at its foot, or a workspace | "not set up to work together": this app's log says whether the token was opaque (no API with that identifier), too long, or lasts over 12 hours. "did not accept it": the **tracker's** log says why, in one line beginning "a sign-in token was refused": the audience or issuer, the lifetime, the clock, or `azp` |
| Make a workspace | The workspace opens, and shows your name as the provider has it | "did not say what to call you": the provider's user-info gave no name. An email address in place of a name: that is what the account holds |
| Sign out | The provider's sign-out, then `/sign-in` | An error page at the provider: the sign-out address is not allowed there. A page asking you to confirm: the provider did not take the ID token as proof |
| Press "Sign in" again | The provider asks who you are | You are let in without being asked: the provider did not end its session, and a shared computer is not safe to leave |

If "did not accept it" is shown and the tracker's log says the token "was
not issued to the application named by ZENTIK_OIDC_CLIENT_ID", and the
client ID is right, then the provider does not put `azp` in its token as
this was built to expect. Stop there: do not remove the
check to get past it.

What is known not to be covered:

- **Any real provider**, as said above.
- **Signing out when the provider is down.** The browser is sent to the
  provider all the same and shows that the page could not be opened. The
  person is signed out here and not there, and can see that something went
  wrong.
- **The ID token in the address.** Signing out puts the provider's ID token,
  which holds the person's name, in the address of the provider's sign-out
  page, so it reaches the browser's history and the provider's log. That is
  how the standard sign-out works; without it a provider may ask the person
  to confirm.
- **The name.** A token need not carry a name, so when a person makes their
  first workspace this app asks the provider what to call them.
  Where an account has no name of its own, a provider may give the email
  address, and that is what the workspace will show. The answer is used as
  a name only; that it names the same person as the token is not checked,
  because this app reads no token.
- **Keeping everyone out for a minute.** One caller trades 20 codes a
  minute and the whole server 60, so a caller with three addresses, each
  finishing 20 sign-ins a minute, keeps others from signing in while they
  do. People already signed in are not affected. That was chosen over
  letting the same caller spend the provider's own limit, which keeps
  everyone out for longer. A caller is told apart by the last address in
  `X-Forwarded-For`. With no proxy in front, or with two, every caller
  looks the same and the limit for one is the limit for all: 20 a minute.
  A limit by address that holds against a determined caller belongs at
  the proxy in front of this app.
- **Renewal.** A session lasts as long as its token, 12 hours at most, and
  cannot be ended early from the server's side: signing out removes the
  token from the browser, and a copy taken before then works until it
  expires.

`next dev` can write an `AGENTS.md` here with rules for coding agents. Both
generated blocks are switched off in `next.config.ts`, so the only
instructions for agents in this repository are ones its owner wrote.

### Pages before sign-in

`/` shows what Zentik is to someone who is not signed in, or whose session
has ended. Someone signed in goes to their project, or to first run if they
are in no team, where they also find the identifier an owner needs to add
them (with a provider; with passkeys everybody arrives by a link). In a team with no project open to them they are told whom to ask. An
agent's login is shown the same page with a line that says why it is
refused. `/sign-in` is the way in. `/register` says that
accounts are opened by hand for now.

- For someone with no session, the front page and `/register` read nothing
  from the tracker. They set no cookie and hold no form, field or button.
- `test/routes.test.ts` keeps the whole list of addresses the app answers. A
  new one fails there until it is added.
- Nobody can register. An owner adds people on the People page;
  [deploy/README.md](../deploy/README.md) says how the first owner gets in.
- The example on the front page is invented, drawn with the same change
  block the inbox uses, and labelled as an example.
- CI runs the checks of these pages, and of the pane that leads to what
  waits (`e2e/open-pane.spec.mjs`), in Firefox and WebKit too:
  `ZENTIK_E2E_BROWSER=firefox` or `webkit`. WebKit is Safari's engine, not
  Safari, and has no forced colours, so that one check is not run there. No check here has been made on a real phone or with a screen
  reader.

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

`make e2e` then runs `scripts/e2e-passkey.sh`, which starts the tracker with
`ZENTIK_AUTH=passkey` on a database login that owns nothing, and this app,
and runs `e2e/passkey/signin.spec.mjs`. It makes its workspaces and first
links with the operator's commands. `scripts/e2e-deploy.sh` runs the same
file against the images a deployment runs, behind https.

Then it runs `scripts/e2e-oidc.sh`, which starts a stand-in sign-in
provider (`e2e/oidc/provider.mjs`), the tracker with `ZENTIK_AUTH=oidc` on a
database login that owns nothing, and this app with no development sign-in,
and runs `e2e/oidc/signin.spec.mjs`. It needs `psql`, and removes the
database login it makes.

- `e2e/keyboard.spec.mjs`: the pages before sign-in, stop by stop, with the
  way in as the first stop on sign-in; the page about accounts takes nothing
  in and no address takes a sign-up; then sign in, create, move, block and finish an issue
  with key presses alone, then approve, reject with a note, answer and take
  back the same way; a change paints within 100 ms; on a phone, one pane at
  a time and every control of the inbox 44 px or more.
- `e2e/people.spec.mjs`: an owner adds somebody who opens one project of two,
  and nothing in the pages they are sent names the other, in text, address
  or data; a viewer is offered no change; an issue is offered only to people
  who can work on it.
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
