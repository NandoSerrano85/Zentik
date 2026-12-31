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
import { createHash, createHmac, randomBytes } from "node:crypto";
import { readFileSync } from "node:fs";
import { request } from "node:https";
import { after, before, test } from "node:test";

import { chromium } from "playwright";

import { newPage, unique, violations } from "../helpers.mjs";

const BASE = process.env.ZENTIK_PUBLIC_URL;
const ISSUER = process.env.ZENTIK_OIDC_ISSUER;
const TRACKER = process.env.ZENTIK_TRACKER_URL;
const PASSWORD = process.env.ZENTIK_E2E_KC_PASSWORD;
const NEW_PASSWORD = process.env.ZENTIK_E2E_KC_NEW_PASSWORD;
const CLIENT = process.env.ZENTIK_OIDC_CLIENT_ID;
const SECRET = process.env.ZENTIK_OIDC_CLIENT_SECRET;
assert.ok(BASE && ISSUER && TRACKER && PASSWORD && NEW_PASSWORD && CLIENT && SECRET, "run this through scripts/e2e-keycloak.sh");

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

// Where a part of a page is, and how it looks.
const placed = (page, selector) =>
  page.locator(selector).first().evaluate((el) => {
    const [r, c] = [el.getBoundingClientRect(), getComputedStyle(el)];
    return { x: Math.round(r.left), y: Math.round(r.top), color: c.color, font: `${c.fontSize} ${c.fontWeight} ${c.fontFamily}`, spacing: `${c.lineHeight} ${c.letterSpacing}` };
  });
// How a control is drawn: everything that says what it is and how large.
const DRAWN = ["height", "color", "backgroundColor", "borderTopWidth", "borderTopStyle", "borderTopColor", "borderBottomColor", "borderTopLeftRadius", "fontSize", "fontWeight", "fontFamily", "lineHeight"];
const drawn = (page, selector, properties = DRAWN) =>
  page.locator(selector).first().evaluate((el, names) => Object.fromEntries(names.map((name) => [name, getComputedStyle(el)[name]])), properties);
