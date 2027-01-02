# Tracker API

The service that owns issues: workspaces, projects, issues with criteria and
blockers, comments, history, and Jira CSV import. Go, PostgreSQL 16 or newer; CI and the deployment run 18.

It follows [the design doc](../docs/design-doc.md). Agents work through it by
way of the MCP server, which holds what they propose; GitHub's deliveries
move issues.

## Layout

Hexagonal. Dependencies point inward only.

```
cmd/tracker/                 the program: migrate, serve, new-workspace, owner-link, add-member, set-access, seed-sample
internal/domain/             issues, statuses, changes and their rules. No I/O
internal/app/                what a signed-in person can do. One transaction each
internal/ports/              what the application needs: a store, a token verifier
internal/adapters/httpapi/   the HTTP API
internal/adapters/postgres/  the store, and the migrations it embeds
internal/adapters/jiracsv/   reads a Jira CSV export
internal/adapters/passkeys/  checks what a passkey's device answers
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
ZENTIK_AUTH=passkey ZENTIK_PUBLIC_URL=https://zentik.example.com go run ./cmd/tracker serve
```

```bash
ZENTIK_AUTH=passkey ZENTIK_PUBLIC_URL=https://zentik.example.com go run ./cmd/tracker new-workspace --name "Checkout team" --owner "Dana Reyes"
```

The second command prints the link Dana joins by. `go run ./cmd/tracker help`
lists every command and setting.

`ZENTIK_AUTH` says how people sign in, and there is one way at a time:
`passkey`, `oidc` for a sign-in provider, or `dev` on a developer's machine.
With `passkey`, any setting of the other two stops the tracker from starting
(`TestOnlyOneWayToSignInIsSet`). "Signing in with a passkey", below, says what
it holds and where.

### Through a sign-in provider

```bash
ZENTIK_AUTH=oidc ZENTIK_OIDC_ISSUER=https://id.example.com ZENTIK_OIDC_AUDIENCE=https://zentik.example.com/api ZENTIK_OIDC_CLIENT_ID=zentik-web go run ./cmd/tracker serve
```

With `ZENTIK_AUTH=oidc` the tracker takes a token only if the provider named
by `ZENTIK_OIDC_ISSUER` signed it, it has not expired, its audience
includes `ZENTIK_OIDC_AUDIENCE`, and it was issued to the application named
by `ZENTIK_OIDC_CLIENT_ID`. All three settings are needed: with one missing
the tracker does not start. The issuer is checked against the provider when
the tracker starts, so a wrong value stops it there.

- **The issuer is written exactly as the provider writes it.** Some
  providers' end in a slash and some do not. Written any other way, the
  tracker does not start.
- **The audience is the identifier of the API**, the name Zentik's API was
  given at the provider, such as `https://zentik.example.com/api`. It is not
  the web app's client ID. The ID token a sign-in also produces names the
  web app, so the tracker refuses it.
- **A person's sign-in subject is the issuer, a bar, and the provider's own
  identifier for them**: `https://id.example.com|d158cfef-938c-…`.
  That whole text is what the People page and `add-member --subject` take.
  Somebody with a login and no workspace is shown theirs on Zentik's first
  screen, to send to an owner; the last part is also beside each person in
  the provider's list of users.

- **A token may live 12 hours at most**, from when it was issued to when it
  expires. A token cannot be taken back, so a copy of one works until it
  expires; this is how long that can be. The provider must be set to give
  tokens of 43200 seconds or less, or the tracker refuses every token. The
  life is counted from the date the token gives, so that date must have come: a token dated more
  than five minutes ahead of this server's clock is refused, and so is one
  that expires before it was issued. The five minutes are for a provider
  whose clock runs a little ahead. Every route checks tokens through the
  one verifier, the approver's token on an agent's write included, and the
  approval service checks none of its own: it hands the person's token to
  the tracker.

- **Only the web app's tokens are taken.** `ZENTIK_OIDC_CLIENT_ID` is the
  web app's client ID, the same value the web app has. A provider signs a
  token for the API for any application it lets ask, and for a program
  asking for itself with no person behind it. The token's `azp` says which
  application it was issued to; the tracker refuses a token whose `azp` is
  anything else, or missing. The client ID can never be the audience: the
  tracker does not start if they are the same.

- **Why a token was refused is in the log, and nowhere else.** The caller
  gets the same reply whatever was wrong. The log gets one line, "a sign-in
  token was refused", with one of six fixed sentences: the signature,
  issuer or audience; expired; no subject; the lifetime; the clock; or the
  application. Nothing from the token is in it, and each sentence is
  logged once a minute at most, so a caller sending bad tokens cannot fill
  the log. `TestRefusalsDoNotFillTheLog` holds the limit.

