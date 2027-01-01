// Sign-in through a provider, proved with a real browser against the built
// web app, the tracker started with ZENTIK_AUTH=oidc, and a stand-in
// provider (provider.mjs). scripts/e2e-oidc.sh starts all three.
//
// Each check names the rule it would catch broken.
//
// What these cannot show: the stand-in signs in whoever the check names,
// with no session of its own, so nothing here shows that signing out at a
// real provider makes it ask again. And everything runs on this machine
// over plain http, which a browser treats as secure; that cookies stay off
// plain http elsewhere is the browser's doing, held here only by the
// Secure mark and the "__Host-" name being present.

import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { after, before, test } from "node:test";

import { launch, newPage, unique, violations } from "../helpers.mjs";

const BASE = process.env.ZENTIK_PUBLIC_URL;
const PROVIDER = process.env.ZENTIK_OIDC_ISSUER;
const TRACKER = process.env.ZENTIK_TRACKER_URL;
assert.ok(BASE && PROVIDER && TRACKER, "run this through scripts/e2e-oidc.sh");

const SESSION = "__Host-zentik_session";
const ID = "__Host-zentik_id";
const OUT = "__Host-zentik_out";
const SIGNIN = "__Host-zentik_signin";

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
const trades = async () => (await providerLog()).filter((e) => e.what === "token");
// Every cookie the browser holds for this app. Asked for without an
// address: asked with a plain-http one, the browser's driver leaves out the
// Secure cookies, which is all of them.
const cookiesOf = async (context) => Object.fromEntries((await context.cookies()).filter((c) => c.domain === new URL(BASE).hostname).map((c) => [c.name, c]));
const cookieIn = (header, name) => new RegExp(`${name}=([^;]+)`).exec(header ?? "")?.[1];

// Begins a sign-in and stops where the provider sends the browser back:
// the cookie the browser was given, and the address it would open next.
async function beginWithoutFinishing() {
  const start = await fetch(`${BASE}/sign-in/start`, { method: "POST", redirect: "manual" });
  assert.equal(start.status, 303);
  assert.equal(start.headers.get("cache-control"), "no-store");
  const set = start.headers.get("set-cookie");
  const cookie = cookieIn(set, SIGNIN);
  assert.ok(cookie, "a sign-in cookie was set, under a name no other site can plant");
  for (const mark of [/HttpOnly/i, /Secure/i, /Path=\/(;|$)/i, /SameSite=lax/i]) assert.match(set, mark);
  const sent = await fetch(start.headers.get("location"), { redirect: "manual" });
  assert.equal(sent.status, 302);
  return { cookie, callback: sent.headers.get("location") };
}
// Opens the callback as a browser that holds this cookie would, by hand.
const callback = (address, cookie) => fetch(address, { redirect: "manual", headers: cookie ? { cookie: `${SIGNIN}=${cookie}` } : {} });
const pressSignIn = (page) => page.getByRole("button", { name: "Sign in" }).click();

