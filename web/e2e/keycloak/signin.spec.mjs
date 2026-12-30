// Sign-in against Keycloak: a real provider, written by others, set up from
// deploy/keycloak/zentik-realm.json. scripts/e2e-keycloak.sh starts it, the
// tracker (ZENTIK_AUTH=oidc) and the built web app.
//
// e2e/oidc/signin.spec.mjs proves the rules one at a time against a
// stand-in that can be told to misbehave. This proves the other half: that
// what a real provider does is what this app and the tracker expect, from
// the first press of "Sign in" to being asked for a password again.
//
// It runs two ways. scripts/e2e-keycloak.sh starts Keycloak in its
// development mode over plain http. scripts/e2e-deploy.sh starts the images
// a deployment runs, Keycloak in production mode among them, behind a proxy
// that ends https; there the three servers have names of their own, which
// ZENTIK_E2E_ALL_NAMES_ARE says are this machine.
//
// What neither can show: a real hosting platform's proxy, real
// certificates, and more than one person.

import assert from "node:assert/strict";
import { createHash, randomBytes } from "node:crypto";
import { readFileSync } from "node:fs";
import { request } from "node:https";
import { after, before, test } from "node:test";

import { chromium } from "playwright";

import { newPage, unique, violations } from "../helpers.mjs";

const BASE = process.env.ZENTIK_PUBLIC_URL;
const ISSUER = process.env.ZENTIK_OIDC_ISSUER;
const TRACKER = process.env.ZENTIK_TRACKER_URL;
const PASSWORD = process.env.ZENTIK_E2E_KC_PASSWORD;
const CLIENT = process.env.ZENTIK_OIDC_CLIENT_ID;
const SECRET = process.env.ZENTIK_OIDC_CLIENT_SECRET;
assert.ok(BASE && ISSUER && TRACKER && PASSWORD && CLIENT && SECRET, "run this through scripts/e2e-keycloak.sh");

const CALLBACK = `${BASE}/sign-in/callback`;
const form = (fields) => ({ method: "POST", headers: { "content-type": "application/x-www-form-urlencoded" }, body: new URLSearchParams(fields).toString() });
// A request to sign in as the web app makes it, with one part changed or
// (given undefined) left out. Redirects are not followed: where Keycloak
// sends the browser is the answer.
function signInRequest(change = {}) {
  const verifier = randomBytes(32).toString("base64url");
  const asked = {
    client_id: CLIENT,
    redirect_uri: CALLBACK,
    response_type: "code",
    scope: "openid profile",
    state: randomBytes(8).toString("hex"),
    code_challenge: createHash("sha256").update(verifier).digest("base64url"),
    code_challenge_method: "S256",
    ...change,
  };
  for (const name of Object.keys(asked)) if (asked[name] === undefined) delete asked[name];
  return { verifier, url: `${ISSUER}/protocol/openid-connect/auth?${new URLSearchParams(asked)}` };
}

const HERE = process.env.ZENTIK_E2E_ALL_NAMES_ARE;

const SESSION = "__Host-zentik_session";
const host = new URL(BASE).hostname;
const cookiesOf = async (context) => Object.fromEntries((await context.cookies()).filter((c) => c.domain === host).map((c) => [c.name, c]));
// Read here only to see what the provider gave. The app itself never reads
// a token.
const claimsOf = (token) => JSON.parse(Buffer.from(token.split(".")[1], "base64url").toString());
const trackerLog = () => readFileSync(process.env.ZENTIK_E2E_TRACKER_LOG, "utf8");