`TestOIDCTakesATokenShapedLikeAuth0s`,
`TestOIDCAcceptsAGoodTokenAndRefusesTheRest` and
`TestOIDCFailsAtStartWhenTheIssuerIsWrong` hold the first five, and the
sentence for each refusal, with tokens made for the tests. No real provider
is tried any more: until 1 January 2027 a real Keycloak was, and its tokens
were taken as these are.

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

A deployment does both steps with one command, run as the owner before the
tracker starts:

```sh
ZENTIK_MIGRATE_DATABASE_URL=postgres://owner... ZENTIK_LOGIN_PASSWORD=... tracker prepare
```

It migrates, then makes sure `zentik_login` exists, can sign in with the
password given, and can switch to `zentik_app` and do nothing else. Run
again, it changes only the password. It gives no role rights and takes
none away. If a role of that name can already do more, it stops and
leaves the role as it was. "More" is one rule, in `ownRights`:

- it is a superuser, can bypass row-level security, can create roles or
  databases, or can read the database as a replica;
- it is a member of any other role;
- it holds `zentik_app` with the right to give it to others, with its
  rights unasked (so that undoing `SET ROLE` takes nothing away), or
  without the right to switch to it;
- it is tied to anything in any database of the server: something it
  owns, something it was granted directly, default privileges or a policy
  that names it. This is read from `pg_shdepend`, where PostgreSQL keeps
  every such tie, so a kind of object nobody thought of is still seen;
- it has settings of its own (`ALTER ROLE ... SET`).

`prepare` says the login is ready only after signing in as it and
switching to `zentik_app`. The password is 32 or more letters and digits,
because it goes into the tracker's database address. It is never sent to
the database server: the server is sent what PostgreSQL would have stored
for it. That stored form is in the statement, so a server set to log
statements writes it down; with a password this long it cannot be turned
back into the password. `prepare` takes the owner's address only as
`ZENTIK_MIGRATE_DATABASE_URL`, so that the address `serve` uses is never
taken for it. `TestTheLoginPrepareMakesHasNoRightsOfItsOwn`,
`TestALoginThatAlreadyHasRightsIsRefused` (16 cases),
`TestAPlainRoleThatIsAlreadyThereIsSetUpLikeANewOne`,
`TestALoginThatCannotSignInIsNotCalledReady` and
`TestTheLoginsPasswordIsLongAndPlain` hold this.

`serve` refuses to start on a login the same rule speaks of
(`TestTheServerSeesWhatItsLoginWasGranted`), and while it holds
`ZENTIK_MIGRATE_DATABASE_URL` or `ZENTIK_LOGIN_PASSWORD`, which are for
`prepare` alone (`TestServeRefusesWhatOnlyPrepareMayHold`). With `ZENTIK_AUTH=dev` it starts
and logs a warning instead, so that one local address is enough on a
laptop.

In both modes `serve` serves only once the database has had the last
migration it was built with: it waits a minute for that, then stops and
names it (`TestServeWaitsForTheMigrationsItNeeds`).

`ZENTIK_AUTH` has no default: without it, `serve` does not start.

`ZENTIK_AUTH=dev` accepts tokens signed with `ZENTIK_DEV_AUTH_SECRET`
instead of a provider's. In this mode `serve` listens on this machine only
and refuses any other `ZENTIK_LISTEN_ADDR`; no setting lifts that. It exists
for development and for the browser checks. The image a deployment runs is
built with `-tags deployment` and does not hold it at all.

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

## Who may do and open what