test("a person signs in at the provider, sets up a team under the provider's name, and signs out there too", async () => {
  // A name as a provider might hold it: with a mark that reverses the text
  // after it, which the tracker's own tidying would leave in.
  const who = await nextSignIn("ok", "Ana\u202e  Reyes\n");
  const { page, context, errors } = await newPage(browser);

  // Nobody is signed in: the front door says what Zentik is, leaves
  // nothing in the browser, and its way in leads to the sign-in page.
  const front = await page.goto(`${BASE}/`);
  assert.equal(front.status(), 200);
  assert.equal(page.url(), `${BASE}/`);
  assert.equal(await page.getByRole("heading", { level: 1 }).textContent(), "Agents do the routine work. People decide what changes.");
  assert.deepEqual(await cookiesOf(context), {}, "the front page sets no cookie");
  assert.deepEqual(await violations(page), []);
  await page.getByRole("main").getByRole("link", { name: "Sign in" }).click();
  await page.waitForURL(`${BASE}/sign-in`);
  assert.equal(await page.title(), "Sign in · Zentik");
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
  assert.ok(jar[SESSION], "a session began");
  for (const name of [SESSION, ID, OUT]) {
    assert.equal(jar[name].httpOnly, true, name);
    assert.equal(jar[name].secure, true, name);
    assert.equal(jar[name].sameSite, "Lax", name);
    assert.equal(jar[name].path, "/", name);
  }
  assert.deepEqual(Object.keys(jar).sort(), [ID, OUT, SESSION].sort(), "the sign-in cookie is spent, and nothing has a plain name");
  assert.equal(await page.evaluate(() => document.cookie), "");
  assert.ok(!(await page.content()).includes(jar[SESSION].value));
  assert.ok(!page.url().includes("code="));

  // The tracker takes the provider's token: its issuer ends in a slash,
  // its audience is a list, its subject has a bar in it.
  await page.getByLabel("Team name").fill(unique("Team"));
  await page.getByLabel("Project name").fill("Checkout");
  await page.getByRole("button", { name: "Create the workspace" }).click();
  await page.waitForURL(/\/w\/[^/]+\/[A-Z]+$/);
  const slug = new URL(page.url()).pathname.split("/")[2];
  const me = await (await fetch(`${TRACKER}/v1/workspaces/${slug}`, { headers: { authorization: `Bearer ${jar[SESSION].value}` } })).json();
  // The token carries no name; the person is called what the provider
  // calls them, made safe to show, and not by their login's identifier.
  assert.equal(me.me.name, "Ana Reyes");
  assert.equal(me.me.kind, "person");
  assert.ok(!JSON.stringify(me).includes(who.sub), "the identifier is not shown to the workspace");

  // Signing out ends the session here and at the provider.
  await page.getByRole("button", { name: /Sign out/ }).click();
  await page.waitForURL(`${BASE}/sign-in`);
  const out = (await providerLog()).find((e) => e.what === "logout");
  assert.ok(out, "the provider was asked to end its session");
  assert.equal(out.id_token_hint, jar[ID].value);
  assert.equal(out.post_logout_redirect_uri, `${BASE}/sign-in`);
  assert.deepEqual(await cookiesOf(context), {}, "every cookie is gone");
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
  await page.getByRole("alert").filter({ hasText: "Sign-in was stopped" }).waitFor();
  // The title says it as well, for someone who cannot see the page.
  assert.equal(await page.title(), "Not signed in · Zentik");
  // Nothing the provider wrote is on the page.
  assert.ok(!(await page.content()).includes("The person said no"));
  assert.deepEqual(await violations(page), []);
  assert.deepEqual(await cookiesOf(context), {});
  assert.equal((await trades()).length, 0);
  await context.close();
});

test("an answer nobody in this browser asked for starts no session, spends no code, and leaves a sign-in in progress alone", async () => {
  // Someone else begins a sign-in and stops just before it comes back, then
  // sends their own code and state to this person: a sign-in as the sender.
  await nextSignIn("ok", "Mallory");
  const theirs = (await beginWithoutFinishing()).callback;
  assert.match(theirs, /\/sign-in\/callback\?.*code=/);

  const { page, context } = await newPage(browser);
  // With no sign-in of their own in progress.
  await page.goto(theirs);
  await page.waitForURL(`${BASE}/sign-in?problem=restart`);
  await page.getByRole("alert").filter({ hasText: "did not start in this browser" }).waitFor();
  assert.deepEqual(await cookiesOf(context), {});
  await context.close();

  // And with one in progress, whose state is another. The browser's side
  // is played by hand here, to hold its cookie still between the steps.
  const mine = await beginWithoutFinishing();
  const foreign = await callback(theirs, mine.cookie);
  assert.equal(foreign.headers.get("location"), `${BASE}/sign-in?problem=restart`);
  // No session, and the sign-in in progress was not theirs to spend: its
  // cookie is left as it was.
  assert.equal(foreign.headers.get("set-cookie"), null);
  // The code was never sent to the provider.
  assert.equal((await trades()).length, 0);
  // So the sign-in in progress still finishes, and then it is spent.
  const own = await callback(mine.callback, mine.cookie);
  assert.equal(own.headers.get("location"), `${BASE}/`);
  assert.ok(cookieIn(own.headers.get("set-cookie"), SESSION));
  assert.match(own.headers.get("set-cookie"), new RegExp(`${SIGNIN}=;`));
});

test("a caller with a cookie of their own making, or an answer sent twice, costs the provider nothing more", async () => {
  await nextSignIn("ok", "Ana");
  // The shape of this app's cookie, and a state to match, with no visit to
  // the sign-in page.
  const a = "A".repeat(43);
  const forged = await callback(`${BASE}/sign-in/callback?code=anything&state=${a}`, `${a}.${a}.${a}`);
  assert.equal(forged.headers.get("location"), `${BASE}/sign-in?problem=restart`);
  assert.equal(forged.headers.get("cache-control"), "no-store");
  assert.equal(forged.headers.get("set-cookie"), null);
  assert.equal((await trades()).length, 0);

  // One sign-in, begun properly, answered twice.
  const mine = await beginWithoutFinishing();
  const first = await callback(mine.callback, mine.cookie);
  assert.equal(first.headers.get("location"), `${BASE}/`);
  assert.equal(first.headers.get("cache-control"), "no-store");
  assert.ok(cookieIn(first.headers.get("set-cookie"), SESSION));
  const second = await callback(mine.callback, mine.cookie);
  assert.equal(second.headers.get("location"), `${BASE}/sign-in?problem=restart`);
  assert.equal(cookieIn(second.headers.get("set-cookie"), SESSION), undefined);
  assert.equal((await trades()).length, 1, "the provider was asked once");
});

