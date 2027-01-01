// Signing in with a passkey, as people do it: an operator makes the first
// workspace, a link is opened, a passkey is made on a device, and it signs in
// again later. The device is the browser's own stand-in for one. See
// scripts/e2e-passkey.sh, which starts all of it.

import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { after, before, test } from "node:test";

import { launch, newPage as openPage, unique, violations } from "../helpers.mjs";

const WEB = process.env.ZENTIK_PUBLIC_URL;
const LINK = new RegExp(`${WEB}/join#[\\w-]{43}`);

let browser;
before(async () => (browser = await launch()));
after(async () => browser?.close());

const operator = (...args) => execFileSync(process.env.ZENTIK_E2E_TRACKER_BIN, args, { encoding: "utf8" });
function newWorkspace(owner = "Olive Owner") {
  const said = operator("new-workspace", "--name", unique("Team"), "--owner", owner);
  return { slug: /made the workspace (\S+),/.exec(said)[1], link: LINK.exec(said)[0] };
}

// A browser with a device that holds passkeys and asks who is there. With
// `says` false it is somebody else's finger.
async function newDevice(viewport) {
  const got = await openPage(browser, viewport);
  got.page.setDefaultTimeout(8000);
  const cdp = await got.context.newCDPSession(got.page);
  await cdp.send("WebAuthn.enable");
  const { authenticatorId } = await cdp.send("WebAuthn.addVirtualAuthenticator", {
    options: { protocol: "ctap2", transport: "internal", hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true },
  });
  return {
    ...got,
    says: (isUserVerified) => cdp.send("WebAuthn.setUserVerified", { authenticatorId, isUserVerified }),
    passkeys: async () => (await cdp.send("WebAuthn.getCredentials", { authenticatorId })).credentials,
  };
}

const button = (page, name) => page.getByRole("button", { name, exact: true });
const session = async (context) => (await context.cookies()).find((c) => c.name.endsWith("zentik_session"));

// Opens a link with a new passkey, up to the first page inside.
async function join(device, link) {
  await device.page.goto(link);
  await button(device.page, "Make a passkey").click();
  await device.page.waitForURL((u) => u.pathname !== "/join");
}
async function signOut(page) {
  await button(page, "Sign out").click();
  await page.waitForURL(`${WEB}/sign-in`);
}
// The sign-out button is in a project's list, so there is a project.
async function firstProject(page) {
  await page.waitForURL(/\/start\?workspace=/);
  await page.getByLabel("Project name").fill("Checkout");
  await button(page, "Create the project").click();
  await page.waitForURL(/\/w\/[^/]+\/CHE$/);
}

test("from an operator's link to signing in again", async () => {
  const { slug, link } = newWorkspace();
  const device = await newDevice();
  const { page, context, errors } = device;
  const sent = [];
  page.on("request", (r) => sent.push(r));
  const answers = [];
  page.on("response", (r) => r.url().includes("/sign-in/passkey/") && answers.push(r.text().catch(() => "")));

  await page.goto(link);
  await page.getByRole("heading", { level: 1, name: /^Join Team/ }).waitFor();
  await page.getByText("You were added as Olive Owner.").waitFor();
  assert.equal(page.url(), `${WEB}/join`, "the link stays in the address bar");
  assert.match(await page.title(), /^Join Team/);
  assert.deepEqual(await violations(page), []);
  await button(page, "Make a passkey").click();
  await firstProject(page);

  const kept = await session(context);
  assert.equal(kept.name, "__Host-zentik_session");
  assert.deepEqual([kept.httpOnly, kept.secure, kept.sameSite, kept.path], [true, true, "Lax", "/"]);
  const secret = link.split("#")[1];
  assert.ok(sent.every((r) => !r.url().includes(secret) && !(r.headers().referer ?? "").includes(secret)), "the link is in an address that was asked for");
  assert.ok((await Promise.all(answers)).every((a) => !a.includes(kept.value)), "a script was given the session");
  const log = readFileSync(process.env.ZENTIK_E2E_TRACKER_LOG, "utf8");
  assert.ok(log.includes("/v1/links/open") && !log.includes(secret) && !log.includes(kept.value), "the log holds what signs somebody in");

  await signOut(page);
  assert.equal(await session(context), undefined);
  // The session is over at the tracker, not only forgotten by this browser.
  await context.addCookies([kept]);
  await page.goto(WEB);
  assert.equal(await page.getByRole("heading", { level: 1 }).innerText().then((t) => /Checkout/.test(t)), false);
  await page.goto(`${WEB}/w/${slug}/CHE`);
  await page.waitForURL(`${WEB}/sign-in`);

  assert.deepEqual(await violations(page), []);
  await button(page, "Sign in with a passkey").click();
  await page.waitForURL(`${WEB}/w/${slug}/CHE`);
  assert.equal((await device.passkeys()).length, 1);

  // The link is used. Opened again it says so, and offers nothing.
  await page.goto(link);
  await page.getByRole("heading", { level: 1, name: "This link leads nowhere" }).waitFor();
  assert.deepEqual(await violations(page), []);
  assert.equal(await page.getByRole("button").count(), 0);
  // The browser itself notes a 404 on the console; nothing else did.
  assert.deepEqual(errors.filter((e) => !/status of 404/.test(e)), []);
  await context.close();
});