// Words have no edge and no size of their own.
const WORDS = ["color", "fontSize", "fontWeight", "fontFamily", "lineHeight"];
// The button as it stands and under a mouse, and the ring the keyboard sees
// on it and on a field. Focus that comes from a field shows, as a key's does.
async function handled(page, button, field) {
  const RING = ["outlineWidth", "outlineStyle", "outlineColor"];
  await page.locator(field).first().focus();
  const got = { fieldRing: await drawn(page, field, RING) };
  await page.locator(button).first().focus();
  got.buttonRing = await drawn(page, button, [...RING, "outlineOffset"]);
  await page.locator(button).first().hover();
  got.buttonUnderMouse = await drawn(page, button, ["backgroundColor", "color"]);
  await page.mouse.move(0, 0);
  got.button = await drawn(page, button, [...DRAWN, "paddingLeft", "paddingRight"]);
  return got;
}
// Zentik's sign-in has a button and no field, so one of each kind is put on
// that page as its own forms write them, in its own stylesheet.
async function zentiksControls(page) {
  // React takes the page over after it has loaded, and draws it again if it
  // then finds something it did not write.
  await page.waitForFunction(() => Object.keys(document.querySelector(".go") ?? {}).some((k) => k.startsWith("__reactFiber")));
  await page.evaluate(() => {
    const field = (invalid) => `<div class="field"><label>Name</label><input class="input"${invalid ? ' aria-invalid="true"' : ""}></div>`;
    document.querySelector(".go").closest("main").insertAdjacentHTML("beforeend", `<div id="sample">${field(false)}${field(true)}<p class="err">Wrong</p></div>`);
  });
  const gaps = await page.evaluate(() => {
    const [label, input, wrong] = ["#sample label", "#sample .input", "#sample .err"].map((s) => document.querySelector(s));
    return { labelToField: Math.round(input.getBoundingClientRect().top - label.getBoundingClientRect().bottom), fieldToError: parseFloat(getComputedStyle(wrong).marginTop) };
  });
  const got = {
    ...(await handled(page, ".go", "#sample .input")),
    label: await drawn(page, "#sample label", WORDS),
    field: await drawn(page, "#sample .input"),
    padding: await drawn(page, "#sample .input", ["paddingLeft"]),
    wrongField: await drawn(page, "#sample .input[aria-invalid]", ["borderTopColor"]),
    error: await drawn(page, "#sample .err", WORDS),
    ...gaps,
  };
  await page.evaluate(() => document.getElementById("sample").remove());
  return got;
}
// Keycloak draws a field as a box around an input. `at` is the input.
async function keycloaksControls(page, at, { button = ".pf-m-primary", wrong } = {}) {
  const box = `.pf-v5-c-form-control:has(> ${at})`;
  const got = { ...(await handled(page, button, at)), field: await drawn(page, box), padding: await drawn(page, at, ["paddingLeft"]) };
  assert.deepEqual(await drawn(page, at, ["borderTopWidth"]), { borderTopWidth: "0px" }, `${at} has one edge`);
  const label = `.pf-v5-c-form__group:has(${at}) .pf-v5-c-form__label-text`;
  got.label = await drawn(page, label, WORDS);
  got.labelToField = await page.evaluate(([l, b]) => {
    const text = document.querySelector(l).closest("label").getBoundingClientRect();
    return Math.round(document.querySelector(b).getBoundingClientRect().top - text.bottom);
  }, [label, box]);
  if (wrong) {
    delete got.field;
    got.wrongField = await drawn(page, box, ["borderTopColor"]);
    got.error = await drawn(page, wrong, WORDS);
    got.fieldToError = await page.evaluate(([w, b]) => Math.round(document.querySelector(w).getBoundingClientRect().top - document.querySelector(b).getBoundingClientRect().bottom), [wrong, box]);
  }
  return got;
}
const sameAs = (theirs, ours, what) => assert.deepEqual(theirs, Object.fromEntries(Object.keys(theirs).map((k) => [k, ours[k]])), what);
// What a screen reader is told about a field besides its name.
const described = (page, at) => page.locator(at).evaluate((el) => (el.getAttribute("aria-describedby") ?? "").split(" ").map((id) => document.getElementById(id)?.textContent.trim().replace(/\s+/g, " ")).filter(Boolean).join(" "));

// One of Keycloak's pages, held to what Zentik's own are held to.
async function likeZentik(page, what) {
  await page.evaluate(() => document.fonts.ready);
  assert.ok(page.url().startsWith(ISSUER), `${what}: at ${page.url()}`);
  assert.deepEqual(await violations(page), [], what);
  const seen = await page.evaluate(() => {
    const small = [];
    for (const el of document.querySelectorAll("a, button, input:not([type=hidden]), [role=radio]")) {
      const target = el.type === "checkbox" ? el.labels[0] : (el.closest("span.pf-v5-c-form-control, div.pf-v5-c-form-control") ?? el);
      const r = target.getBoundingClientRect();
      if (r.height && (r.height < 44 || r.width < 44)) small.push(`${el.id || el.textContent.trim()}: ${r.width} by ${r.height}`);
    }
    return { small, sideways: document.documentElement.scrollWidth > innerWidth, font: document.fonts.check('600 24px "Fira Sans"') && [...document.fonts].some((f) => f.status === "loaded" && f.family.includes("Fira Sans")) };
  });
  assert.deepEqual(seen, { small: [], sideways: false, font: true }, what);
}

const WRONG = "What you entered does not match an account. Check it and try again.";

