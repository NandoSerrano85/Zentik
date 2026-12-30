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
| The tracker is given development sign-in | It does not start: the image listens where others can reach it | `scripts/e2e-deploy.sh` |
| The tracker is given the owner's database address to serve with, or any login that can do more than switch to `zentik_app` | It does not start | `TestAPrivilegedDatabaseLoginIsRefusedOutsideDevelopment`, `TestTheServerSeesWhatItsLoginWasGranted`; broken once in `deploy/local/compose.yaml` |
| The tracker is given the owner's address or the login's password beside its own | It does not start | `TestServeRefusesWhatOnlyPrepareMayHold`; `scripts/e2e-deploy.sh` tries both on the image |
| The tracker is missing the issuer, the audience or the client ID | It does not start | `TestOIDCFailsAtStartWhenTheIssuerIsWrong` |
| Prepare is given no owner's address, or a short or odd password | It stops before touching the database | `TestPrepareNeedsTheOwnersAddressAndAPassword`, `TestTheLoginsPasswordIsLongAndPlain` |
| A role named `zentik_login` can already do more than switch to `zentik_app`: by what it is, what it belongs to, how it holds `zentik_app`, anything it owns or was granted anywhere on the server, or settings of its own | Prepare stops and leaves it as it was | `TestALoginThatAlreadyHasRightsIsRefused`, 16 cases |
| The login is set up but cannot sign in | Prepare does not say it is ready | `TestALoginThatCannotSignInIsNotCalledReady` |
| Keycloak is given no client secret or a short one, an address that is not https or has a path or a pattern in it, an audience equal to the client ID, the setting that allows plain http, or any argument | It does not start: it would import a realm with a secret anyone can read, or one that sends people to the wrong place, or run with a setting nothing here checked | `scripts/e2e-deploy.sh`, 25 refusals of the image; `scripts/e2e-keycloak.sh`, 24 of the check it runs |
| The web app is missing a setting, or has a secret under 32 characters | Sign-in is closed, and its log says which setting | `web/test/oidc.test.ts` |

The password prepare gives the login is never sent to the database server:
the server is sent what PostgreSQL would have stored for it, so no setting
of the server's can write the password to a log.
`TestTheLoginPrepareMakesHasNoRightsOfItsOwn` records everything sent and
looks for it. What is sent, the stored form, is in a statement, and a
server set to log statements writes that down; from a password of 32
random characters it cannot be turned back into the password.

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

It needs Docker with compose, openssl and Node. CI runs it as a job of its
own on every pull request.

## On Railway

One project, `zentik`, one environment, six services. Four are built from
this repository by the Dockerfile named; two are Railway's own PostgreSQL
18.

**None of this set-up is in the repository.** Railway no longer takes a
configuration file for a new service, so each line of the table below is
a setting held in Railway and nowhere else. Nothing here checks it, and
somebody rebuilding the deployment does it from this table by hand.

| Service | Dockerfile | Start command | Public address | Health check | Restarts | Redeploys when these change |
| --- | --- | --- | --- | --- | --- | --- |
| `web` | `deploy/web/Dockerfile` | the image's | yes, port 3000 | `/healthz` | on failure | `web/**`, `deploy/web/**` |
| `tracker` | `deploy/tracker/Dockerfile` | the image's | yes, port 8080 | `/healthz` | on failure | `tracker/**`, `deploy/tracker/**` |
| `prepare` | `deploy/tracker/Dockerfile` | `tracker prepare` | no | none | never | `tracker/**`, `deploy/tracker/**` |
| `keycloak` | `deploy/keycloak/Dockerfile` | the image's | yes, port 8080 | `/realms/zentik` | on failure | `deploy/keycloak/**` |
| `zentik-db` | Railway's PostgreSQL 18, with a volume | | no | | | |
| `keycloak-db` | Railway's PostgreSQL 18, with a volume | | no | | | |

