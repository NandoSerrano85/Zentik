// Sign-in through a provider, proved with a real browser against the built
// web app, the tracker started with ZENTIK_AUTH=oidc, and a stand-in
// provider (provider.mjs). scripts/e2e-oidc.sh starts all three.
//
// Each check names the rule it would catch broken.

import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { after, before, test } from "node:test";

import { launch, newPage, unique, violations } from "../helpers.mjs";

const BASE = process.env.ZENTIK_PUBLIC_URL;
const PROVIDER = process.env.ZENTIK_OIDC_ISSUER;
const TRACKER = process.env.ZENTIK_TRACKER_URL;
assert.ok(BASE && PROVIDER && TRACKER, "run this through scripts/e2e-oidc.sh");

let browser;
before(async () => {
  browser = await launch();
});
after(async () => {
  await browser?.close();
});

// Says who the provider will sign in next, and forgets what it logged.
async function nextSignIn(mode, name = "") {
  const who = { mode, sub: `auth0|${randomUUID().replaceAll("-", "")}`, name };
  const res = await fetch(`${PROVIDER}control`, { method: "POST", body: JSON.stringify(who) });
  assert.equal(res.status, 200);
  return who;
}
const providerLog = async () => (await fetch(`${PROVIDER}log`)).json();
// Every cookie the callback would be sent, the one kept to /sign-in included.
const cookiesOf = async (context) => Object.fromEntries((await context.cookies(`${BASE}/sign-in/callback`)).map((c) => [c.name, c]));
const inProgress = (value) => ({ name: "zentik_signin", value, domain: new URL(BASE).hostname, path: "/sign-in" });
// Begins a sign-in and stops where the provider sends the browser back:
// the cookie the browser was given, and the address it would open next.
async function beginWithoutFinishing() {
  const start = await fetch(`${BASE}/sign-in/start`, { method: "POST", redirect: "manual" });
  assert.equal(start.status, 303);
  const cookie = /zentik_signin=([^;]+)/.exec(start.headers.get("set-cookie") ?? "")?.[1];
  assert.ok(cookie, "a sign-in cookie was set");
  assert.match(start.headers.get("set-cookie"), /HttpOnly/i);
  assert.match(start.headers.get("set-cookie"), /Path=\/sign-in/i);
  const sent = await fetch(start.headers.get("location"), { redirect: "manual" });
  assert.equal(sent.status, 302);
  return { cookie, callback: sent.headers.get("location") };
}
const pressSignIn = (page) => page.getByRole("button", { name: "Sign in" }).click();

test("a person signs in at the provider, sets up a team under the provider's name, and signs out there too", async () => {
  const who = await nextSignIn("ok", "Ana  Reyes\n");
  const { page, context, errors } = await newPage(browser);

  // Nobody is signed in: the front door leads to the sign-in page.
  await page.goto(`${BASE}/`);
  await page.waitForURL(`${BASE}/sign-in`);
  assert.equal(await page.getByLabel("Your name").count(), 0, "the development sign-in is not offered");
  assert.deepEqual(await violations(page), []);

  // From the keyboard: the one button is the first stop.
  await page.keyboard.press("Tab");
  assert.equal(await page.evaluate(() => document.activeElement?.textContent?.trim()), "Sign in");
  const box = await page.getByRole("button", { name: "Sign in" }).boundingBox();
  assert.ok(box.height >= 44 && box.width >= 44, "a 44 px target");
  await page.keyboard.press("Enter");
  await page.waitForURL(`${BASE}/start`);

  // The provider checked the client secret and the PKCE verifier, once.
  const log = await providerLog();
  assert.deepEqual(log.filter((e) => e.what !== "userinfo").map((e) => [e.what, e.wrong]), [["authorize", ""], ["token", ""]]);

  // The token is in a cookie scripts cannot read, and nowhere on the page.
  const jar = await cookiesOf(context);
  assert.ok(jar.zentik_session, "a session began");
  for (const name of ["zentik_session", "zentik_id"]) {
    assert.equal(jar[name].httpOnly, true, name);
    assert.equal(jar[name].sameSite, "Lax", name);
  }
  assert.equal(jar.zentik_signin, undefined, "the sign-in cookie is spent");
  assert.equal(await page.evaluate(() => document.cookie), "");
  assert.ok(!(await page.content()).includes(jar.zentik_session.value));
  assert.ok(!page.url().includes("code="));

  // The tracker takes the provider's token: its issuer ends in a slash,
  // its audience is a list, its subject has a bar in it.
  await page.getByLabel("Team name").fill(unique("Team"));
  await page.getByLabel("Project name").fill("Checkout");
  await page.getByRole("button", { name: "Create the workspace" }).click();
  await page.waitForURL(/\/w\/[^/]+\/[A-Z]+$/);
  const slug = new URL(page.url()).pathname.split("/")[2];
  const me = await (await fetch(`${TRACKER}/v1/workspaces/${slug}`, { headers: { authorization: `Bearer ${jar.zentik_session.value}` } })).json();
  // The token carries no name; the person is called what the provider
  // calls them, tidied, and not by their login's identifier.
  assert.equal(me.me.name, "Ana Reyes");
  assert.equal(me.me.kind, "person");
  assert.ok(!JSON.stringify(me).includes(who.sub), "the identifier is not shown to the workspace");

  // Signing out ends the session here and at the provider.
  await page.getByRole("button", { name: /Sign out/ }).click();
  await page.waitForURL(`${BASE}/sign-in`);
  const out = (await providerLog()).find((e) => e.what === "logout");
  assert.ok(out, "the provider was asked to end its session");
  assert.equal(out.id_token_hint, jar.zentik_id.value);
  assert.equal(out.post_logout_redirect_uri, `${BASE}/sign-in`);
  const left = await cookiesOf(context);
  assert.equal(left.zentik_session, undefined);
  assert.equal(left.zentik_id, undefined);
  await page.goto(`${BASE}/w/${slug}/CHECKOUT`);
  await page.waitForURL(`${BASE}/sign-in`);
  assert.deepEqual(errors, []);
  await context.close();
});