test("Keycloak's pages look as Zentik's sign-in does, at a desk and on a phone", async () => {
  for (const viewport of [{ width: 1440, height: 1000 }, { width: 900, height: 800 }, { width: 390, height: 844 }, { width: 320, height: 640 }]) {
    const { page, context, errors } = await open();
    const elsewhere = [];
    page.on("request", (r) => {
      if (![BASE, ISSUER].some((a) => new URL(r.url()).origin === new URL(a).origin)) elsewhere.push(r.url());
    });
    await page.setViewportSize(viewport);
    const at = `${viewport.width} wide`;
    await page.goto(`${BASE}/sign-in`);
    await page.evaluate(() => document.fonts.ready);
    const parts = { name: [".wordmark", "#kc-header-wrapper"], heading: ["h1", "h1"], beside: [".ftitle", ".zk-side-title"], more: [".fsay", ".zk-side-say"], link: [".more a", ".zk-more a"] };
    const here = {};
    for (const [part, [ours]] of Object.entries(parts)) here[part] = await placed(page, ours);
    const controls = await zentiksControls(page);
    await page.getByRole("button", { name: "Sign in" }).click();
    await page.locator("#username").waitFor();
    await likeZentik(page, at);
    assert.equal(await page.title(), "Sign in \u00b7 Zentik");
    for (const [part, [, theirs]] of Object.entries(parts)) {
      const there = await placed(page, theirs);
      // Its page has two fields that this one does not, so what comes after
      // them is lower: the link everywhere, the words on a phone.
      if (part === "link" || (viewport.width <= 760 && (part === "beside" || part === "more"))) delete there.y, delete here[part].y;
      assert.deepEqual(there, here[part], `${at}: the ${part}`);
    }
    // The keyboard starts in the first field and meets things in order.
    const stops = [];
    for (let i = 0; i < 6; i++) {
      stops.push(await page.evaluate(() => document.activeElement.id || document.activeElement.textContent.trim()));
      await page.keyboard.press("Tab");
    }
    assert.deepEqual(stops, ["username", "password", "password-show-password", "kc-login", "Get an account", "What Zentik is"], at);
    assert.deepEqual(await page.locator(".zk-more a").evaluateAll((as) => as.map((a) => a.href)), [`${BASE}/register`, `${BASE}/`]);
    sameAs(await keycloaksControls(page, "#username"), controls, `${at}: the button and a field`);

    // A wrong password: said with the field, in the title, and not which half
    // was wrong.
    await page.locator("#username").fill("nobody-by-this-name");
    await page.locator("#password").fill("not a password");
    await page.locator("#kc-login").click();
    await page.locator("#input-error-username").waitFor();
    await likeZentik(page, `${at}, a wrong password`);
    assert.equal(await page.title(), "Not signed in \u00b7 Zentik");
    assert.equal(await described(page, "#username"), WRONG);
    sameAs(await keycloaksControls(page, "#username", { wrong: "#input-error-username .pf-v5-c-helper-text__item-text" }), controls, `${at}: a field that is wrong`);
    assert.deepEqual(elsewhere, [], "everything on both pages comes from the two of them");
    assert.deepEqual(errors, []);

    // An error of Keycloak's own leads back.
    await page.goto(signInRequest({ redirect_uri: "https://elsewhere.example.com/" }).url);
    await likeZentik(page, `${at}, an error`);
    assert.equal(await page.title(), "That did not work \u00b7 Zentik");
    await page.getByRole("link", { name: "Back to Zentik" }).click();
    await page.waitForURL(`${BASE}/sign-in`);
    await context.close();
  }
});

// One word with no place to break it, wider than a phone.
const TABLET = "TabletOfSomebodyWithAVeryLongNameWrittenAsOneWordAndNoPlaceToBreakIt";
const SHORT = "A password needs 12 characters or more.";

// The six figures an authenticator app shows for this secret now.
function codeFor(secret, at = Date.now()) {
  const count = Buffer.alloc(8);
  count.writeBigUInt64BE(BigInt(Math.floor(at / 30_000)));
  const mac = createHmac("sha1", secret).update(count).digest();
  const n = mac.readUInt32BE(mac[19] & 15) & 0x7fffffff;
  return String(n % 1_000_000).padStart(6, "0");
}

