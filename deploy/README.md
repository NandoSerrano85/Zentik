# Deploying Zentik

What a deployment runs, and how it is proved before anything is hosted.
It runs on Railway since 29 December 2026: "On Railway" below says how it
is set up there and what was seen, and "Not proved" what is still open.

## What runs

| Part | Built from | Reached by | Holds |
| --- | --- | --- | --- |
| Web app | `deploy/web/Dockerfile` | People, over https | The client secret |
| Tracker | `deploy/tracker/Dockerfile`, `tracker serve` | The web app and agents, over https | A database login with no rights of its own |
| Prepare | The tracker's image, `tracker prepare`. Runs once for each deploy and stops | Nobody | The address of the database's owner |
| Keycloak | `deploy/keycloak/Dockerfile` | People, over https | The client secret, its administrator, its own database's login |
| Zentik's database | PostgreSQL 18 | The tracker and prepare | |
| Keycloak's database | PostgreSQL 18, a second server | Keycloak | |

Each image is built from the repository's root, from base images named by
digest, and none runs as root.

Why two database servers: with one, Keycloak's login and the tracker's
would be roles on the same server, and keeping each out of the other's
data would rest on grants nobody tests. With two, neither holds a login to
the other's.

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

| Setting | Web | Tracker | Prepare | Keycloak |
| --- | --- | --- | --- | --- |
| `ZENTIK_PUBLIC_URL`, the web app's https address | yes | | | yes |
| `ZENTIK_OIDC_ISSUER`, Keycloak's https address then `/realms/zentik` | yes | yes | | |
| `ZENTIK_OIDC_AUDIENCE`, a name for Zentik's API | yes | yes | | yes |
| `ZENTIK_OIDC_CLIENT_ID`, `zentik-web` | yes | yes | | yes |
| `ZENTIK_OIDC_CLIENT_SECRET`, 32 or more letters and digits | yes | | | yes |
| `ZENTIK_TRACKER_URL`, the tracker's https address | yes | | | |
| `ZENTIK_AUTH=oidc` | | yes | | |
| `ZENTIK_DATABASE_URL`, as `zentik_login` with the password below | | yes | | |
| `ZENTIK_MIGRATE_DATABASE_URL`, as the database's owner | | never: it does not start with it | yes | |
| `ZENTIK_LOGIN_PASSWORD`, 32 or more letters and digits | | never: it does not start with it | yes | |
| `KC_HOSTNAME`, Keycloak's https address | | | | yes |
| `KC_DB_URL`, `KC_DB_USERNAME`, `KC_DB_PASSWORD` | | | | yes |
| `KC_BOOTSTRAP_ADMIN_USERNAME`, `KC_BOOTSTRAP_ADMIN_PASSWORD` | | | | first start only |

The tracker's image listens on port 8080, the web app's on 3000 and
Keycloak's on 8080, all plain http: the platform's proxy ends https and
tells each in `X-Forwarded` headers what the browser asked for.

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
| The tracker is missing the issuer, the audience or the client ID | It does not start | `TestOIDCFailsAtStartWhenTheIssuerIsWrong` |
| Prepare is given no owner's address, or a short or odd password | It stops before touching the database | `TestPrepareNeedsTheOwnersAddressAndAPassword`, `TestTheLoginsPasswordIsLongAndPlain` |
| A role named `zentik_login` can already do more than switch to `zentik_app`: by what it is, what it belongs to, how it holds `zentik_app`, anything it owns or was granted anywhere on the server, or settings of its own | Prepare stops and leaves it as it was | `TestALoginThatAlreadyHasRightsIsRefused`, 16 cases |
| The login is set up but cannot sign in | Prepare does not say it is ready | `TestALoginThatCannotSignInIsNotCalledReady` |
| Keycloak is given no client secret or a short one, an address that is not https or has a path or a pattern in it, an audience equal to the client ID, the setting that allows plain http, or any argument | It does not start: it would import a realm with a secret anyone can read, or one that sends people to the wrong place, or run with a setting nothing here checked | `scripts/e2e-deploy.sh`; `scripts/e2e-keycloak.sh`, 24 refusals of the check it runs |
| Keycloak is given any other variable that it, Java or its start script would read (`KC_…`, `QUARKUS_…`, `JAVA_…`, `DEBUG` and the like), or one of the image's own settings is changed or missing | It does not start, and names the variable. Any variable that is none of these, such as a platform's own, is not passed on to Keycloak | `scripts/e2e-deploy.sh`, 48 refusals in all, and it reads what the running Keycloak was given |
| The web app is missing a setting, or has a secret under 32 characters | Sign-in is closed, and its log says which setting | `web/test/oidc.test.ts` |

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

