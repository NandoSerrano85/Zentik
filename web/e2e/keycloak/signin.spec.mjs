// Sign-in against Keycloak: a real provider, written by others, set up from
// deploy/keycloak/zentik-realm.json. scripts/e2e-keycloak.sh starts it, the
// tracker (ZENTIK_AUTH=oidc) and the built web app.
//
// e2e/oidc/signin.spec.mjs proves the rules one at a time against a
// stand-in that can be told to misbehave. This proves the other half: that
// what a real provider does is what this app and the tracker expect, from
// the first press of "Sign in" to being asked for a password again.
//
// What this cannot show: it runs on this machine over plain http, in
// Keycloak's development mode, with one person. A deployment runs Keycloak
// in production mode behind a proxy, which this does not exercise.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { after, before, test } from "node:test";

import { launch, newPage, unique, violations } from "../helpers.mjs";

const BASE = process.env.ZENTIK_PUBLIC_URL;
const ISSUER = process.env.ZENTIK_OIDC_ISSUER;
const TRACKER = process.env.ZENTIK_TRACKER_URL;
const PASSWORD = process.env.ZENTIK_E2E_KC_PASSWORD;
assert.ok(BASE && ISSUER && TRACKER && PASSWORD, "run this through scripts/e2e-keycloak.sh");

const SESSION = "__Host-zentik_session";
const host = new URL(BASE).hostname;
const cookiesOf = async (context) => Object.fromEntries((await context.cookies()).filter((c) => c.domain === host).map((c) => [c.name, c]));
// Read here only to see what the provider gave. The app itself never reads
// a token.
const claimsOf = (token) => JSON.parse(Buffer.from(token.split(".")[1], "base64url").toString());
const trackerLog = () => readFileSync(process.env.ZENTIK_E2E_TRACKER_LOG, "utf8");

let browser;
before(async () => {
  browser = await launch();
});
after(async () => {
  await browser?.close();
});

async function signInAtKeycloak(page, password = PASSWORD) {
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.locator("#username").fill("ana");
  await page.locator("#password").fill(password);
  await page.locator("#kc-login").click();
}

test("a wrong password at the provider signs nobody in", async () => {
  const { page, context } = await newPage(browser);
  await page.goto(`${BASE}/sign-in`);
  await signInAtKeycloak(page, `${PASSWORD}-wrong`);
  await page.locator("#input-error, .alert-error, [id^=input-error]").first().waitFor();
  assert.ok(page.url().startsWith(ISSUER), "the person is still at the provider");
  assert.equal((await cookiesOf(context))[SESSION], undefined);
  await context.close();
});

test("a person signs in at Keycloak, makes a workspace under the name it holds, signs out there too, and is asked again", async () => {
  const { page, context, errors } = await newPage(browser);
  await page.goto(`${BASE}/`);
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
  const me = await (await fetch(`${TRACKER}/v1/workspaces/${slug}`, { headers: { authorization: `Bearer ${token}` } })).json();
  assert.equal(me.me.name, "Ana Reyes");
  assert.equal(me.me.kind, "person");
  await page.getByText("Signed in as Ana Reyes.").waitFor();
  assert.deepEqual(await violations(page), []);

  // Signing out: the session here ends, and Keycloak's own does too.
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

test("another application at the same Keycloak, let ask for the same API, gets nothing the tracker takes", async () => {
  // A program with a login of its own, asking for itself: no person signed in.
  const got = await fetch(`${ISSUER}/protocol/openid-connect/token`, {
    method: "POST",
    headers: { "content-type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({ grant_type: "client_credentials", client_id: process.env.ZENTIK_E2E_KC_OTHER_ID, client_secret: process.env.ZENTIK_E2E_KC_OTHER_SECRET }),
  });
  assert.equal(got.status, 200);
  const { access_token: token } = await got.json();
  const claims = claimsOf(token);
  // Keycloak signed it, for this API: everything but the application is right.
  assert.equal(claims.iss, ISSUER);
  assert.ok([claims.aud].flat().includes(process.env.ZENTIK_OIDC_AUDIENCE));
  assert.equal(claims.azp, process.env.ZENTIK_E2E_KC_OTHER_ID);
  for (const path of ["/v1/me", "/v1/workspaces"]) {
    const res = await fetch(`${TRACKER}${path}`, { method: path === "/v1/me" ? "GET" : "POST", headers: { authorization: `Bearer ${token}`, "content-type": "application/json" }, body: path === "/v1/me" ? undefined : JSON.stringify({ name: "Theirs" }) });
    assert.equal(res.status, 401, path);
  }
  // The caller is told nothing; the tracker's log says which rule it was.
  assert.match(trackerLog(), /a sign-in token was refused.*not issued to the application named by ZENTIK_OIDC_CLIENT_ID/);
});