test("somebody just added chooses a password and sets up a second factor, on pages that look the same", async () => {
  const { page, context, errors } = await open();
  await page.goto(`${BASE}/sign-in`);
  const controls = await zentiksControls(page);
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.locator("#username").fill("ben");
  await page.locator("#password").fill(NEW_PASSWORD);
  await page.locator("#kc-login").click();
  const mine = `${NEW_PASSWORD}-mine`;
  let secret = "";
  // Keycloak decides which of the two comes first.
  for (let step = 0; step < 2; step++) {
    await page.locator("#totp, #password-new").waitFor();
    if (await page.locator("#totp").count()) {
      await likeZentik(page, "the second factor");
      assert.equal(await page.title(), "Set up your second factor \u00b7 Zentik");
      secret = await page.locator("#totpSecret").inputValue();
      await page.getByLabel("One-time code").fill("000000");
      await page.getByLabel("Device name").fill("phone");
      await page.getByRole("button", { name: "Continue" }).click();
      await page.locator("#totp[aria-invalid=true]").waitFor();
      await likeZentik(page, "the second factor, a wrong code");
      assert.equal(await page.title(), "Not accepted: Set up your second factor \u00b7 Zentik");
      sameAs(await keycloaksControls(page, "#totp", { wrong: "#input-error-otp-code" }), controls, "the second factor, a wrong code");
      secret = await page.locator("#totpSecret").inputValue();
      await page.getByLabel("One-time code").fill(codeFor(secret));
      await page.getByLabel("Device name").fill("phone");
      await page.getByRole("button", { name: "Continue" }).click();
      await page.locator("#totp").waitFor({ state: "detached" });
    } else {
      await likeZentik(page, "a new password");
      assert.equal(await page.title(), "Choose a new password \u00b7 Zentik");
      // Too short: Keycloak says so under the field as it is left, and above
      // the form once it is sent. Both times it belongs to the field.
      const invalid = () => page.locator("#password-new").getAttribute("aria-invalid");
      assert.deepEqual([await described(page, "#password-new"), await invalid()], ["", ""]);
      await page.locator("#password-new").fill("short");
      await page.locator("#password-confirm").fill("short");
      await page.locator("#input-error-container-password-new li").waitFor();
      assert.deepEqual([await described(page, "#password-new"), await invalid()], [SHORT, "true"]);
      await likeZentik(page, "a new password, too short");
      sameAs(await keycloaksControls(page, "#password-new", { wrong: "#input-error-container-password-new li" }), controls, "a new password, too short");
      await page.getByRole("button", { name: "Continue" }).click();
      await page.locator(".pf-v5-c-alert").waitFor();
      assert.deepEqual([await described(page, "#password-new"), await invalid()], [SHORT, "true"]);
      assert.equal(await page.title(), "Not accepted: Choose a new password \u00b7 Zentik");
      await likeZentik(page, "a new password, refused as too short");
      await page.locator("#password-new").fill(mine);
      await page.locator("#password-confirm").fill("something else");
      await page.getByRole("button", { name: "Continue" }).click();
      await page.getByText("The two passwords are not the same.").waitFor();
      await likeZentik(page, "a new password, typed two ways");
      await page.locator("#password-new").fill(mine);
      await page.locator("#password-confirm").fill(mine);
      await page.getByRole("button", { name: "Continue" }).click();
      await page.locator("#password-new").waitFor({ state: "detached" });
    }
  }
  await page.waitForURL(`${BASE}/start`);
  assert.ok((await cookiesOf(context))[SESSION], "signed in");

  // Recovery codes, which are shown once. The warning reads as one, and the
  // button that is not ready looks it.
  for (const width of [1440, 320]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(signInRequest({ kc_action: "CONFIGURE_RECOVERY_AUTHN_CODES" }).url);
    await page.locator("#kc-recovery-codes-list").waitFor();
    await likeZentik(page, `recovery codes, ${width} wide`);
    const laid = await page.evaluate(() => {
      const [title, why] = ["title", "description"].map((part) => document.querySelector(`.pf-v5-c-alert__${part}`));
      const list = document.getElementById("kc-recovery-codes-list");
      return { under: why.getBoundingClientRect().top >= title.getBoundingClientRect().bottom, strong: Number(getComputedStyle(title).fontWeight) > Number(getComputedStyle(why).fontWeight), fits: list.scrollWidth <= list.clientWidth };
    });
    assert.deepEqual(laid, { under: true, strong: true, fits: true }, `${width} wide`);
    const look = () => page.locator("#saveRecoveryAuthnCodesBtn").evaluate((el) => [getComputedStyle(el).backgroundColor, getComputedStyle(el).borderStyle]);
    const before = await look();
    await page.getByLabel("I have saved these codes somewhere safe").check();
    const ready = await look();
    assert.ok(before[0] !== ready[0] && before[1] !== ready[1], `not ready ${before}, ready ${ready}`);
  }
  await page.setViewportSize({ width: 1440, height: 1000 });

  // A second device.
  await page.goto(signInRequest({ kc_action: "CONFIGURE_TOTP" }).url);
  await page.locator("#totpSecret").waitFor({ state: "attached" });
  await likeZentik(page, "a second device");
  const [go, stop] = await Promise.all(["Continue", "Cancel"].map((name) => page.getByRole("button", { name }).boundingBox()));
  assert.ok(stop.x - (go.x + go.width) >= 8 || stop.y - (go.y + go.height) >= 8, "the two buttons do not touch");
  const other = await page.locator("#totpSecret").inputValue();
  await page.getByLabel("One-time code").fill(codeFor(other));
  await page.getByLabel("Device name").fill(TABLET);
  await page.getByRole("button", { name: "Continue" }).click();
  await page.waitForURL((url) => url.href.startsWith(BASE));

  // From a browser that is not signed in, the second factor is asked for.
  await context.clearCookies();
  await page.goto(`${BASE}/sign-in`);
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.locator("#username").fill("ben");
  await page.locator("#password").fill(mine);
  await page.locator("#kc-login").click();
  await page.locator("#otp").waitFor();
  await likeZentik(page, "asked for the code");
  assert.equal(await page.title(), "Enter your code \u00b7 Zentik");
  // Which device is chosen can be seen, and changed without a mouse.
  const phone = page.getByRole("radio", { name: "phone" });
  const tablet = page.getByRole("radio", { name: TABLET });
  const phoneId = (await phone.getAttribute("onclick")).match(/[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}/)[0];
  const tabletId = (await tablet.getAttribute("onclick")).match(/[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}/)[0];
  assert.notEqual(phoneId, tabletId);
  await page.getByRole("radiogroup", { name: "Which device" }).waitFor();
  assert.deepEqual([await phone.isChecked(), await tablet.isChecked()], [true, false]);
  await page.keyboard.press("Shift+Tab");
  await page.keyboard.press("ArrowDown");
  assert.deepEqual([await phone.isChecked(), await tablet.isChecked()], [false, true]);
  assert.equal(await tablet.evaluate((el) => el === document.activeElement), true, "the keyboard goes with the choice");
  assert.equal(await tablet.evaluate((el) => getComputedStyle(el).outlineColor), "rgb(11, 87, 208)", "and its edge shows at once");
  await likeZentik(page, "the other device");
  assert.equal((await cookiesOf(context))[SESSION], undefined, "a password alone is not enough for somebody with a second factor");
  await page.keyboard.press("Tab");
  // Keycloak takes a code once, and this device's was used to set it up; the
  // next one is already good.
  await page.keyboard.type(codeFor(other, Date.now() + 30_000));
  await page.keyboard.press("Enter");
  await page.waitForURL(`${BASE}/start`);
  assert.ok((await cookiesOf(context))[SESSION], "the second device's code is taken");

  // Pages that nothing in Zentik leads to, and Keycloak's own account page does.
  for (const width of [1440, 320]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(signInRequest({ kc_action: `delete_credential:${tabletId}` }).url);
    await page.locator("#kc-delete-text").getByText(TABLET).waitFor();
    await likeZentik(page, `taking a device away, ${width} wide`);
    // Somebody who is signed in is led to their work, not to the sign-in.
    assert.equal(await page.getByRole("link", { name: "Back to Zentik" }).getAttribute("href"), `${BASE}/`);
    await page.goto(signInRequest({ kc_action: "webauthn-register" }).url);
    await page.locator("#registerWebAuthn").waitFor();
    await likeZentik(page, `a passkey, ${width} wide`);
    const [register, cancel] = await Promise.all(["#registerWebAuthn", "#cancelWebAuthnAIA"].map((at) => page.locator(at).boundingBox()));
    assert.ok(cancel.width < register.width && cancel.y === register.y, `Cancel is ${cancel.width} wide and Register ${register.width}`);
    await page.goto(`${ISSUER}/protocol/openid-connect/logout`);
    await page.locator("#kc-logout").waitFor();
    await likeZentik(page, `signing out at Keycloak, ${width} wide`);
    const [asked, out] = await Promise.all(["#kc-logout-confirm .instruction", "#kc-logout"].map((at) => page.locator(at).boundingBox()));
    assert.ok(out.y - (asked.y + asked.height) >= 18, "the button is clear of the question");
  }
  assert.deepEqual(errors, []);
  await context.close();
});