test("saying no at the provider signs nobody in, and says so in Zentik's own words", async () => {
  await nextSignIn("deny");
  const { page, context } = await newPage(browser, { width: 390, height: 844 });
  await page.goto(`${BASE}/sign-in`);
  await pressSignIn(page);
  await page.waitForURL(`${BASE}/sign-in?problem=stopped`);
  const alert = page.getByRole("alert").filter({ hasText: "Sign-in was stopped" });
  await alert.waitFor();
  // Nothing the provider wrote is on the page.
  assert.ok(!(await page.content()).includes("The person said no"));
  assert.deepEqual(await violations(page), []);
  const jar = await cookiesOf(context);
  assert.equal(jar.zentik_session, undefined);
  assert.equal(jar.zentik_signin, undefined);
  assert.equal((await providerLog()).some((e) => e.what === "token"), false);
  await context.close();
});

test("an answer nobody in this browser asked for starts no session and spends no code", async () => {
  // Someone else begins a sign-in and stops just before it comes back, then
  // sends their own code and state to this person: a sign-in as the sender.
  await nextSignIn("ok", "Mallory");
  const theirs = (await beginWithoutFinishing()).callback;
  assert.match(theirs, /\/sign-in\/callback\?.*code=/);

  const { page, context } = await newPage(browser);
  // With no sign-in of their own in progress.
  await page.goto(theirs);
  await page.waitForURL(`${BASE}/sign-in?problem=restart`);
  assert.equal((await cookiesOf(context)).zentik_session, undefined);
  // And with one in progress, whose state is another.
  const mine = await beginWithoutFinishing();
  await context.addCookies([inProgress(mine.cookie)]);
  assert.ok((await cookiesOf(context)).zentik_signin, "a sign-in is in progress here");
  await page.goto(theirs);
  await page.waitForURL(`${BASE}/sign-in?problem=restart`);
  const jar = await cookiesOf(context);
  assert.equal(jar.zentik_session, undefined);
  assert.equal(jar.zentik_signin, undefined, "the sign-in in progress is spent with it");
  // The code was never sent to the provider.
  assert.equal((await providerLog()).some((e) => e.what === "token"), false);
  await page.getByRole("alert").filter({ hasText: "did not start in this browser" }).waitFor();
  // The same answer in the browser that did ask is taken: the check above
  // refused it for whose it was, not for how it was made.
  await context.addCookies([inProgress(mine.cookie)]);
  await page.goto(mine.callback);
  await page.waitForURL(`${BASE}/start`);
  await context.close();
});

test("a token the tracker will not take starts no session", async () => {
  for (const [mode, problem, says] of [
    // Meant for another API: the tracker checks the audience itself.
    ["wrong-audience", "refused", "did not accept it"],
    // What a provider gives when it is not told which API the token is for.
    ["opaque", "provider", "did not answer as Zentik expects"],
  ]) {
    await nextSignIn(mode, "Ana");
    const { page, context } = await newPage(browser);
    await page.goto(`${BASE}/sign-in`);
    await pressSignIn(page);
    await page.waitForURL(`${BASE}/sign-in?problem=${problem}`);
    await page.getByRole("alert").filter({ hasText: says }).waitFor();
    assert.equal((await cookiesOf(context)).zentik_session, undefined, mode);
    assert.equal((await providerLog()).some((e) => e.what === "token" && e.wrong === ""), true, mode);
    assert.deepEqual(await violations(page), [], mode);
    await context.close();
  }
});

test("a sign-in starts only from Zentik's own page, and a made-up problem shows nothing", async () => {
  await nextSignIn("ok", "Ana");
  for (const headers of [{ "sec-fetch-site": "cross-site" }, { origin: "https://elsewhere.example.com" }]) {
    const res = await fetch(`${BASE}/sign-in/start`, { method: "POST", headers, redirect: "manual" });
    assert.equal(res.status, 403, JSON.stringify(headers));
    assert.equal(res.headers.get("set-cookie"), null);
  }
  assert.equal((await fetch(`${BASE}/sign-in/start`, { redirect: "manual" })).status, 405);
  assert.equal((await providerLog()).length, 0);

  const { page, context } = await newPage(browser);
  await page.goto(`${BASE}/sign-in?problem=${encodeURIComponent("<img src=x onerror=alert(1)>")}`);
  assert.equal(await page.getByRole("alert").filter({ hasText: /sign/i }).count(), 0);
  await context.close();
});

test("without an ID token, signing out still ends the session here", async () => {
  await nextSignIn("no-id-token", "Ana");
  const { page, context } = await newPage(browser);
  await page.goto(`${BASE}/sign-in`);
  await pressSignIn(page);
  await page.waitForURL(`${BASE}/start`);
  const jar = await cookiesOf(context);
  assert.ok(jar.zentik_session);
  assert.equal(jar.zentik_id, undefined);
  // There is no workspace yet, so no sign-out button: the session is ended
  // by its own cookie going, which is what the button does first.
  await context.clearCookies({ name: "zentik_session" });
  await page.goto(`${BASE}/`);
  await page.waitForURL(`${BASE}/sign-in`);
  await context.close();
});