builds the three images and starts `deploy/local/compose.yaml`: both
databases, prepare, the tracker, the web app, Keycloak in production mode,
and a proxy that ends https for three names with a certificate made for
the run. The tracker and the web app check that certificate against the
run's authority, as they check public ones on a deployment. Then, in a
browser:

- Keycloak records the address the proxy saw a sign-in come from: not the
  proxy's own, and not one the caller claims in `X-Forwarded-For`;
- every address anywhere in what Keycloak says of itself is its public
  https one, as `KC_HOSTNAME` says, though it is reached inside over plain
  http;
- the web app says it is up at `/healthz` without a sign-in;
- a wrong password signs nobody in;
- a person signs in, makes a workspace under the name Keycloak holds, signs
  out at both ends and is asked for a password again, with the session
  cookies `Secure` and `__Host-` over real https;
- the realm lets a person in one way only, gives one token that ends 12
  hours after the password was typed, and nothing to get another with;
- a second application at the same Keycloak gets a token the tracker
  refuses.

It needs Docker with compose, openssl, curl and Node. CI runs it as a job of its
own on every pull request.

## On Railway

One project, `zentik`, one environment, six services. Four are built from
this repository by the Dockerfile named; two are Railway's own PostgreSQL
18.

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
| `keycloak` | `deploy/keycloak/Dockerfile` | the image's | yes, port 8080 | `/realms/zentik` | on failure | `deploy/keycloak/**` |
| `zentik-db` | Railway's PostgreSQL 18, with a volume | | no | | | |
| `keycloak-db` | Railway's PostgreSQL 18, with a volume | | no | | | |

**Which code runs.** Each of the four services is pinned to one commit of
`main` that CI passed. A push or a merge deploys nothing: a new commit goes
live when somebody moves the pin. In this order, waiting for each:
`keycloak`, `prepare`, `tracker`, `web`. A tracker that is ahead of prepare
waits, then refuses, and Railway keeps the version before it. Afterwards,
go through the list under "Seen on the deployment" again.