// The administrator may leave out a name and an email. Keycloak then asks for
// them, with the empty fields marked as wrong from the start.
test("somebody added with only a username is asked for the rest, and told of no mistake they did not make", async () => {
  const { page, context, errors } = await open();
  await page.goto(`${BASE}/sign-in`);
  const controls = await zentiksControls(page);
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.locator("#username").fill("cal");
  await page.locator("#password").fill(NEW_PASSWORD);
  await page.locator("#kc-login").click();
  for (const field of ["#password-new", "#password-confirm"]) await page.locator(field).fill(`${NEW_PASSWORD}-cal`);
  await page.getByRole("button", { name: "Continue" }).click();
  await page.locator("#kc-update-profile-form").waitFor();
  for (const width of [1440, 320]) {
    await page.setViewportSize({ width, height: 900 });
    await likeZentik(page, `the rest of an account, ${width} wide`);
  }
  await page.setViewportSize({ width: 1440, height: 1000 });
  assert.equal(await page.title(), "Not finished: Your name and email \u00b7 Zentik");
  assert.equal(await page.getByRole("heading", { level: 1 }).innerText(), "Your name and email");
  assert.deepEqual(await Promise.all(["#email", "#firstName", "#lastName"].map((at) => described(page, at))), Array(3).fill("Fill this in."));
  sameAs(await keycloaksControls(page, "#email", { wrong: "#input-error-email .pf-v5-c-helper-text__item-text" }), controls, "the rest of an account");
  await page.getByLabel("Email").fill("cal");
  // A name with letters that are in the typeface's second file.
  const second = () => page.evaluate(() => [...document.fonts].some((f) => f.status === "loaded" && f.unicodeRange.includes("U+100-")));
  assert.equal(await second(), false, "it is not fetched for nothing");
  await page.getByLabel("First name").fill("Łukasz");
  await page.evaluate(() => document.fonts.ready);
  assert.equal(await second(), true);
  await page.getByLabel("Last name").fill("Osei");
  await page.getByRole("button", { name: "Continue" }).click();
  await page.getByText("That is not an email address.").waitFor();
  assert.equal(await described(page, "#email"), "That is not an email address.");
  assert.equal(await page.title(), "Not finished: Your name and email \u00b7 Zentik");
  await page.getByLabel("Email").fill("cal@example.com");
  await page.getByRole("button", { name: "Continue" }).click();
  await page.waitForURL(`${BASE}/start`);
  assert.equal(claimsOf((await cookiesOf(context))[SESSION].value).name, "Łukasz Osei");
  assert.deepEqual(errors, []);

  // Asked for the password again until the account is locked, which two wrong
  // ones in quick succession do, and thirty at any pace. Keycloak then shows a
  // second field for the username; each still has a name of its own.
  await page.goto(signInRequest({ prompt: "login" }).url);
  for (let i = 0; i < 31 && !(await page.locator("#username").count()); i++) {
    await page.locator("#password").fill("not a password");
    await Promise.all([page.waitForEvent("load"), page.locator("#kc-login").click()]);
  }
  await page.locator("#username").waitFor();
  assert.equal(await described(page, "#username"), WRONG);
  await likeZentik(page, "asked again, with the account locked");
  assert.deepEqual(await page.locator("#kc-attempted-username, #username").evaluateAll((els) => els.map((el) => el.labels.length)), [1, 1]);
  await context.close();
});