test("a token this server will not take starts no session", async () => {
  for (const [mode, problem, says] of [
    // Meant for another API: the tracker checks the audience itself.
    ["wrong-audience", "refused", "did not accept it"],
    // For the right API, but issued to another application at the same
    // provider: the tracker takes the web app's tokens and no others.
    ["other-app", "refused", "did not accept it"],
    // What a provider gives when it is not told which API the token is for.
    ["opaque", "setup", "Trying again will not help"],
    // A token that lasts a day, as Auth0's does until its setting is changed.
    ["long-life", "setup", "Trying again will not help"],
  ]) {
    await nextSignIn(mode, "Ana");
    const { page, context } = await newPage(browser);
    await page.goto(`${BASE}/sign-in`);
    await pressSignIn(page);
    await page.waitForURL(`${BASE}/sign-in?problem=${problem}`);
    await page.getByRole("alert").filter({ hasText: says }).waitFor();
    assert.deepEqual(await cookiesOf(context), {}, mode);
    assert.equal((await trades()).filter((e) => e.wrong === "").length, 1, mode);
    assert.deepEqual(await violations(page), [], mode);
    await context.close();
  }
});

test("the tracker itself refuses a token that lasts a day, wherever it came from", async () => {
  // Straight from the provider to the tracker, with no web app between.
  await nextSignIn("long-life", "Ana");
  const begun = await beginWithoutFinishing();
  const url = new URL(begun.callback);
  const verifier = begun.cookie.split(".")[1];
  const got = await fetch(`${PROVIDER}oauth/token`, {
    method: "POST",
    headers: { "content-type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({
      grant_type: "authorization_code",
      code: url.searchParams.get("code"),
      redirect_uri: `${BASE}/sign-in/callback`,
      client_id: process.env.ZENTIK_OIDC_CLIENT_ID,
      client_secret: process.env.ZENTIK_OIDC_CLIENT_SECRET,
      code_verifier: verifier,
    }),
  });
  const { access_token: token, expires_in: seconds } = await got.json();
  assert.equal(seconds, 86400);
  const me = await fetch(`${TRACKER}/v1/me`, { headers: { authorization: `Bearer ${token}` } });
  assert.equal(me.status, 401);
});

test("a sign-in starts only from Zentik's own page, and a made-up problem shows nothing", async () => {
  await nextSignIn("ok", "Ana");
  for (const headers of [{ "sec-fetch-site": "cross-site" }, { origin: "https://elsewhere.example.com" }, { origin: "https://elsewhere.example.com", "x-forwarded-host": "elsewhere.example.com" }]) {
    const res = await fetch(`${BASE}/sign-in/start`, { method: "POST", headers, redirect: "manual" });
    assert.equal(res.status, 403, JSON.stringify(headers));
    assert.equal(res.headers.get("set-cookie"), null);
    assert.equal(res.headers.get("cache-control"), "no-store");
  }
  assert.equal((await fetch(`${BASE}/sign-in/start`, { redirect: "manual" })).status, 405);
  assert.equal((await providerLog()).length, 0);

  const { page, context } = await newPage(browser);
  await page.goto(`${BASE}/sign-in?problem=${encodeURIComponent("<img src=x onerror=alert(1)>")}`);
  assert.equal(await page.getByRole("alert").filter({ hasText: /sign/i }).count(), 0);
  assert.equal(await page.title(), "Sign in · Zentik");
  await context.close();
});

test("when the provider gives no name, no workspace is made under the person's identifier", async () => {
  const who = await nextSignIn("no-name", "Ana");
  const { page, context } = await newPage(browser);
  await page.goto(`${BASE}/sign-in`);
  await pressSignIn(page);
  await page.waitForURL(`${BASE}/start`);
  const team = unique("Team");
  await page.getByLabel("Team name").fill(team);
  await page.getByLabel("Project name").fill("Checkout");
  await page.getByRole("button", { name: "Create the workspace" }).click();
  await page.getByRole("alert").filter({ hasText: "did not say what to call you" }).waitFor();
  assert.ok(new URL(page.url()).pathname.startsWith("/start"));
  assert.deepEqual(await violations(page), []);
  const token = (await cookiesOf(context))[SESSION].value;
  const me = await (await fetch(`${TRACKER}/v1/me`, { headers: { authorization: `Bearer ${token}` } })).json();
  assert.deepEqual(me.workspaces, [], "nothing was made");
  // Their identifier is shown in one place, the field that says what it is,
  // whole, as an owner needs it to add them. It is never what they are called:
  // no text on the page holds it, and no other field.
  const mine = page.getByLabel("Your sign-in identifier");
  assert.equal(await mine.inputValue(), me.sign_in);
  assert.ok(me.sign_in.endsWith(`|${who.sub}`), "the issuer comes with it");
  assert.ok(!(await page.evaluate(() => document.body.innerText)).includes(who.sub));
  const fields = await page.locator("input").evaluateAll((all) => all.map((el) => [el.id, el.value]));
  assert.deepEqual(fields.filter(([, value]) => value.includes(who.sub)).map(([id]) => id), ["mine"]);
  await context.close();
});