**Which code runs.** Each of the four services is pinned to one commit that CI
passed: `web` to one of the branch `claude/landing-and-sign-in`, the other
three to one of `claude/railway-deploy`. A push deploys
nothing: a new commit goes live when somebody moves the pin, after its
checks. Once this is merged, the services should follow `main` instead.
`prepare` must be moved whenever `tracker` is, or a new migration is never
applied.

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

On 30 December 2026 the four services were moved to the commit that
followed the review. Prepare ran its stricter rule against the login it
had made the day before and said again that it is ready; the web app
answered `/healthz`, and Railway now waits for that before it switches to
a new version. The checks above gave the same answers.

Later that day `web` alone was moved to the commit with the front page and
the page about accounts. Both, and sign-in, were opened there at desk and
phone width: no errors, no cookies, and nothing to fill in. Sign-in still
leads to Keycloak, and a wrong password still signs nobody in.

## After the first start

1. Sign in to Keycloak's admin console, at Keycloak's address, as the
   bootstrap administrator. On Railway its name and password are the
   `keycloak` service's variables `KC_BOOTSTRAP_ADMIN_USERNAME` and
   `KC_BOOTSTRAP_ADMIN_PASSWORD`; take both variables off the service
   once the bootstrap account is deleted. Make a permanent administrator with a second
   factor, sign in as them, and delete the bootstrap one. Keycloak marks
   the bootstrap account as temporary for this reason.
2. Add people under the realm `zentik`: Users, then Add user, then set a
   password under Credentials. There is no self sign-up and no password
   reset by email.
3. Follow "The first sign-in on a new deployment" in
   [web/README.md](../web/README.md).

## Not proved, and known limits

- **A whole sign-in on the deployment.** No person exists in its realm
  yet, and making one needs the administrator's password, which only the
  owner can read. What was seen there stops at the password page; the
  whole path is proved on the same images by `scripts/e2e-deploy.sh`.
- **Plain http on the deployment.** Whether Railway's proxy refuses or
  redirects a plain http request was not tried: the machine the checks ran
  on could not make one.
- **A leftover.** The `keycloak` service on Railway has a variable
  `THROWAWAY_TEST`, eight letters used to try the secret maker. Nothing
  reads it. It can be removed in Railway's dashboard.
- **Keycloak's admin console is on the same public address as sign-in.**
  It is protected by the administrator's password and nothing else until
  step 1 above is done. Keeping it off the public address needs a proxy
  that can refuse paths, which is not built.
- **Plain http is kept out by the platform's proxy, not by Keycloak.** The
  realm asks for https on every request, and Keycloak, told that its
  public address is https, takes every request it receives as https: one
  made over plain http from inside the private network is answered. This
  was tried. Nothing outside reaches Keycloak except through the proxy.
- **Keycloak and the proxy's headers.** The image tells Keycloak to believe
  the proxy's `X-Forwarded` headers, which is what Keycloak's makers say to
  do behind a proxy that ends https. Here that decides only whose address
  Keycloak records for a sign-in. Taking the setting out fails no check:
  it was tried.
- **The realm file is read once.** Keycloak imports it when the realm does
  not exist and never again. A later change to the file, or to the client
  secret, is made in the admin console.
- **Order.** Nothing makes the tracker wait for prepare. On a first
  deployment the tracker fails to start until the login exists, and is
  started again by the platform; on Railway the first deployment was
  started by hand in order, Keycloak and prepare before the tracker. On a later one, a new tracker may serve
  for a moment before a new migration has run.
- **Backups and upgrades** of either database, and of Keycloak, are the
  platform's and the owner's. Nothing here does them.
- **Agents and GitHub** are not connected by this: see "Settings".
- **PostgreSQL 16.** CI's main job and the deployment run 18. A second,
  small job runs the tracker's tests on 16, so 16 is held for the tracker
  and for nothing else.
- **Sizes.** The web app's image is about 930 MB; nothing has been done to
  make it smaller.