They could follow `main` instead. Then a merge deploys each service whose
files it changes (the table's last column) at once, without waiting for CI
unless "Wait for CI" is turned on for each service, and nothing keeps
`prepare` ahead of `tracker` but the tracker's own wait.

To go back, pin the commit before. The versions deployed so far have the
same three migrations; before going back over a new one, check that the
older tracker can still read what it left.

How the settings of "Settings" above are given there:

- **Secrets are made by Railway**, as `${{ secret(48, "…") }}`, and nobody
  typed or read one: the client secret on `keycloak`, the login's password
  on `prepare`, the bootstrap administrator's password on `keycloak`, and
  each database's own password. A throwaway value was used to see that
  Railway makes such a value once and gives the same one on every later
  deploy.
- **Everything else is a reference**, so no address or secret is written
  twice: `web` takes the client secret from `keycloak`, `tracker` takes the
  login's password from `prepare`, and every address is another service's
  `RAILWAY_PUBLIC_DOMAIN` or `RAILWAY_PRIVATE_DOMAIN`. The tracker holds
  the login's password only inside its own database address; a variable
  named `ZENTIK_LOGIN_PASSWORD` or `ZENTIK_MIGRATE_DATABASE_URL` on it,
  set there or shared by the project, stops it from starting.
- **The audience** is the tracker's public address with a `/` after it.
- **Databases are reached on the private network** with `sslmode=require`.
  Railway's PostgreSQL makes its own certificate, so the connection is
  encrypted and the server's name is not checked.
- **`PORT`** is set to 8080 on `keycloak` and `tracker` and to 3000 on
  `web`, because Railway's health check asks on that port. Keycloak and
  the tracker do not read it; the web app listens on it, and 3000 is what
  its image already used.
- **Health checks** take only letters, digits, `/` and `_` in a path on
  Railway, which is why Keycloak's is `/realms/zentik` and not its
  discovery address.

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

## After the first start

1. Sign in to Keycloak's admin console, at Keycloak's address, as the
   bootstrap administrator. On Railway its name and password are the
   `keycloak` service's variables `KC_BOOTSTRAP_ADMIN_USERNAME` and
   `KC_BOOTSTRAP_ADMIN_PASSWORD`; take both variables off the service
   once the bootstrap account is deleted. Make a permanent administrator with a second
   factor, sign in as them, and delete the bootstrap one. Keycloak marks
   the bootstrap account as temporary for this reason.
2. For a realm made before Zentik's look for these pages existed, as the one
   on Railway was: first have an image that holds the theme running (move
   Keycloak's pin). Then, in the realm `zentik`, Realm settings, Themes, set
   Login theme to `zentik`, and save. The next page Keycloak shows has it. A
   realm made since has it from its file. To go back, set Login theme to
   `keycloak.v2`.
3. Add people under the realm `zentik`: Users, then Add user, with an email,
   a first name and a last name, then set a password under Credentials.
   Zentik shows the person by that name. Whoever is added without them is
   asked for them at their first sign-in. There is no self sign-up and no
   password reset by email.
4. Follow "The first sign-in on a new deployment" in
   [web/README.md](../web/README.md).
5. To let somebody into a team: they sign in, Zentik shows them their sign-in
   identifier, and they send it to an owner of the workspace, who adds them
   on the People page with a role and projects.

## Not proved, and known limits

- **A whole sign-in on the deployment.** No person exists in its realm
  yet, and making one needs the administrator's password, which only the
  owner can read. What was seen there stops at the password page; the
  whole path is proved on the same images by `scripts/e2e-deploy.sh`.
- **A leftover.** The `keycloak` service on Railway has a variable
  `THROWAWAY_TEST`, eight letters used to try the secret maker. Nothing
  reads it. It can be removed in Railway's dashboard.
- **Keycloak's admin console is on the same public address as sign-in.**
  It is protected by the administrator's password and nothing else until
  step 1 above is done. It cannot be turned off, because it is the only way
  people are added. `KC_HOSTNAME_ADMIN` would not help: it changes the
  address the console gives for itself and refuses nothing at the public
  one. Keeping it off the public address needs a proxy in front of Keycloak
  that refuses `/admin` and `/realms/master`, and a private way in for the
  administrator. That is a part more to run, not built, and the owner's to
  decide.
- **Plain http is kept out by the platform's proxy, not by Keycloak.** The
  realm asks for https on every request, and Keycloak, told that its
  public address is https, takes every request it receives as https: one
  made over plain http from inside the private network is answered. This
  was tried. Nothing outside reaches Keycloak except through the proxy.
- **Keycloak and the proxy's headers.** The image tells Keycloak to believe
  the proxy's `X-Forwarded` headers, which is what Keycloak's makers say to
  do behind a proxy that ends https. Here that decides only whose address
  Keycloak records for a sign-in. The check holds that for the proxy in
  `deploy/local`; what Railway's own proxy does with a header the caller
  wrote was not tried on the deployment.
- **The realm file is read once.** Keycloak imports it when the realm does
  not exist and never again. A later change to the file, or to the client
  secret, is made in the admin console.
- **What a refused sign-in says.** On the pages that ask for a password and
  for a code, an unknown name, a wrong password or code and a locked account
  read the same, and the check compares every message Keycloak keeps the
  same. There is one place where a lock shows: when Keycloak asks somebody
  who is signed in for the password again, a locked account gets a second,
  empty field for the username. Zentik never asks for that page, and seeing
  it takes a browser that is already signed in. An account that is turned off says so, but only to
  somebody who gives its right password. That is Keycloak's own behaviour,
  left as it is so that the person knows whom to ask.
- **The look of Keycloak's pages.** `deploy/keycloak/theme` holds a
  stylesheet, Zentik's fonts, the wording, a short script and a footer. The
  pages are Keycloak's own, so a new version of it brings its own fixes to
  them. A page this theme does not name keeps Keycloak's words, in Zentik's
  look. The fonts hold the letters of western and central European names;
  others are drawn in the device's own font. The admin console with its sign-in, and the account console that any
  person in the realm can open (`/realms/zentik/account`), keep Keycloak's
  look. An image from before the theme, under a realm that names it, still
  signs people in, in Keycloak's own look, and its log says `Failed to find
  LOGIN theme zentik, using built-in themes`. Browsers keep the stylesheet,
  the script and the fonts for 30 days, so each is asked for by an address
  that changes with it. The address
  bar still changes to Keycloak's address: one name for both, such as
  `app.` and `id.` in front of it, needs a domain.
- **Order.** On a first deployment the tracker fails to start until prepare
  has made the login, and is started again by the platform; on Railway the
  first deployment was started by hand in order. On a later one it waits
  for prepare, as above. A tracker already running when a migration is
  applied goes on running: a migration must leave what it reads in place.
  The tracker from before roles was run on a database with migration 0004:
  it signs people in, reads, edits and comments, and serves agents, as
  before. It cannot make a workspace or add a member there, and a member or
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
- **Backups and upgrades** of either database, and of Keycloak, are the
  platform's and the owner's. Nothing here does them.
- **Agents and GitHub** are not connected by this: see "Settings".
- **PostgreSQL 16.** CI's main job and the deployment run 18. A second,
  small job runs the tracker's tests on 16, so 16 is held for the tracker
  and for nothing else.
- **Sizes.** The web app's image is about 930 MB; nothing has been done to
  make it smaller.