test("without an ID token, signing out still ends the session here and still goes to the provider", async () => {
  await nextSignIn("no-id-token", "Ana");
  const { page, context } = await newPage(browser);
  await page.goto(`${BASE}/sign-in`);
  await pressSignIn(page);
  await page.waitForURL(`${BASE}/start`);
  const jar = await cookiesOf(context);
  assert.ok(jar[SESSION]);
  assert.equal(jar[ID], undefined);
  // A session whose note of the sign-out address is lost still signs out
  // at the provider: the address is asked for again.
  assert.ok(jar[OUT]);
  await context.clearCookies({ name: OUT });
  await page.getByLabel("Team name").fill(unique("Team"));
  await page.getByLabel("Project name").fill("Checkout");
  await page.getByRole("button", { name: "Create the workspace" }).click();
  await page.waitForURL(/\/w\/[^/]+\/[A-Z]+$/);
  await page.getByRole("button", { name: /Sign out/ }).click();
  await page.waitForURL(`${BASE}/sign-in`);
  const out = (await providerLog()).find((e) => e.what === "logout");
  assert.ok(out, "the provider was asked to end its session");
  assert.equal(out.id_token_hint, undefined);
  assert.deepEqual(await cookiesOf(context), {});
  await context.close();
});

test("the provider is asked nothing on the strength of a cookie the tracker would not take", async () => {
  await nextSignIn("ok", "Ana");
  const { page, context } = await newPage(browser);
  // A session cookie holding something shaped like a token, which nobody
  // issued. The set-up page asks only that a cookie be there.
  const made = ["head", "body", "sig"].map((part) => Buffer.from(part).toString("base64url")).join(".");
  await context.addCookies([{ name: SESSION, value: made, url: `https://${new URL(BASE).host}/`, secure: true, httpOnly: true, sameSite: "Lax" }]);
  await page.goto(`${BASE}/start`);
  await page.getByLabel("Team name").fill(unique("Team"));
  await page.getByLabel("Project name").fill("Checkout");
  await page.getByRole("button", { name: "Create the workspace" }).click();
  // The tracker refused it, so the person is sent to sign in.
  await page.waitForURL(`${BASE}/sign-in`);
  assert.deepEqual(await providerLog(), [], "the provider heard nothing of it");
  await context.close();
});

test("one caller is let trade so many codes a minute, and others are not kept out by it", async () => {
  await nextSignIn("ok", "Ana");
  // The address the nearest proxy wrote for the caller. The checks above
  // came with none, and are counted apart.
  const from = (address) => ({ "x-forwarded-for": `198.51.100.1, ${address}` });
  const finishFrom = async (address) => {
    const begun = await beginWithoutFinishing();
    const res = await fetch(begun.callback, { redirect: "manual", headers: { cookie: `${SIGNIN}=${begun.cookie}`, ...from(address) } });
    return new URL(res.headers.get("location")).pathname + new URL(res.headers.get("location")).search;
  };
  for (let i = 0; i < 20; i++) assert.equal(await finishFrom("203.0.113.7"), "/", `sign-in ${i + 1}`);
  const before = (await trades()).length;
  assert.equal(await finishFrom("203.0.113.7"), "/sign-in?problem=busy");
  assert.equal((await trades()).length, before, "the provider was not asked");
  // Writing another address at the front of the list changes nothing.
  const begun = await beginWithoutFinishing();
  const sly = await fetch(begun.callback, { redirect: "manual", headers: { cookie: `${SIGNIN}=${begun.cookie}`, "x-forwarded-for": "192.0.2.99, 203.0.113.7" } });
  assert.equal(new URL(sly.headers.get("location")).search, "?problem=busy");
  // Someone else signs in meanwhile.
  assert.equal(await finishFrom("203.0.113.8"), "/");

  const { page, context } = await newPage(browser);
  await page.goto(`${BASE}/sign-in?problem=busy`);
  await page.getByRole("alert").filter({ hasText: "Too many people are signing in" }).waitFor();
  await context.close();
});