A person has one role: `viewer` reads, `member` also writes, `approver` also
decides what agents propose, `owner` also manages people, projects and
GitHub. Each can do all the one before it can. An agent has no role; what it
may do is in [Agents](#agents). A person or an agent opens every project of
the workspace, or the ones listed for them. An owner opens every one.

| Rule | Where it is held | Proof |
| --- | --- | --- |
| A project somebody cannot open is not there for them: its issues, comments, history, blockers, claims and pull requests, its name, and any answer that would give it away | The database alone, by a restrictive policy on each of those tables. The program has no second check | `postgres/access_test.go`: `TestAProjectIsHiddenFromWhoeverCannotOpenIt`, table by table; `httpapi/access_test.go`: `TestAHiddenProjectAnswersLikeOneThatIsNotThere`, `TestNothingReadNamesAHiddenProject` |
| A role writes what it may and no more | The program, per route, and the database by triggers on every table | `TestEveryRouteAnswersToTheRolesItIsFor` fails if a route names no least role; `TestEachRoleWritesWhatItMayAndNoMore` goes past the program |
| Only somebody here, in a role that approves, who opens every project a change touches can be its approver | The program and the database | `TestAnApproverDecidesOnlyWhereTheyCanLook`, `TestAnApprovalNeedsSomebodyWhoOpensTheProject` |
| Ended access opens nothing, from the next request | The program and the database | `TestEndedAccessOpensNothing` |
| A workspace keeps an owner who has signed in, also when two step down at once | The database, under a lock on the workspace | `TestAWorkspaceKeepsAnOwner`, `TestTheLastOwnerStays` |
| A member's row stays one person's: once it was signed in with, its identifier never changes, and only that person's own request says that it was. A command an operator runs in their name does not. Anything written in their name settles it too, since the tracker from before roles let people in and did not record it | The database; the program for commands | `TestASignInCanBePutRightUntilItIsUsed`, `TestASignInIsNotPutRightOnceTheyHaveWritten`, `TestAMemberCannotBeMadeIntoAnother`, `TestASignInInUseIsNotPutRight`, `TestAddMemberAndSetAccess` |
| Who is in a workspace, and its name, are read only from inside it; what GitHub delivered, by a delivery alone | The database, by restrictive policies on `members`, `workspaces` and `github_deliveries` | `TestOnlySomebodyInsideReadsWhoIsHere` |
| What an owner of one workspace writes changes nothing about a person's others | A person's sign-in is looked up among people, an agent's among agents; the People page adds only people | `TestOneWorkspaceDoesNotDecideAnothersSignIn` |
| Every change of access an owner makes is recorded, and cannot be edited | The database refuses to change `member_events` | `TestAnOwnerManagesWhoIsHere`, `rls_test.go` |
| Two requests that meet leave what one after the other would | Row locks, and the version in the write itself | `turns_test.go`: an agent taking an issue as it loses the project, two owners and one person, a sign-in put right as it is used |
| An owner who ends an agent's access is not kept waiting by it | An agent's requests that write take its row one at a time, in line with the owner; those that read take nothing | `TestABusyAgentDoesNotKeepAnOwnerWaiting` |
| How long an answer takes does not tell a hidden issue from a missing one | The project is looked for first, among those the asker opens, and without it no issue is looked at | `TestAHiddenIssueIsMissedWithoutALookAtIssues` |
| Work done in nobody's name writes only its own | The database: a delivery writes no access and no claim, the end of a claim removes only one that ran out, moves its issue and writes the line that says so only while that claim is there, and a question between tables writes nothing | `TestTheDatabaseLimitsWhatADeliveryFromGitHubWrites`, `TestTheEndOfAClaimWritesNothingElse`, `TestAskingWritesNothing` |
| The server's role makes no tables, temporary ones included, so none can stand in for one these rules ask | The database | `TestNothingRunsAroundTheServersRole` |
| Names and identifiers hold only what can be seen | The program | `TestCleanNameTakesOnlyWhatCanBeSeen`, `TestCleanSubjectCountsCharacters`, `TestWhatIsSaidOfAPersonIsLimited` |

An issue that waits on one in a hidden project says how many such blockers it
has (`hidden_blockers`) and nothing about them; in history the other issue is
"an issue you cannot open". It counts as blocked for everybody, or an agent
would start work that is not ready. Two database functions look across
projects for this, and give back a number and a yes or no, and only about
an issue the asker can open.

What this does not do:

- It does not hide people from each other. Whoever is in a workspace sees
  the name and role of everybody in it, and of what somebody else opens only
  the projects they open too.
- It does not take back what somebody has read.
- Free text can still name a hidden project: a person or an agent that opens
  both can write one's name in the other.
- One pull request belongs to one issue. Linking one that an issue in a hidden
  project already has is refused as "already linked to another issue", which
  says that there is one and not which.
- It does not tell letters of two alphabets apart. A name in Cyrillic can
  look like one in Latin; the identifier on the People page tells them
  apart.
- It does not keep an agent's login out of every workspace. If an owner
  somewhere adds an agent's identifier as a person, that sign-in is a person
  there, and may make a workspace of its own. It opens nothing of the agent's
  team by that. The other way round is worse: if an agent's row anywhere
  refused a sign-in, a stranger could shut a person out.
- Two requests that both end run-out claims and then take another issue can
  each hold what the other wants. PostgreSQL ends one of them; the caller is
  told that the workspace is busy, and nothing is written.
- The database takes the time a claim is judged by from the program
  (`app.now`), so that one clock decides. Somebody who can run statements as
  the server could end an unpaused claim early.
- Whom the migration made an owner is printed when it runs and is not in the
  history of access.

What an agent read is the reason to limit it. Text hidden in an issue can
have an agent repeat, in a comment on its own issue, what it can read
elsewhere, so give an agent the projects its work needs and no more.

## Signing in with a passkey

With `ZENTIK_AUTH=passkey` the tracker keeps the accounts itself. There are
no passwords, and nothing else to run.

**How it goes.** An owner adds somebody on the People page and gets a link,
once. They send it to that person. Whoever opens it makes a passkey on their
device, which ties it to this site's address, and they are in. From then on
they press "Sign in" and their device asks for a face, a fingerprint or its
PIN. If the device is lost, an owner makes them a new link. The first owner
of a workspace, and an owner with no other owner to ask, get theirs from
whoever runs the tracker (`new-workspace`, `owner-link`).

**What is kept.** For each account its passkey's public key, which opens
nothing by itself. For each link and each session the SHA-256 of 32 random
bytes, so a copy of the database signs nobody in. An account is one passkey
and has no name; `members` says what it opens, by the subject
`passkey:<account>`.

| Rule | Where it is held | Proof |
| --- | --- | --- |
| The only way to an account is a link, made by an owner for one person, or by an operator for an owner. A passkey nobody gave a link for cannot be stored | The database, by triggers: a passkey is for the account the link being shown makes | `TestTheDatabaseHoldsTheRulesOfSigningIn`, `TestALinkWorksOnce` |
| A link works once, for 72 hours, until a newer one is made or the person's access ends. Giving the access back does not bring the link back, and which of two links is the newer is not a clock's to say. Two who open it at one moment: one is in | The database, under a lock on the link; the program says why | `TestALinkWorksOnce`, `TestANewLinkEndsWhatCameBefore`, `TestALinkOpenedWhileItIsReplaced`, `TestALinkOfSomebodyWhoseAccessEndedMakesNothing`, `TestTheNewerLinkIsTheOneMadeLater` |
| Making a link ends the old passkey's access to that workspace, every session of it there and every older link, at once | The database moves the member to an account that does not exist yet, in the same write | `TestANewLinkEndsWhatCameBefore`, `TestALinkIsInHistoryAndReplacesWhatWasThere` |
| What a link replaced stays replaced: a passkey that was used in a workspace before opens no link there, and its owner is told to make a new one | The database; the program says why | `TestAPasskeyThatWasHereOpensNoLink`, `TestANewLinkIsNotOpenedByWhatItReplaced`, `TestSomebodyAddedAgainMakesANewPasskey` |
| A link is about one place in one workspace. Whoever makes links in one has no say over, and learns nothing of, the same person's place in another. The People page names no account. An owner who looks at a link they made, before it is opened, can read the id of the account it will make, which opens nothing. Nor does a member's `version` tell: opening a link counts one up, whichever passkey opened it | The database; the program leaves `sign_in` empty for a passkey | `TestALinkIsAboutOneWorkspace`, `TestOpeningALinkIsANewVersion` |
| Opening a link gives the place it is for and no more: not a role, a name or a project, nor a line in anybody else's history | The database, by `each_source_writes_only_its_own` and the trigger on `members` | `TestOpeningALinkGivesNothingElse`, `TestTheDatabaseHoldsTheRulesOfSigningIn` |
| No link makes a new owner. Where people use passkeys, nobody is made an owner before they have one here: not a person waiting for a link, nor one whose sign-in is still a provider's | The program and the database | `TestNobodyBecomesAnOwnerByALink`, `TestWhoComesInByALinkIsNoOwnerYet`, `TestAnOwnerIsToldHowEachSignsIn` |
| An owner makes no link for themselves, which would sign them out before they had opened it | The program alone. The database takes one in an owner's own name, because that is what `owner-link` makes | `TestNobodyBecomesAnOwnerByALink` |
| A workspace keeps an owner who can sign in, also when two make each other a link at once, or one makes a link while the other ends their access. One who waits for a link is not counted, nor is one whose sign-in is a provider's where people use passkeys | The database, under a lock on the workspace; the program takes the lock first and tells the second owner why | `TestTwoOwnersCannotLockEachOtherOut`, `TestTwoOwnersActingOnEachOther`, `TestAnOwnerWhoWaitsForALinkIsNotLeft`, `TestAnOwnerWhoSignsInAnotherWayIsNotLeft` |
| Who made a link, and when it was opened, are in the history of access and cannot be left out | The database writes both lines itself | `TestALinkIsInHistoryAndReplacesWhatWasThere` |
| A device's answer counts only whole: made for this site's exact address, by the passkey it names, after the device saw who was there, to a question this tracker asked for this purpose in the last five minutes (ten for a link's, which is read before anybody presses), and once | The program, with [go-webauthn](https://github.com/go-webauthn/webauthn); once, by the database | `TestADevicesAnswerIsTakenOnlyWhole`: 15 spoiled answers, each tried to sign in and to join, and 12 more that are another's, for another question, late or repeated |
| A passkey that was copied is noticed, on devices that count: a count that does not go up signs nobody in | The program and the database | `TestACopiedPasskeyIsNoticed`, `TestAPasskeysCountOnlyGoesUp` |
| A session lasts 12 hours. Signing out ends it. A new link, and ended access, end it for that workspace at once and for good: access that is given back is for the next sign-in | The database numbers links and sessions as they come, and moves the number a member is counted from, which no statement can set; the program asks for it on every request | `TestEndingAccessSignsOut`, `TestANewLinkIsNotOpenedByWhatItReplaced`, `TestASessionEndsInOneWorkspaceAlone`, `TestNobodySaysWhereSignInsCountFrom`, `TestASessionEndsForGood` |
| When a session cannot be looked up just now, or a provider's keys cannot be read, nobody is told that they are signed out, and no approver that nobody approved | The program | `TestAnUnansweredLookupIsNoRefusal`, `TestOIDCKeysThatCannotBeReadAreNoRefusal` |
| Somebody whose access is newer than their session is told to sign in again, and nobody else learns that the workspace is there | The program | `TestASessionEndsInOneWorkspaceAlone` |
| A passkey, a session, a link and the tracker's key are read only by whoever shows the one they name. A query that forgets to say which finds nothing | The database, by row-level security forced on all four tables | `TestARowOpensOnlyToWhoeverShowsIt` |
| The server's role removes nothing but a session whose time has passed, and can change only the columns that change. It stores no link that is used already and no session that has ended | The database's grants | `TestWhatTheServersRoleMayDoToSignIn`, `TestSessionsWhoseTimeHasPassedGo` |
| A stranger's request leaves no row, and is read to 24 KB, 16 KB of it a device's answer | The program: a question carries the tracker's own mark and its time, so none is kept | `TestWhatAStrangerSendsIsLimited` |
| Nobody makes a workspace for themselves, and with a provider none of this answers | The program | `TestFromTheFirstLinkToSigningInAgain`, `TestWithAProviderThereAreNoPasskeys` |

Each rule was broken once in the code to see its test fail.

**Why there is no limit on tries.** Nothing here can be guessed: a link, a
session and a question's mark are 32 random bytes or made from them, and a
passkey is a signature. What a stranger can do is make the tracker work, as
on any public address. A limit by caller belongs at the proxy in front.

**An agent cannot sign in with one.** A link is made for people only, and an
agent that reads issue text has no route that makes, shows or opens one.

What this does not do:

- It does not stop whoever makes a link from opening it themselves and acting
  as that person. History says who made it and when it was opened, and the
  person it was for finds that theirs does not work. An owner can already
  give anybody any role; what this adds is another's name.
- It does not say whose passkey was copied, nor stop the copy for good. The log
  says that there may be two of one; an owner who learns whose makes that
  person a new link. Passkeys that devices copy by themselves do not count.
- It does not end a provider's token. With `ZENTIK_AUTH=oidc`, access that is
  ended is refused at once, and a token from before works again if the access
  is given back while the token lasts, which is 12 hours at most.
- It does not know whether a link reached the right person. Whoever opens it
  first has the place. It is sent by whatever means the owner trusts.
- It does not prove which device a passkey is on: any maker is taken, and
  most passkeys are copied between a person's devices by Apple, Google or a
  password manager. Who gets into that account there has the passkey.
- It does not survive a change of address. Passkeys belong to
  `ZENTIK_PUBLIC_URL`; if that changes, everybody needs a new link.
- It does not take a workspace from passkeys to a provider. The other way there
  is `owner-link`, and the owner makes links for the rest. This way nobody's
  sign-in can be changed, because somebody who has signed in keeps theirs, and
  the commands find no owner to act as. So choose a provider before people
  have joined, or keep passkeys.
- It has no command to change the key that questions are marked with. That key
  signs nobody in: who has it, from a stolen backup, still needs a passkey to
  answer, and each answer still works once.
- It does not sign programs in. An agent is held to the MCP server's secret,
  as below.

## The API

All bodies are JSON. Errors are `{"error": {"code", "field", "message"}}`,
and the message is written to be shown to a person.

| Route | What it does |
| --- | --- |
| `GET /healthz` | Says the service is up |
| `POST /v1/sign-in/options` | What a browser needs to ask a device for a passkey. No sign-in. These five answer with `ZENTIK_AUTH=passkey` only |
| `POST /v1/sign-in` | Takes the device's answer and begins a session. No sign-in |
| `POST /v1/links/look` | Whom a link is for and where, and what a browser needs to make a passkey. The link is not spent. No sign-in, but the link |
| `POST /v1/links/open` | Takes the device's answer, spends the link and begins a session. No sign-in, but the link |
| `POST /v1/sign-out` | Ends the session it is sent with |
| `GET /v1/me` | Who you are, your sign-in identifier (`sign_in`), and the workspaces you are in |
| `POST /v1/workspaces` | Creates a workspace with you as its owner. Refused with passkeys: whoever runs the tracker makes them |
| `GET /v1/workspaces/{workspace}` | Its members, and the projects you can open |
| `POST /v1/workspaces/{workspace}/projects` | Creates a project. Owners |
| `GET /v1/workspaces/{workspace}/people` | Everybody, with role, projects, how they sign in (`signs_in`: `passkey`, `link`, `provider` or null), whether they have (`signed_in`), and until when a link waits for them (`link_until`). Owners |
| `POST /v1/workspaces/{workspace}/people/{member}/link` | Makes somebody a new link and answers with it, once. Needs the `version` you read. Passkeys only. Owners |
| `GET /v1/workspaces/{workspace}/people/{member}/history` | Changes to one person's access, newest first, 50 at a time; `before` takes the last number of the page before. Owners |
| `POST /v1/workspaces/{workspace}/people` | Adds a person, with a role and projects. An agent is added by a command. Owners |
| `PATCH /v1/workspaces/{workspace}/people/{member}` | Changes a role or projects, puts right a `sign_in` nobody has used yet, or ends access (`ended`) and gives it back. Needs the `version` you read. Owners |
| `GET /v1/workspaces/{workspace}/projects/{project}/issues` | The list, by status. `q` finds, `status`, `offset` and `limit` page |
| `POST /v1/workspaces/{workspace}/projects/{project}/issues` | Writes an issue |
| `POST /v1/workspaces/{workspace}/projects/{project}/imports/jira-csv` | Imports a Jira CSV export, sent as the body |
| `GET /v1/workspaces/{workspace}/issues/{issue}` | One issue with its blockers and history |
| `PATCH /v1/workspaces/{workspace}/issues/{issue}` | Changes fields. Needs the `version` you read; a stale one gets 409 |
| `GET /v1/workspaces/{workspace}/proposals/{proposal}` | Whether an agent's proposal was `written`, and then in which `issue` and by whose approval. It writes nothing. One in a project you cannot open reads as not written. Approvers |
| `PUT`, `DELETE /v1/workspaces/{workspace}/issues/{issue}/blockers/{blocker}` | Adds or removes a blocker. A loop is refused |
| `POST /v1/workspaces/{workspace}/issues/{issue}/comments` | Adds a comment |
| `DELETE /v1/workspaces/{workspace}/issues/{issue}/claim` | Takes an issue back from the agent holding it, at once |
| `POST /v1/workspaces/{workspace}/issues/{issue}/answer` | Answers the question an agent is waiting on; its claim runs again |
| `POST /v1/github/{workspace id}` | Takes one delivery from GitHub. See "GitHub" below |

Unless the table says otherwise, reading takes any role and writing takes
Member. There is no route that deletes an issue or a member.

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
tracker add-member --workspace checkout-team --as <your subject> --kind agent --name builder-1 --subject <the agent's subject> --projects CHK
```

`--projects` takes the keys of the projects the agent can open, or `all`;
without it nothing is added. `tracker set-access` changes them later, ends
its access (`--end`) or gives it back (`--restore`), as an owner can on the
People page. `--as` is an owner's subject, or with passkeys their name in
the workspace.

The secret must be 32 characters or more, and only its SHA-256 is given to
the tracker. Without `ZENTIK_MCP_TOKEN_SHA256` the routes for agents refuse
everyone; a value that is not 64 hex digits stops the server. Whoever holds
the secret can act as any agent in any workspace, so keep it where only the
MCP server reads it. It cannot write a risky change: that needs a person.

Two limits of this arrangement, which stand until agents have logins of their
own:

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
says how, under "In front of the Zentik tracker".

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

### Claims

An agent holds an issue for 30 minutes. Every request the MCP server makes
for that agent, a read included, starts the 30 minutes again, for the issue
that agent holds and no other. A person's answer to its question starts them
again too. While a question is open the claim is paused and cannot run out;
`claim.expires_at` is null then.

A claim that ran out is ended the next time anyone who can open its project,
person or agent, makes a request in that workspace: the issue returns to
Ready, and history gains an
`expired` entry in the agent's name, dated when the time ran out. There is
no background job. A workspace nobody is using has nobody waiting on its
queue either, and a job that reads every workspace would need a database
role that row-level security does not confine. So an issue may still read
"In progress" in the database after its time is up, and never in an answer
from this API.

Of any number of requests that notice at once, one ends the claim and writes
the entry. An agent whose claim has ended is refused on that issue as any
other agent would be, and is told the three ways a claim ends.

One lock order: everything that touches an issue and its claim locks the
issue first. An agent's claim is therefore renewed as the last step of its
request, after the request has locked whatever issue it works on. Renewing
first would hold the claim while reaching for the issue, the other way
round from a person taking the issue back or a merge finishing it, and the
two would deadlock. A test races them and wants neither told `busy`.

### GitHub

A pull request that names an issue key links itself. Opening it moves the
issue to In review, and merging it moves the issue to Done. The tracker
never calls GitHub and never merges: it reads what GitHub delivers.

Set-up, once per server and then per project:

```bash
(umask 077 && head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' > github-secret)
```

```bash
ZENTIK_GITHUB_WEBHOOK_SECRET_FILE=github-secret tracker serve
```

```bash
tracker link-repository --workspace checkout-team --as <your subject> --project CHK --repository acme/checkout
```

```bash
ZENTIK_GITHUB_WEBHOOK_SECRET_FILE=github-secret tracker webhook-secret --workspace checkout-team --as <your subject>
```

`link-repository` prints the address to give GitHub, which ends in the
workspace's id. `webhook-secret` prints the secret to give GitHub for that
workspace. In the repository's settings add a webhook with that address,
content type `application/json`, that secret, and the events "Pull requests"
and "Pull request reviews". `link-repository` with an empty `--repository`
unlinks the project.

Who is believed:

- The file holds the server's secret, 32 characters or more. GitHub is never
  given it. Each workspace's webhook secret is derived from it and the
  workspace's id (HMAC-SHA256), so nothing is stored, and the administrators
  of one team's repository, who can read their webhook's secret, hold
  nothing that signs a delivery to another team's workspace.
- A delivery is taken only if its `X-Hub-Signature-256` is the HMAC-SHA256
  of the body under the secret of the workspace in the address. The
  comparison takes constant time. Until it passes, nothing in the request is
  acted on, and every refusal reads the same (401), whether or not the
  workspace exists.
- Without `ZENTIK_GITHUB_WEBHOOK_SECRET_FILE` the address refuses everyone.
  A file that cannot be read, a file that any other account on the machine
  can read (any mode wider than `600`), or a secret shorter than 32
  characters, stops the server. Whoever reads that file can sign for every
  workspace.
- A body over 1 MiB is refused (413).

What a delivery can do, and all it can do:

| GitHub says | The tracker does |
| --- | --- |
| A pull request was opened, reopened, made ready, or edited while open | Links it to the first issue key it names: in its title, then its branch. The description is not read. One pull request links one issue, for good |
| It is open and not a draft, its issue is In progress, and no agent holds the issue | Moves the issue to In review |
| The same, and an agent holds the issue | Links it and nothing more. The agent keeps its claim and hands over with `submit_for_review` |
| It was merged | Moves its issue to Done, from any status, and ends a claim on it. This happens once, on the delivery from which the tracker learns of the merge. A pull request first seen as it is merged still counts |
| Anything later about a merged pull request | Nothing. Merged is final, and an issue a person reopened stays open |
| It was closed without merging | Records that. The issue stays where it is, for a person to decide |
| A review asked for changes, its author is the repository's owner, a member or a collaborator, and the issue is In review | Moves it to In progress if a person holds it, otherwise to Ready |
| Anything older than what is already known of that pull request | Nothing. GitHub's own time on the pull request is kept, and deliveries may arrive late or out of order |

What it cannot do:

- Touch an issue of a project that is not linked to the repository the
  delivery names, or of another workspace. Two workspaces may link the same
  repository; each acts only on deliveries sent to its own address.
- Link a pull request whose branch is in another repository (a fork).
  Anyone can open one.
- Take an issue from the agent that holds it. An agent acts on its own
  issue only, and writing another issue's key in a pull request is no way
  round that: the pull request links, and the holder carries on. Only the
  merge ends a claim.
- Give an agent an issue. No delivery makes, renews or pauses a claim. An
  issue a review sends back goes to a person or to the queue.
- Write a title, a description, a priority, an assignee, a comment, a
  blocker, a member or a project, create an issue, or make or change a
  claim. The database refuses each of these in a transaction that handles a
  delivery, whatever the code does (`0003_github_and_expiry.sql`). It also
  refuses a history entry whose recorded change does not name its field.
- Put its own text anywhere. A pull request's title and branch are searched
  for issue keys (the first 10,000 bytes of each, 20 keys at most) and then
  dropped, and its description is not read: none of it is stored or shown.
  Only the repository, the number, the state, GitHub's time on the pull
  request and a GitHub login are kept, each checked against the shape
  GitHub gives it.

History shows these as GitHub's: `actor_id` is null. `github_login` names
whoever did what the entry says (opened the pull request, merged or closed
it, asked for changes) and is left out where the tracker cannot say who that
was: a pull request retitled so that it links, reopened or made ready, or a
merge it heard of late from some other delivery. That login is no member of
the workspace. Entries of these
kinds (`pull_request_opened`, `pull_request_merged`, `pull_request_closed`,
`changes_requested`) can be written at no other time, and nobody else can
write an entry without a member.

The same delivery twice changes nothing the second time. Its
`X-GitHub-Delivery` id is recorded in the transaction that acts on it, and a
delivery that says what is already so writes nothing either. The answer is
`{"changed": true}` or `{"changed": false}`.

GitHub often reports a pull request before the agent that opened it calls
`submit_for_review`. The report links the pull request and leaves the issue
with its agent; the agent's call then moves it to In review, once. Where a
project names its repository, an agent cannot hand over a pull request from
any other.

What this trusts, said plainly:

- **Merging closes an issue with no approver in the tracker.** That is the
  design ("merging stays in GitHub"). Who may merge is decided by the
  repository's branch rules, so "an agent cannot close an issue without a
  person" holds only if those rules require a person's review and stop an
  agent's GitHub account from merging its own pull request. The tracker
  cannot check this. Set the rules before linking a repository.
- Anyone who can open a pull request from a branch in the linked repository
  can link it to an issue of that project by naming its key in the title or
  branch, and the link is permanent. If the issue is In progress and no
  agent holds it, it moves to In review. A review from the repository's
  owner, a member or a collaborator can send an In review issue back. Both
  are ordinary moves a person can undo; neither can reach Done. Merging
  that pull request finishes the issue it names, which is the point above.
- Who counts as a reviewer is GitHub's `author_association` on the review,
  which GitHub fills in and signs with the rest of the body.
- GitHub signs the body, not the delivery id. Someone who captured a
  delivery in transit could send it again under a new id. An old one is not
  acted on once anything newer is known of its pull request, and nothing
  about a merged pull request is acted on twice. What remains: the newest
  delivery about a pull request, sent again before anything newer arrives,
  can repeat the one ordinary move it first made if a person has moved the
  issue back meanwhile. It cannot finish an issue, end a claim or undo a
  merge.
- A delivery that finds the tracker busy for five seconds is answered 503
  and written nowhere. GitHub does not send it again by itself; "Redeliver"
  in the repository's webhook settings does, and it is then acted on. The
  lock order above removes the one way this was known to happen.
- To change the server's secret, every linked repository's webhook must be
  given its new secret. Deliveries signed with the old one are refused from
  the restart on; GitHub's "Redeliver" sends them again.

Not built: the `checks` of a pull request are never updated. GitHub reports
checks per commit and per app, several to a pull request, and telling
"passing" from "one of three passed" needs either a record of each or a
call to GitHub, which this server does not make. The column stays `none`.

### The phase 3 gate, from history

```bash
tracker gate-report --workspace checkout-team --as <your subject>
```

It prints the issues agents took from Ready, handed over, and that are Done
now; how many changes by agents needed an approver and name one; every
change by an agent that needed one and names none, or names someone who may
not approve; and every issue a merge on GitHub moved to Done, with the login
that merged. It exits 1 if there is a change with no approver. The database
refuses to store one, so that list is empty unless a rule was got around; a
test writes several around the trigger, as only a superuser can, and
expects this report to find each. The report and the trigger read history
the same way: a recorded change that does not name its field counts as
risky in both.

The merges are listed because nobody approved them here. "No risky change
without an approver" holds for them only through the repository's branch
rules, and the list is what to check against those rules. It reads only.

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
- `internal/adapters/postgres/access_test.go` and
  `internal/adapters/httpapi/access_test.go`: roles and projects, first
  straight against the database and then on every route. See "Who may do and
  open what".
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
- `internal/adapters/httpapi/github_test.go`: the phase 3 gate "receiving
  the same webhook twice changes nothing the second time", for every
  delivery acted on: the same delivery again, the same news under a new id,
  an old delivery after the issue moved on, and twenty copies at once. Also
  here: a delivery must be signed with its own workspace's secret; what a
  pull request's text, a fork, an unlinked repository and a late delivery
  cannot do; where a review that asks for changes sends an issue.
  `rls_test.go` holds the database's half: what a transaction that handles a
  delivery is refused, and that nobody else writes history with no member.
- `agents_test.go` also holds claims: one runs out after 30 idle minutes and
  is renewed by its own agent's requests and nobody else's; a paused one
  does not run out; of many requests that notice, one ends it.
- `mcp_test.go`, phase 3: an agent killed mid-task loses its claim, and
  another agent, through the real MCP server, finds the issue with what the
  first one wrote, takes it, hands it over, and the merge finishes it.
- `internal/adapters/httpapi/issues_test.go`: the life of an issue, refused
  input, and many people changing one issue at once.
- `internal/adapters/httpapi/import_test.go`: a 1,000-row Jira export.
