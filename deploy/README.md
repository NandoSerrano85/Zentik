# Deploying Zentik

What a deployment runs, and how it is proved before anything is hosted.
It runs on Railway since 29 December 2026: "On Railway" below says how it
is set up there and what was seen, and "Not proved" what is still open.
People sign in there with passkeys since 2 January 2027.

## What runs

| Part | Built from | Reached by | Holds |
| --- | --- | --- | --- |
| Web app | `deploy/web/Dockerfile` | People, over https | No secret |
| Tracker | `deploy/tracker/Dockerfile`, `tracker serve` | The web app and agents, over https | A database login with no rights of its own |
| Prepare | The tracker's image, `tracker prepare`. Runs once for each deploy and stops | Nobody | The address of the database's owner |
| Zentik's database | PostgreSQL 18 | The tracker and prepare | |

Each image is built from the repository's root, from base images named by
digest, and none runs as root.

Why prepare is apart from the tracker: the tracker that serves never holds
the owner's address. `tracker prepare` migrates, then makes sure the login
`zentik_login` exists with the password given and nothing but the right to
switch to `zentik_app`. If a role of that name can already do anything
more, prepare stops and changes nothing. The tracker in turn refuses to
serve on such a login, by the same rule, and refuses to serve while it
holds the owner's address or the login's password. The rule is spelled out
in [tracker/README.md](../tracker/README.md), "The database login".

## Settings

Every secret is made by the platform or at the moment of deploying. None
is written in this repository, in a chat or in a ticket.

| Setting | Web | Tracker | Prepare |
| --- | --- | --- | --- |
| `ZENTIK_AUTH=passkey` | yes | yes | |
| `ZENTIK_PUBLIC_URL`, the web app's https address, the same in both | yes | yes | |
| `ZENTIK_TRACKER_URL`, the tracker's https address | yes | | |
| `ZENTIK_DATABASE_URL`, as `zentik_login` with the password below | | yes | |
| `ZENTIK_MIGRATE_DATABASE_URL`, as the database's owner | | never: it does not start with it | yes |
| `ZENTIK_LOGIN_PASSWORD`, 32 or more letters and digits | | never: it does not start with it | yes |

Passkeys belong to `ZENTIK_PUBLIC_URL`. Settle the address before the first
person joins: after a change nobody's passkey works, and everybody needs a
new link.