test("somebody asked for their password again sees whose it is, and in words how to be someone else", async () => {
  const { page, context } = await open();
  await page.goto(`${BASE}/sign-in`);
  await signInAtKeycloak(page);
  await page.waitForURL(`${BASE}/start`);
  await page.goto(signInRequest({ prompt: "login" }).url);
  await page.locator("#kc-attempted-username").waitFor();
  assert.equal(await page.locator("#kc-attempted-username").inputValue(), "ana");
  assert.equal(await page.locator("#username:visible").count(), 0, "the password is the only field");
  await page.getByText("Enter your password again before you go on.").waitFor();
  // Once: two in a row would have Keycloak hold ana's sign-ins for a minute.
  await page.locator("#password").fill("not a password");
  await page.locator("#kc-login").click();
  await page.getByText(WRONG).waitFor();
  for (const width of [1440, 320]) {
    await page.setViewportSize({ width, height: 900 });
    await likeZentik(page, `asked again, ${width} wide`);
    // The words are on the page, whole, and inside the button.
    const seen = await page.locator("#reset-login").evaluate((el) => {
      const range = document.createRange();
      range.selectNodeContents(el.querySelector(".kc-tooltip-text"));
      const [words, button] = [range.getBoundingClientRect(), el.getBoundingClientRect()];
      const look = getComputedStyle(el.querySelector(".kc-tooltip-text"));
      return { text: el.innerText.trim(), shown: look.visibility === "visible" && look.opacity === "1" && words.width > 100, inside: words.left >= button.left && words.right <= button.right && words.top >= button.top && words.bottom <= button.bottom };
    });
    assert.deepEqual(seen, { text: "Sign in as someone else", shown: true, inside: true }, `${width} wide`);
    const [whose, way] = [await placed(page, ".pf-v5-c-form-control:has(> #kc-attempted-username)"), await placed(page, "#reset-login")];
    assert.ok(way.x === whose.x || way.y === whose.y, "the way out lines up with the name");
  }
  await page.getByRole("button", { name: "Sign in as someone else" }).click();
  await page.locator("#username").waitFor();
  assert.equal(await page.locator("#kc-attempted-username").count(), 0);
  // Signing in, which also clears the count of wrong passwords.
  await page.locator("#username").fill("ana");
  await page.locator("#password").fill(PASSWORD);
  await page.locator("#kc-login").click();
  await page.waitForURL((url) => url.href.startsWith(BASE));
  await context.close();
});