// A request made by the check itself, not the browser. Redirects are not
// followed. Behind https the certificate is checked against the authority
// made for the run (NODE_EXTRA_CA_CERTS); only where the name leads is
// given by hand.
function ask(url, { method = "GET", headers = {}, body } = {}) {
  if (!HERE) return fetch(url, { method, headers, body, redirect: "manual" }).then(async (r) => ({ status: r.status, text: await r.text(), location: r.headers.get("location") ?? "" }));
  return new Promise((resolve, reject) => {
    const req = request(url, { method, headers, lookup: (_name, _options, done) => done(null, [{ address: HERE, family: 4 }]) }, (res) => {
      let text = "";
      res.setEncoding("utf8").on("data", (part) => (text += part)).on("end", () => resolve({ status: res.statusCode, text, location: res.headers.location ?? "" }));
    });
    req.on("error", reject).end(body === undefined ? undefined : String(body));
  });
}

let browser;
before(async () => {
  // Every name is this machine, so nothing goes by way of a proxy.
  browser = await chromium.launch(HERE ? { args: [`--host-resolver-rules=MAP * ${HERE}`, "--proxy-server=direct://"] } : {});
});
after(async () => {
  await browser?.close();
});

// Behind https the browser is told to take the run's certificate: it has
// no way to be given the authority. The servers are not told that; they
// check it.
async function open() {
  if (!HERE) return newPage(browser);
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, ignoreHTTPSErrors: true });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(String(e)));
  page.on("console", (m) => {
    if (m.type() === "error") errors.push(m.text());
  });
  return { page, context, errors };
}