test("an owner adds somebody by a link, and gives them a new one when the device is lost", async () => {
  const { slug, link } = newWorkspace();
  const owner = await newDevice();
  const { page } = owner;
  await owner.context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: WEB });
  await join(owner, link);
  await firstProject(page);
  await page.goto(`${WEB}/w/${slug}/people`);
  await page.getByRole("link", { name: "Add somebody" }).click();
  // No identifier to type, and no owner by a link.
  assert.equal(await page.getByLabel("Sign-in identifier").count(), 0);
  assert.equal(await page.getByRole("radio", { name: /^Owner/ }).count(), 0);
  await page.getByText("They can be made an owner once they have joined.").waitFor();
  assert.deepEqual(await violations(page), []);
  await page.getByLabel("Name").fill("Ben Ito");
  await page.getByRole("radio", { name: /^Member/ }).check();
  await page.getByRole("radio", { name: /^Every project/ }).check();
  await button(page, "Add them as a member").click();
  await page.getByRole("heading", { level: 2, name: "Ben Ito" }).waitFor();
  const first = await page.getByLabel("Sign-in link").inputValue();
  assert.match(first, LINK);
  await page.getByText("Waiting for them to open their link").waitFor();
  await button(page, "Copy the link").click();
  await page.getByText("Copied.").waitFor();
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), first);
  assert.deepEqual(await violations(page), []);

  const lost = await newDevice();
  await join(lost, first);
  await lost.page.waitForURL(`${WEB}/w/${slug}/CHE`);
  // Shown once: a reload has no link, and says how they sign in now.
  await page.reload();
  await page.getByText("With a passkey").waitFor();
  assert.equal(await page.getByLabel("Sign-in link").count(), 0);
  assert.ok(!(await page.content()).includes("passkey:"), "the page names an account, which is the same in every workspace");

  await button(page, "New sign-in link").click();
  await page.getByRole("heading", { level: 3, name: "Make Ben Ito a new link?" }).waitFor();
  assert.deepEqual(await violations(page), []);
  await button(page, "Go back").click();
  assert.equal(await page.evaluate(() => document.activeElement?.id), "do-link", "the keyboard is lost on going back");
  await button(page, "New sign-in link").click();
  await button(page, "Make a new link").click();
  const second = await page.getByLabel("Sign-in link").inputValue();
  assert.match(second, LINK);
  assert.notEqual(second, first);
  assert.equal(await page.evaluate(() => document.activeElement?.id), "result");

  // The lost device is out at once, and its passkey opens nothing.
  await lost.page.goto(`${WEB}/w/${slug}/CHE`);
  await lost.page.waitForURL(`${WEB}/sign-in`);
  await button(lost.page, "Sign in with a passkey").click();
  await lost.page.getByRole("alert").getByText("That passkey opens nothing here.").waitFor();
  assert.deepEqual(await violations(lost.page), []);

  const found = await newDevice();
  await join(found, second);
  await found.page.waitForURL(`${WEB}/w/${slug}/CHE`);
  await page.reload();
  for (const line of ["Ben Ito opened their sign-in link", "You made Ben Ito a sign-in link", "You added Ben Ito"]) await page.getByText(line).first().waitFor();

  // Ending access signs them out as well.
  await button(page, "End access").click();
  await button(page, "End access").click();
  await page.getByText("Their access has ended.").waitFor();
  await found.page.goto(`${WEB}/w/${slug}/CHE`);
  await found.page.waitForURL(`${WEB}/sign-in`);
  for (const d of [owner, lost, found]) await d.context.close();
});

test("somebody who has a passkey here opens a second workspace with it", async () => {
  const one = newWorkspace("Priya Nair");
  const two = newWorkspace("Priya Nair");
  const device = await newDevice();
  await join(device, one.link);
  await firstProject(device.page);
  await device.page.goto(two.link);
  await button(device.page, "Use the one I have here").click();
  await device.page.waitForURL((u) => u.pathname !== "/join");
  assert.equal((await device.passkeys()).length, 1);
  for (const { slug } of [one, two]) {
    const got = await device.page.goto(`${WEB}/w/${slug}/people`);
    assert.equal(got.status(), 200);
    await device.page.getByRole("heading", { level: 1, name: "People" }).waitFor();
  }
  await device.context.close();
});