With a sign-in provider of your own in place of passkeys, see
[web/README.md](../web/README.md#sign-in-through-a-provider). Choose before
people join: a workspace goes from a provider to passkeys, and not back.

The tracker's image listens on port 8080 and the web app's on 3000, both
plain http: the platform's proxy ends https.

Not set on a first deployment, and what that means: without
`ZENTIK_MCP_TOKEN_SHA256` the tracker's routes for agents refuse everyone,
and without `ZENTIK_GITHUB_WEBHOOK_SECRET_FILE` its address for GitHub
does. People can sign in and work; agents and GitHub come after.

## What stops a wrong deployment

Each of these stops the part from starting. None is a warning.

| If | Then | Held by |
| --- | --- | --- |
| The tracker is given development sign-in, on any listen address | It does not start: the image is built without it (`-tags deployment`), so no setting turns it on | `scripts/e2e-deploy.sh` tries it listening to everyone and to itself only |
| The database has not had the last migration the tracker was built with | It serves nothing, waits a minute for prepare, then stops and names the migration. A database that is further on is accepted, so an older version can be put back | `TestServeWaitsForTheMigrationsItNeeds`, `TestTheServerSeesWhetherItsMigrationsRan`; `scripts/e2e-deploy.sh` starts one early |
| The tracker is given the owner's database address to serve with, or any login that can do more than switch to `zentik_app` | It does not start | `TestAPrivilegedDatabaseLoginIsRefusedOutsideDevelopment`, `TestTheServerSeesWhatItsLoginWasGranted`; broken once in `deploy/local/compose.yaml` |
| The tracker is given the owner's address or the login's password beside its own | It does not start | `TestServeRefusesWhatOnlyPrepareMayHold`; `scripts/e2e-deploy.sh` tries both on the image |
| The tracker is set up for passkeys with another way's settings beside them, with no address, or with one no passkey can belong to | It does not start | `TestOnlyOneWayToSignInIsSet`, `TestTheAddressIsReadStrictly` |
| Prepare is given no owner's address, or a short or odd password | It stops before touching the database | `TestPrepareNeedsTheOwnersAddressAndAPassword`, `TestTheLoginsPasswordIsLongAndPlain` |
| A role named `zentik_login` can already do more than switch to `zentik_app`: by what it is, what it belongs to, how it holds `zentik_app`, anything it owns or was granted anywhere on the server, or settings of its own | Prepare stops and leaves it as it was | `TestALoginThatAlreadyHasRightsIsRefused`, 16 cases |
| The login is set up but cannot sign in | Prepare does not say it is ready | `TestALoginThatCannotSignInIsNotCalledReady` |
| The web app is missing a setting, or has those of two ways of signing in | Sign-in is closed, and its log says which setting | `web/test/signin.test.ts` |

The password prepare gives the login is never sent to the database server:
the server is sent what PostgreSQL would have stored for it, so no setting
of the server's can write the password to a log.
`TestTheLoginPrepareMakesHasNoRightsOfItsOwn` records everything sent and
looks for it.

**An assumption this rests on.** The stored form (a SCRAM verifier) *is*
in a statement, and a server set to log statements, `log_statement=ddl`
and up, or an extension that records them, writes it down. That is not the
same as handing a secret over outside the database. It is accepted because
nobody can sign in with the verifier itself, and guessing the password
from it is out of reach only while that password is long and random:
prepare insists on 32 letters and digits, and cannot tell whether they are
random, so have it made, never thought up. Whoever reads the database's
log should still be somebody trusted with it. If one leaks, change
`ZENTIK_LOGIN_PASSWORD` and run prepare again.

## Proving the images

```sh
./scripts/e2e-deploy.sh
```

builds the two images and starts `deploy/local/compose.yaml`: the database,
prepare, the tracker, the web app, and a proxy that ends https for two names
with a certificate made for the run. The web app checks that certificate
against the run's authority, as it checks public ones on a deployment. It
tries the refusals above on the images, and then, in a browser with a device
the browser plays itself:

- an operator makes a workspace with the command in the tracker's container,
  and the link it prints lets its owner in, once;
- the owner adds somebody, who joins by their own link; a new link signs them
  out at once and the old passkey no longer works;
- an owner who is locked out is let back in by the operator's command;
- a device that does not say who is there signs nobody in;
- the session cookie is `Secure` and `__Host-` over real https, and ends at
  the tracker when the person signs out;
- the steps behind the pages answer no other site;
- the web app says it is up at `/healthz` without a sign-in.

It needs Docker with compose, openssl, curl and Node. CI runs it as a job of its
own on every pull request.

## On Railway

One project, `zentik`, one environment. Three services are built from this
repository by the Dockerfile named; the database is Railway's own PostgreSQL
18. Two more are left from before the move below and used by nothing:
`keycloak` and `keycloak-db`.

**None of this set-up is in the repository yet.** Each line of the table
below is a setting held in Railway and nowhere else. Nothing here checks
it, and somebody rebuilding the deployment does it from this table by hand.
What one such setting used to put at risk, a `prepare` that does not run
when a migration is added, now stops the new tracker instead.

Railway can keep a project's set-up in a file, `.railway/railway.ts`
(its older `railway.json` is closed to new services). Writing that file
from what is live, and comparing the two, needs somebody signed in to
Railway's command-line tool:

```sh
railway link                                  # the project zentik, production
railway config pull --variables=unmanaged     # writes the file; no variable is read
railway config plan                           # must list no change
```

It is not made here because it could not be compared with the project from
where this was written, and applying a wrong one changes or removes what
is live. Do not leave out `--variables=unmanaged`.

| Service | Dockerfile | Start command | Public address | Health check | Restarts | Would redeploy for, if it followed a branch |
| --- | --- | --- | --- | --- | --- | --- |
| `web` | `deploy/web/Dockerfile` | the image's | yes, port 3000 | `/healthz` | on failure | `web/**`, `deploy/web/**` |
| `tracker` | `deploy/tracker/Dockerfile` | the image's | yes, port 8080 | `/healthz` | on failure | `tracker/**`, `deploy/tracker/**` |
| `prepare` | `deploy/tracker/Dockerfile` | `tracker prepare` | no | none | never | `tracker/**`, `deploy/tracker/**` |
| `zentik-db` | Railway's PostgreSQL 18, with a volume | | no | | | |

**Which code runs.** Each of the three services is pinned to one commit of
`main` that CI passed. A push or a merge deploys nothing: a new commit goes
live when somebody moves the pin. In this order, waiting for each:
`prepare`, `tracker`, `web`. A tracker that is ahead of prepare
waits, then refuses, and Railway keeps the version before it. Afterwards,
go through the list under "Seen on the deployment" again.

They could follow `main` instead. Then a merge deploys each service whose
files it changes (the table's last column) at once, without waiting for CI
unless "Wait for CI" is turned on for each service, and nothing keeps
`prepare` ahead of `tracker` but the tracker's own wait.

To go back, pin the commit before. Before going back over a migration, check
that the older tracker can still read what it left; "Order", at the end, says
so for those there are.

How the settings of "Settings" above are given there:

- **Secrets are made by Railway**, as `${{ secret(48, "…") }}`, and nobody
  typed or read one: the login's password on `prepare` and the database's
  own. A throwaway value was used to see that Railway makes such a value
  once and gives the same one on every later deploy.
- **Everything else is a reference**, so no address or secret is written
  twice: `tracker` takes the login's password from `prepare`, and every
  address is another service's `RAILWAY_PUBLIC_DOMAIN` or
  `RAILWAY_PRIVATE_DOMAIN`. The tracker holds the login's password only
  inside its own database address; a variable named `ZENTIK_LOGIN_PASSWORD`
  or `ZENTIK_MIGRATE_DATABASE_URL` on it, set there or shared by the project,
  stops it from starting.
- **Databases are reached on the private network** with `sslmode=require`.
  Railway's PostgreSQL makes its own certificate, so the connection is
  encrypted and the server's name is not checked.
- **`PORT`** is set to 8080 on `tracker` and to 3000 on `web`, because
  Railway's health check asks on that port. The tracker does not read it; the
  web app listens on it, and 3000 is what its image already used.

### Moving Railway to passkeys

Done on 2 January 2027, but for step 4. Nobody had an account there, so
nobody was signed out by it. What was seen is at the end of the next part.

1. Pin `prepare` to the new commit and wait for it: it applies migration
   0005.
2. On `tracker`, set `ZENTIK_AUTH=passkey` and `ZENTIK_PUBLIC_URL`, take off
   the three `ZENTIK_OIDC_…` variables (it does not start beside them), and
   pin it to the new commit. On `web`, the same: `ZENTIK_AUTH=passkey`, the
   four `ZENTIK_OIDC_…` variables off, and the pin.
3. Make the first workspace, as below, and sign in.
4. Only then remove `keycloak` and `keycloak-db`, with the volume. That is
   for the owner to say: it cannot be taken back.

### What was seen there

The notes up to the end of 2026 are about the version with Keycloak. They
stay as what was seen on those days.

Seen on the deployment, from outside, on the day it was made:

- prepare applied the three migrations and said `the login zentik_login is
  ready`; the tracker then started on that login at the first try and said
  that its routes for agents and for GitHub refuse everyone;
- Keycloak imported the realm, and every address it gives for itself is
  its public https one;
- asked without PKCE, with `plain` PKCE, for the implicit flow, for
  `offline_access`, with a callback on another site, with another path on
  the web app, or to sign up, Keycloak refused each;
- in a browser, the web app sent a stranger to Keycloak with a sign-in
  cookie that is `__Host-`, `Secure`, `HttpOnly` and `SameSite=Lax`; the
  page offers no sign-up and no password reset; a wrong password signed
  nobody in and left no session cookie;
- the tracker answered 401 with no token and with a made-up one.
- asked over plain http, on 30 December 2026, all three public addresses
  answered 301 to the same address over https, for a page and for a form
  that was posted. The answer came from Railway's proxy.

On 30 December 2026 the four services were moved to the commit that
followed the review. Prepare ran its stricter rule against the login it
had made the day before and said again that it is ready; the web app
answered `/healthz`, and Railway now waits for that before it switches to
a new version. The checks above gave the same answers.

Later that day `web` alone was moved to the commit with the front page and
the page about accounts. Both, and sign-in, were opened there at desk and
phone width: no errors, no cookies, and nothing to fill in. Sign-in still
leads to Keycloak, and a wrong password still signs nobody in.

After the pull requests were merged, the same day, all four were moved to
`main` in the order above. Each public address was asked every two seconds
while its service was replaced and answered every time. The new tracker
found its migrations at once, and Keycloak started with only the settings
its start script takes. Asked again, with the same answers: Keycloak's
addresses for itself, each request it must refuse, the hand-over and the
wrong password in a browser, the tracker's 401s and plain http. A whole
sign-in was not: nobody is in the realm yet.

On 1 January 2027 `prepare`, `tracker` and `web` were moved to the commit with
roles and project access, which applied migration 0004. There were no
workspaces. The same day the web app's address became
`https://zentik-app.up.railway.app`, and the one Railway had made up for it
stopped answering. Keycloak's realm still holds the old address, so nobody
can complete a sign-in there until the move above. Nobody had an account.

On 2 January 2027 the three were moved to passkeys, in the order above.
Prepare applied migration 0005 and the tracker started on it. The `ZENTIK_OIDC_…`
settings were emptied and not taken off, which both programs read as not
set. One of them, the client secret on `web`, kept its value until it was
emptied a second time: for two hours the web app said that it was set up
wrongly and offered no sign-in, as it must with settings for two ways. So
look at `web`'s log after such a change, and not at `/healthz` alone, which
answered all the while.

Then, from outside: every page before sign-in opened at desk and phone width
with no error and no cookie; a device with no passkey, a link that was made
up, a request from another site's page and one of 90 KB were each refused,
and so was every request to the tracker with no session or a made-up one; the
questions name `zentik-app.up.railway.app`, where the passkeys belong.
The same day the owner made the first workspace over `railway ssh`, opened the
link with a device of their own, and was in.

## After the first start

1. Make the first workspace and its owner's link, with the command in the
   tracker that is running. It needs only what the tracker has:

   ```sh
   tracker new-workspace --name "Checkout team" --owner "Dana Reyes"
   ```

   On Railway: `railway ssh --service tracker`, and then the command. It
   prints the link. Whoever opens it is that owner, so open it yourself or
   send it to them alone, and do not run the command where its output is
   kept, such as a deployment's log: until the link is opened, whoever reads
   the log can use it.
2. Open the link, make a passkey, and you are in. The owner adds everybody
   else on the People page, and sends each of them the link it shows.
3. Have a second owner soon. An owner who loses their device gets a new link
   from another owner; with none to ask, whoever runs this makes it:
   `tracker owner-link --workspace <address> --owner "Dana Reyes"`.

## Not proved, and known limits

- **Which devices work.** One person has joined on the deployment, with one
  device. Every other check uses a device that Chromium plays itself, also
  that of these images, `scripts/e2e-deploy.sh`. Signing out and in again,
  a second person's link and a second kind of device are still to be tried
  there.
- **Plain http is kept out by the platform's proxy**, not by the tracker or
  the web app. A browser makes no passkey over plain http, and the session
  cookie is never sent over it.
- **Order.** On a first deployment the tracker fails to start until prepare
  has made the login, and is started again by the platform; on Railway the
  first deployment was started by hand in order. On a later one it waits
  for prepare, as above. A tracker already running when a migration is
  applied goes on running: a migration must leave what it reads in place.
  The tracker from before roles was run on a database with migration 0004:
  it signs people in, reads, edits and comments, and serves agents, as
  before. The tracker from before passkeys was run the same way on one with
  migration 0005, with the same answers as on 0004, as long as nobody has
  joined by a link: it knows nothing of passkeys and lets in nobody who has
  one. Put back after people have joined by links, its People page also shows owners
  `passkey:` and an id as somebody's identifier, which this version leaves out:
  the id is the same in every workspace that person is in. The tracker from before roles cannot make a workspace or add a member there, and a member or
  approver cannot add a project; each is answered with an error. That lasts
  from when prepare has run until the new tracker answers. Move the web app last: its People page needs the new tracker.
  Going back to the older tracker later means the same limits for as long as
  it runs, and one more: it ends run-out claims in the name of whoever asks,
  so while one waits to be ended a viewer's requests are answered with an
  error, reading too, until somebody who may write asks. What a viewer may
  not write is still refused by the database. Prepare prints who became the
  owner of each workspace that was there; read it before moving the tracker.
  Everybody who had an identifier is taken to have signed in with it. If the
  owner it names has one that was typed wrong, nobody can come in as them.
  Then make somebody else an owner from the command line, in that owner's
  name: `tracker set-access --workspace <address> --as <the identifier it has>
  --name <somebody who can sign in> --role owner --projects all`. The new
  owner can end the other's access on the People page.
- **Backups and upgrades** of the database are the platform's and the
  owner's. Nothing here does them.
- **Agents and GitHub** are not connected by this: see "Settings".
- **PostgreSQL 16.** CI's main job and the deployment run 18. A second,
  small job runs the tracker's tests on 16, so 16 is held for the tracker
  and for nothing else.
- **Sizes.** The web app's image is about 930 MB; nothing has been done to
  make it smaller.