test("a page of Keycloak's that has run out says so, and its two links say where each leads", async () => {
  const { page, context } = await open();
  await page.goto(`${BASE}/sign-in`);
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.locator("#username").waitFor();
  const old = new URL(await page.locator("#kc-form-login").getAttribute("action"));
  old.searchParams.set("execution", "00000000-0000-0000-0000-000000000000");
  await page.goto(old.href);
  await page.locator("#loginRestartLink").waitFor();
  await likeZentik(page, "a page that has run out");
  assert.equal(await page.title(), "This page has run out \u00b7 Zentik");
  assert.equal((await page.locator("#instruction1").innerText()).replace(/\s+/g, " ").trim(), "To sign in from the beginning, start again. To go on from where you were, continue.");
  await page.getByRole("link", { name: "start again" }).click();
  await page.locator("#username").waitFor();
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

  // An approver names somebody by the ID Keycloak shows beside them. Typed
  // as it is there, it means the person who signs in with it: hers is known
  // to be hers already. Her email address is told apart from it.
  await page.getByRole("link", { name: "Members and GitHub" }).click();
  await page.getByText("In Keycloak, open Users, then the person, and copy their ID.").waitFor();
  await page.getByLabel("Name", { exact: true }).fill("Somebody else");
  await page.getByLabel("Sign-in ID").fill("ana@example.com");
  await page.getByRole("button", { name: "Add as a member" }).click();
  await page.getByText("That looks like an email address.").waitFor();
  await page.getByLabel("Sign-in ID").fill(claims.sub);
  await page.getByRole("button", { name: "Add as a member" }).click();
  await page.getByText("Someone in this workspace already has that sign-in.").waitFor();
  assert.deepEqual(errors.splice(0).filter((e) => !/409|422/.test(e)), []);
  await page.goto(home);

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