test("an owner who is locked out is let back in by whoever runs the server", async () => {
  const { slug, link } = newWorkspace();
  await join(await newDevice(), link);
  const said = operator("owner-link", "--workspace", slug, "--owner", "Olive Owner");
  const device = await newDevice();
  await join(device, LINK.exec(said)[0]);
  await firstProject(device.page);
  await device.page.goto(`${WEB}/w/${slug}/people`);
  await device.page.getByRole("link", { name: /Olive Owner/ }).click();
  await device.page.getByText("Whoever runs this server made you a sign-in link").first().waitFor();
  assert.equal(await button(device.page, "New sign-in link").count(), 0, "an owner is offered a link for themselves");
  await device.context.close();
});

test("a device that does not say who is there signs nobody in, and the link is not spent", async () => {
  const { link } = newWorkspace();
  const device = await newDevice();
  const { page } = device;
  await device.says(false);
  await page.goto(link);
  await button(page, "Make a passkey").click();
  await page.getByRole("alert").getByText("the link still works").waitFor();
  assert.deepEqual(await violations(page), []);
  await device.says(true);
  await button(page, "Make a passkey").click();
  await firstProject(page);
  await signOut(page);
  await device.says(false);
  await button(page, "Sign in with a passkey").click();
  await page.getByRole("alert").getByText("No passkey was used").waitFor();
  assert.equal(await session(device.context), undefined);
  await device.context.close();
});

test("joining and signing in, from the keyboard alone and on a phone", async () => {
  const { link } = newWorkspace();
  const device = await newDevice({ width: 390, height: 844 });
  const { page } = device;
  const on = () => page.evaluate(() => document.activeElement?.textContent?.trim());
  const sizes = async (where) => {
    for (const box of await page.locator("a:visible, button:visible, input:visible").all()) {
      const { width, height } = await box.boundingBox();
      assert.ok(width >= 44 && height >= 44, `${where}: ${await box.innerText()} is ${width} by ${height}`);
    }
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), `${where} scrolls sideways`);
  };
  await page.goto(link);
  await button(page, "Make a passkey").waitFor();
  await sizes("joining");
  await page.keyboard.press("Tab");
  assert.equal(await on(), "Make a passkey", "the first stop is the way in");
  await page.keyboard.press("Tab");
  assert.equal(await on(), "Use the one I have here");
  await page.keyboard.press("Shift+Tab");
  await page.keyboard.press("Enter");
  await firstProject(page);
  await device.context.clearCookies();
  await page.goto(`${WEB}/sign-in`);
  await sizes("sign-in");
  await page.keyboard.press("Tab");
  assert.equal(await on(), "Sign in with a passkey");
  await page.keyboard.press("Enter");
  await page.waitForURL(/\/CHE$/);
  await device.context.close();
});

test("a page with no link says so, and nobody makes a workspace by themselves", async () => {
  const device = await newDevice();
  const { page } = device;
  await page.goto(`${WEB}/join`);
  await page.getByText("there is no link here").waitFor();
  const { slug, link } = newWorkspace();
  await join(device, link);
  await firstProject(page);
  await page.goto(`${WEB}/start`);
  await page.waitForURL(`${WEB}/w/${slug}/CHE`);
  await device.context.close();
});

test("the four steps answer this site's own pages, and nothing long", async () => {
  const ask = (step, headers = {}, body = "{}") => fetch(`${WEB}/sign-in/passkey/${step}`, { method: "POST", headers: { "content-type": "application/json", ...headers }, body });
  for (const step of ["options", "finish", "look", "open"]) {
    for (const headers of [{ "sec-fetch-site": "cross-site" }, { "sec-fetch-site": "same-site" }, { "sec-fetch-site": "none" }, { origin: "https://elsewhere.example.com" }, { origin: "null" }]) {
      const got = await ask(step, headers);
      assert.equal(got.status, 403, `${step} from ${JSON.stringify(headers)}`);
      assert.equal(got.headers.get("set-cookie"), null);
    }
    assert.equal((await ask(step, {}, `"${"a".repeat(25 * 1024)}"`)).status, 413, `${step} with 25 KiB`);
    assert.equal((await fetch(`${WEB}/sign-in/passkey/${step}`)).status, 405, `${step} by GET`);
    assert.equal((await ask(step)).headers.get("cache-control"), "no-store");
  }
  for (const step of ["toString", "constructor", "sign-out", "x"]) assert.equal((await ask(step)).status, 404, step);
});

test("the development sign-in and a provider's are not here", async () => {
  for (const path of ["/sign-in/start", "/sign-in/callback"]) {
    const got = await fetch(`${WEB}${path}`, { method: path.endsWith("start") ? "POST" : "GET", redirect: "manual" });
    assert.ok(got.status === 404 || got.status === 303, `${path}: ${got.status}`);
    assert.ok(!got.headers.getSetCookie().some((c) => /^(__Host-)?zentik_session=[^;]/.test(c)), path);
  }
  const device = await newDevice();
  await device.page.goto(`${WEB}/sign-in`);
  assert.equal(await device.page.getByRole("textbox").count(), 0, "there is a name or a password to type");
  await device.context.close();
});