test("every address Keycloak gives for itself is its public one", async () => {
  const got = await ask(`${ISSUER}/.well-known/openid-configuration`);
  assert.equal(got.status, 200);
  const says = JSON.parse(got.text);
  assert.equal(says.issuer, ISSUER);
  // Every address anywhere in what it says, not a chosen few: behind a
  // proxy that ends https, Keycloak is reached inside over plain http and
  // must still give its public address for each.
  const addresses = [];
  const walk = (value, at) => {
    if (typeof value === "string" && /^[a-z][a-z0-9+.-]*:\/\//i.test(value)) addresses.push([at, value]);
    else if (value && typeof value === "object") for (const [k, v] of Object.entries(value)) walk(v, `${at}.${k}`);
  };
  walk(says, "");
  for (const name of ["authorization_endpoint", "token_endpoint", "userinfo_endpoint", "end_session_endpoint", "jwks_uri"]) {
    assert.ok(addresses.some(([at]) => at === `.${name}`), `${name} is missing`);
  }
  assert.ok(addresses.length >= 10, `only ${addresses.length} addresses were found`);
  for (const [at, value] of addresses) {
    assert.ok(value === ISSUER || value.startsWith(`${ISSUER}/`), `${at} is ${value}`);
  }
  assert.ok(says.code_challenge_methods_supported.includes("S256"));
});

test("the web app says it is up without a sign-in, and says nothing else", async () => {
  const got = await ask(`${BASE}/healthz`);
  assert.equal(got.status, 200);
  assert.equal(got.text, "ok\n");
});

async function signInAtKeycloak(page, password = PASSWORD) {
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.locator("#username").fill("ana");
  await page.locator("#password").fill(password);
  await page.locator("#kc-login").click();
}

test("a wrong password at the provider signs nobody in", async () => {
  const { page, context } = await open();
  await page.goto(`${BASE}/sign-in`);
  await signInAtKeycloak(page, `${PASSWORD}-wrong`);
  await page.locator("#input-error, .alert-error, [id^=input-error]").first().waitFor();
  // Its page offers no way to make an account or to reset a password by email.
  assert.equal(await page.locator('a[href*="registration"], a[href*="reset-credentials"]').count(), 0);
  assert.ok(page.url().startsWith(ISSUER), "the person is still at the provider");
  assert.equal((await cookiesOf(context))[SESSION], undefined);
  await context.close();
});

test("a person signs in at Keycloak, makes a workspace under the name it holds, signs out there too, and is asked again", async () => {
  const { page, context, errors } = await open();
  // The front door shows what Zentik is to someone not signed in; its way
  // in leads to the sign-in page.
  await page.goto(`${BASE}/`);
  assert.equal(page.url(), `${BASE}/`);
  await page.getByRole("main").getByRole("link", { name: "Sign in" }).click();
  await page.waitForURL(`${BASE}/sign-in`);
  assert.deepEqual(await page.getByRole("button").allTextContents(), ["Sign in"]);
  await signInAtKeycloak(page);
  await page.waitForURL(`${BASE}/start`);
  assert.equal(await page.getByRole("alert").filter({ hasText: /sign/i }).count(), 0);

  // The session, under names no other site can plant, and what Keycloak put
  // in the token: each is a rule the tracker holds, met by a real provider.
  const jar = await cookiesOf(context);
  assert.deepEqual(Object.keys(jar).filter((n) => n.includes("zentik")).sort(), ["__Host-zentik_id", "__Host-zentik_out", SESSION].sort());
  for (const name of Object.keys(jar).filter((n) => n.includes("zentik"))) {
    assert.equal(jar[name].httpOnly && jar[name].secure && jar[name].path === "/", true, name);
  }
  const token = jar[SESSION].value;
  const claims = claimsOf(token);
  assert.equal(claims.iss, ISSUER);
  assert.ok([claims.aud].flat().includes(process.env.ZENTIK_OIDC_AUDIENCE), `the audience is ${JSON.stringify(claims.aud)}`);
  assert.equal(claims.azp, process.env.ZENTIK_OIDC_CLIENT_ID, "Keycloak says which application the token was issued to");
  assert.ok(claims.exp - claims.iat <= 43_200 && claims.exp - claims.iat > 3600, `the token lives ${claims.exp - claims.iat} seconds`);
  assert.ok(token.length <= 3600, `the token is ${token.length} characters`);

  // The first workspace, under the name Keycloak holds.
  await page.getByLabel("Team name").fill(unique("Keycloak"));
  await page.getByLabel("Project name").fill("Checkout");
  await page.getByRole("button", { name: "Create the workspace" }).click();
  await page.waitForURL(/\/w\/[^/]+\/[A-Z]+$/);
  const home = page.url();
  const slug = new URL(home).pathname.split("/")[2];
  const me = JSON.parse((await ask(`${TRACKER}/v1/workspaces/${slug}`, { headers: { authorization: `Bearer ${token}` } })).text);
  assert.equal(me.me.name, "Ana Reyes");
  assert.equal(me.me.kind, "person");
  await page.getByText("Signed in as Ana Reyes.").waitFor();
  assert.deepEqual(await violations(page), []);

  // Signing out: the session here ends, and Keycloak's own does too.
  assert.equal((await context.cookies()).some((c) => c.name === "KEYCLOAK_IDENTITY"), true, "Keycloak knows this browser before sign-out");
  await page.getByRole("button", { name: /Sign out/ }).click();
  await page.waitForURL(`${BASE}/sign-in`);
  const left = await context.cookies();
  assert.deepEqual(left.filter((c) => c.name.includes("zentik")).map((c) => c.name), []);
  assert.equal(left.some((c) => c.name === "KEYCLOAK_IDENTITY"), false, "Keycloak no longer knows this browser");
  await page.goto(home);
  await page.waitForURL(`${BASE}/sign-in`);
  // The next person at this browser is asked who they are.
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.locator("#password").waitFor();
  assert.ok(page.url().startsWith(ISSUER));
  assert.equal((await cookiesOf(context))[SESSION], undefined);

  // And signing in again comes back to the same workspace, as the same person.
  await page.locator("#username").fill("ana");
  await page.locator("#password").fill(PASSWORD);
  await page.locator("#kc-login").click();
  await page.waitForURL(home);
  await page.getByText("Signed in as Ana Reyes.").waitFor();
  assert.deepEqual(errors, []);
  await context.close();
});

test("the realm lets a person in one way: the web app's, back to the web app's address", async () => {
  // As the web app asks: Keycloak shows its sign-in page.
  assert.equal((await ask(signInRequest().url)).status, 200);

  // Each of these it sends back to the web app with an error and no code.
  for (const [what, change, error] of [
    ["no PKCE", { code_challenge: undefined, code_challenge_method: undefined }, "invalid_request"],
    ["PKCE that proves nothing", { code_challenge_method: "plain" }, "invalid_request"],
    ["a token in the address, with no code", { response_type: "token" }, "unauthorized_client"],
    ["a session that outlives sign-out", { scope: "openid profile offline_access" }, "invalid_scope"],
  ]) {
    const got = await ask(signInRequest(change).url);
    assert.equal(got.status, 302, `${what}: ${got.status}`);
    assert.ok(got.location.startsWith(CALLBACK), `${what}: sent to ${got.location}`);
    const back = new URLSearchParams(got.location.split(/[?#]/)[1]);
    assert.equal(back.get("error"), error, `${what}: ${got.location}`);
    assert.equal(back.get("code"), null, what);
  }

  // And for any other address it sends the browser nowhere at all.
  for (const address of [`${CALLBACK}/more`, `${CALLBACK}?next=elsewhere`, `${BASE}/sign-in`, `${BASE}/`, "https://elsewhere.example.com/sign-in/callback", CALLBACK.replace("://", "://elsewhere.example.com@"), `${CALLBACK}/../../elsewhere`]) {
    const got = await ask(signInRequest({ redirect_uri: address }).url);
    assert.equal(got.status, 400, `${address}: ${got.status}`);
    assert.equal(got.location, "", address);
  }

  // The application's secret alone gets nothing: not with a person's
  // password, and not for the application itself.
  const token = `${ISSUER}/protocol/openid-connect/token`;
  for (const [what, fields] of [
    ["a person's password, sent by the application", { grant_type: "password", username: "ana", password: PASSWORD, scope: "openid" }],
    ["the application asking for itself", { grant_type: "client_credentials" }],
  ]) {
    const got = await ask(token, form({ client_id: CLIENT, client_secret: SECRET, ...fields }));
    assert.ok(got.status === 400 || got.status === 401, `${what}: ${got.status} ${got.text}`);
    assert.equal(JSON.parse(got.text).error, "unauthorized_client", `${what}: ${got.text}`);
    assert.equal(JSON.parse(got.text).access_token, undefined, what);
  }
  // That those refusals are about the rule and not a wrong secret: a wrong
  // secret is answered differently.
  const wrong = await ask(token, form({ client_id: CLIENT, client_secret: `${SECRET}x`, grant_type: "client_credentials" }));
  assert.equal(JSON.parse(wrong.text).error, "unauthorized_client");
  assert.notEqual(JSON.parse(wrong.text).error_description, JSON.parse((await ask(token, form({ client_id: CLIENT, client_secret: SECRET, grant_type: "client_credentials" }))).text).error_description);

  // Nobody makes their own account.
  const signUp = await ask(signInRequest().url.replace("/auth?", "/registrations?"));
  assert.ok(signUp.status >= 400, `the sign-up address answered ${signUp.status}`);
});

test("a sign-in gives one token, nothing to get another with, and no token that ends later than 12 hours after the password", async () => {
  // The web app's own sign-in, made by hand so that Keycloak's whole answer
  // can be read. The browser comes back to the web app, which did not start
  // this sign-in and so turns it away without spending the code.
  const { page, context } = await open();
  const { verifier, url } = signInRequest();
  const returned = page.waitForRequest((r) => r.url().startsWith(`${CALLBACK}?`));
  await page.goto(url);
  await page.locator("#username").fill("ana");
  await page.locator("#password").fill(PASSWORD);
  await page.locator("#kc-login").click();
  const back = (await returned).url();
  const code = new URL(back).searchParams.get("code");
  assert.ok(code, `Keycloak sent the browser to ${back}`);

  const got = await ask(`${ISSUER}/protocol/openid-connect/token`, form({ grant_type: "authorization_code", code, redirect_uri: CALLBACK, client_id: CLIENT, client_secret: SECRET, code_verifier: verifier }));
  assert.equal(got.status, 200, got.text);
  const answer = JSON.parse(got.text);
  assert.deepEqual(Object.keys(answer).filter((name) => name.endsWith("_token")).sort(), ["access_token", "id_token"], "no refresh token");
  assert.equal(answer.refresh_expires_in ?? 0, 0);
  const claims = claimsOf(answer.access_token);
  // To the second: Keycloak ends the token with its own session, which
  // began a moment before the token was made.
  assert.ok(claims.exp - claims.iat <= 43_200 && claims.exp - claims.iat >= 43_190, `the token lives ${claims.exp - claims.iat} seconds`);
  assert.equal(claims.azp, CLIENT);
  assert.equal(claims.name, "Ana Reyes");
  // Nothing the app does not use rides in the cookie.
  assert.equal(claims.email, undefined);
  assert.equal(claims.realm_access, undefined);

  // The code was for one use, and the proof of who asked is checked.
  const again = await ask(`${ISSUER}/protocol/openid-connect/token`, form({ grant_type: "authorization_code", code, redirect_uri: CALLBACK, client_id: CLIENT, client_secret: SECRET, code_verifier: verifier }));
  assert.equal(JSON.parse(again.text).error, "invalid_grant");

  // Keycloak still knows this browser, so a second sign-in asks for no
  // password. The token it gives must end when the first does: 12 hours
  // after the password was typed, however many times the app comes back.
  await page.waitForTimeout(2500);
  const later = signInRequest();
  const returnedAgain = page.waitForRequest((r) => r.url().startsWith(`${CALLBACK}?`));
  await page.goto(later.url);
  const laterCode = new URL((await returnedAgain).url()).searchParams.get("code");
  assert.ok(laterCode);
  const second = await ask(`${ISSUER}/protocol/openid-connect/token`, form({ grant_type: "authorization_code", code: laterCode, redirect_uri: CALLBACK, client_id: CLIENT, client_secret: SECRET, code_verifier: later.verifier }));
  assert.equal(second.status, 200, second.text);
  const laterClaims = claimsOf(JSON.parse(second.text).access_token);
  assert.ok(laterClaims.iat >= claims.iat + 2, "the second token was made later");
  assert.ok(laterClaims.exp <= claims.exp, `a token got ${laterClaims.iat - claims.iat} seconds later ends ${laterClaims.exp - claims.exp} seconds after the first`);
  await context.close();
});

test("another application at the same Keycloak, let ask for the same API, gets nothing the tracker takes", async () => {
  // A program with a login of its own, asking for itself: no person signed in.
  const got = await ask(`${ISSUER}/protocol/openid-connect/token`, {
    method: "POST",
    headers: { "content-type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({ grant_type: "client_credentials", client_id: process.env.ZENTIK_E2E_KC_OTHER_ID, client_secret: process.env.ZENTIK_E2E_KC_OTHER_SECRET }),
  });
  assert.equal(got.status, 200);
  const { access_token: token } = JSON.parse(got.text);
  const claims = claimsOf(token);
  // Keycloak signed it, for this API: everything but the application is right.
  assert.equal(claims.iss, ISSUER);
  assert.ok([claims.aud].flat().includes(process.env.ZENTIK_OIDC_AUDIENCE));
  assert.equal(claims.azp, process.env.ZENTIK_E2E_KC_OTHER_ID);
  for (const path of ["/v1/me", "/v1/workspaces"]) {
    const res = await ask(`${TRACKER}${path}`, { method: path === "/v1/me" ? "GET" : "POST", headers: { authorization: `Bearer ${token}`, "content-type": "application/json" }, body: path === "/v1/me" ? undefined : JSON.stringify({ name: "Theirs" }) });
    assert.equal(res.status, 401, path);
  }
  // The caller is told nothing; the tracker's log says which rule it was.
  assert.match(trackerLog(), /a sign-in token was refused.*not issued to the application named by ZENTIK_OIDC_CLIENT_ID/);
});
