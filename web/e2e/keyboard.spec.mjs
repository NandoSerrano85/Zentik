// Gate, phase 1: a person can create, move, block and finish an issue using
// only the keyboard.
//
// Every action below is a key press. Nothing is clicked and no field is
// filled by script. The checks read the page; they never act on it.

import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { createServer } from "node:http";
import { after, before, test } from "node:test";

import { BASE, addMember, freshTeamAs, launch, newPage, startAgent, unique, writeIssue } from "./helpers.mjs";

let browser;
before(async () => (browser = await launch()));
after(async () => browser?.close());

// What has the keyboard: its name as a person would know it, and whether
// the focus can be seen.
async function focused(page) {
  return page.evaluate(() => {
    const el = document.activeElement;
    if (!el || el === document.body) return { name: "", tag: "", visible: false };
    const label = el.labels?.[0]?.textContent ?? "";
    const style = getComputedStyle(el);
    return {
      name: (el.getAttribute("aria-label") || label || el.textContent || "").replace(/\s+/g, " ").trim(),
      tag: el.tagName.toLowerCase(),
      id: el.id,
      visible: style.outlineStyle !== "none" && parseFloat(style.outlineWidth) >= 2,
    };
  });
}

// Presses Tab until the keyboard is on the thing named, as a person would.
async function tabTo(page, name, { back = false } = {}) {
  const matches = (f) => (name instanceof RegExp ? name.test(f.name) : f.name === name);
  for (let k = 0; k < 120; k++) {
    await page.keyboard.press(back ? "Shift+Tab" : "Tab");
    const f = await focused(page);
    if (matches(f)) {
      assert.ok(f.visible, `the focus on “${f.name}” cannot be seen`);
      return f;
    }
  }
  assert.fail(`Tab never reached “${name}”`);
}

const text = (page, selector) => page.evaluate((s) => document.querySelector(s)?.textContent?.replace(/\s+/g, " ").trim() ?? "", selector);
const field = (page, label) =>
  page.evaluate((l) => {
    const line = [...document.querySelectorAll(".block:not(.past) > .ln")].find((ln) => ln.querySelector(".lb")?.textContent === l);
    return line?.querySelector(".val")?.textContent?.replace(/\s+/g, " ").trim() ?? "";
  }, label);
const rowState = (page, key) => text(page, `[data-key="${key}"] .s`);
const sectionCount = (page, name) =>
  page.evaluate((n) => {
    const b = [...document.querySelectorAll(".sec")].find((x) => x.querySelector("span")?.textContent === n);
    return b ? parseInt(b.querySelector(".count").textContent, 10) : -1;
  }, name);

async function waitFor(page, read, want, what) {
  const until = Date.now() + 5000;
  let got;
  while (Date.now() < until) {
    got = await read();
    if (want instanceof RegExp ? want.test(got) : got === want) return;
    await page.waitForTimeout(25);
  }
  assert.fail(`${what}: got “${got}”, wanted “${want}”`);
}

test("create, move, block and finish an issue with the keyboard alone", async () => {
  const { page, context, errors } = await newPage(browser);

  // Sign in.
  await page.goto(`${BASE}/sign-in`);
  await tabTo(page, "Your name");
  await page.keyboard.type(unique("Keys"));
  await page.keyboard.press("Enter");
  await page.waitForURL(/\/start/);

  // First run: a workspace and a project.
  await tabTo(page, "Team name");
  await page.keyboard.type(unique("Keyboard team"));
  await page.keyboard.press("Tab");
  assert.equal((await focused(page)).name, "Project name");
  await page.keyboard.type("Checkout");
  await page.keyboard.press("Tab");
  assert.equal((await focused(page)).name, "Project key");
  assert.equal(await page.evaluate(() => document.activeElement.value), "CHE", "the key is suggested from the name");
  await page.keyboard.press("Enter");
  await page.waitForURL(/\/w\/[^/]+\/CHE$/);
  const base = new URL(page.url()).pathname;

  // Create: the issue that will be worked on.
  await tabTo(page, "Write an issue");
  await page.keyboard.press("Enter");
  await waitFor(page, async () => (await focused(page)).name, "Title", "after opening the form, the keyboard is in the title");
  await page.keyboard.type("Split the payment form into steps");
  await page.keyboard.press("Tab");
  await page.keyboard.type("Customers abandon the form on phones.");
  await page.keyboard.press("Tab");
  await page.keyboard.type("Going back keeps every field");
  await page.keyboard.press("Enter");
  await page.keyboard.type("The payment tests still pass");
  await page.keyboard.press("Tab");
  assert.equal((await focused(page)).name, "Priority");
  await page.keyboard.type("h"); // High
  await tabTo(page, "Add it to Backlog");
  await page.keyboard.press("Enter");
  await page.waitForURL(`${BASE}${base}/CHE-1`);
  await waitFor(page, async () => (await focused(page)).name, "Split the payment form into steps", "after creating, the keyboard is on the new issue's heading");
  assert.equal(await field(page, "Status"), "Backlog");
  assert.equal(await field(page, "Priority"), "High");

  // Create: a second issue for the first to wait on. Enter in the title is enough.
  await tabTo(page, "Write an issue", { back: true });
  await page.keyboard.press("Enter");
  await waitFor(page, async () => (await focused(page)).name, "Title", "the keyboard is in the title again");
  await page.keyboard.type("Rotate the payment provider keys");
  await page.keyboard.press("Enter");
  await page.waitForURL(`${BASE}${base}/CHE-2`);
  await waitFor(page, async () => (await focused(page)).name, "Rotate the payment provider keys", "the keyboard is on the second issue's heading");

  // Find the first issue again from the list: unfold Backlog, arrow down to it.
  await tabTo(page, /^Backlog\s*2 issues$/, { back: true });
  assert.equal(await page.evaluate(() => document.activeElement.getAttribute("aria-expanded")), "false", "Backlog starts folded");
  await page.keyboard.press("Enter");
  await page.keyboard.press("ArrowDown");
  await waitFor(page, async () => (await focused(page)).name, /^CHE-1(?!\d)/, "the arrow keys walk the rows");
  await page.keyboard.press("Enter");
  await page.waitForURL(`${BASE}${base}/CHE-1`);
  await waitFor(page, async () => (await focused(page)).name, "Split the payment form into steps", "opening a row moves the keyboard to the issue");

  // Move: Backlog to Ready to In progress. The button names each result.
  await tabTo(page, "Mark it Ready");
  await page.keyboard.press("Enter");
  await waitFor(page, () => field(page, "Status"), "Ready", "after Mark it Ready");
  await waitFor(page, async () => (await focused(page)).name, "Start it", "the keyboard stays on the next step");
  await page.keyboard.press("Enter");
  await waitFor(page, () => field(page, "Status"), "In progress", "after Start it");
  assert.match(await field(page, "Held by"), /^Keys /, "starting it makes it mine");
  await waitFor(page, () => rowState(page, "CHE-1"), "Started today", "the list row follows");

  // Block: it waits on CHE-2.
  await tabTo(page, "Change what blocks it", { back: true });
  await page.keyboard.press("Enter");
  await tabTo(page, "This issue waits on");
  await page.keyboard.type("che-2");
  await page.keyboard.press("Enter");
  await waitFor(page, () => field(page, "Blocked by"), "CHE-2, Rotate the payment provider keys", "after blocking");
  await waitFor(page, () => rowState(page, "CHE-1"), "Blocked by CHE-2", "the row says it is blocked");
  // Escape closes nothing here; it leaves the item for its row in the list.
  await page.keyboard.press("Escape");
  await waitFor(page, async () => (await focused(page)).name, /^CHE-1(?!\d)/, "Escape returns the keyboard to the row");
  await page.keyboard.press("Enter");
  await waitFor(page, async () => (await focused(page)).name, "Split the payment form into steps", "and Enter opens it again");

  // Tick a criterion with the space bar.
  await tabTo(page, "Going back keeps every field");
  await page.keyboard.press("Space");
  await waitFor(page, () => page.evaluate(() => String(document.activeElement.checked)), "true", "the criterion is ticked");

  // Unblock, then finish: In review, then Done.
  await tabTo(page, "Change what blocks it", { back: true });
  await page.keyboard.press("Enter");
  await tabTo(page, "Stop waiting on CHE-2");
  await page.keyboard.press("Enter");
  await waitFor(page, () => field(page, "Blocked by"), "Nothing", "after unblocking");
  await tabTo(page, "Move to In review");
  await page.keyboard.press("Enter");
  await waitFor(page, () => field(page, "Status"), "In review", "after Move to In review");
  await waitFor(page, async () => (await focused(page)).name, "Mark it Done", "the keyboard stays on the next step");
  const kept = page.waitForResponse((r) => r.request().method() === "PATCH" && r.request().postDataJSON()?.status === "done");
  await page.keyboard.press("Enter");
  await waitFor(page, () => field(page, "Status"), "Done", "after Mark it Done");
  await waitFor(page, () => sectionCount(page, "Done").then(String), "1", "Done now counts one issue");

  // It was saved, not only shown: once the last change has been answered,
  // a fresh load says the same.
  assert.equal((await kept).status(), 200);
  await page.reload();
  assert.equal(await field(page, "Status"), "Done");
  assert.equal(await field(page, "Blocked by"), "Nothing");
  const history = await page.evaluate(() => [...document.querySelectorAll(".entry .by b")].map((b) => b.textContent));
  assert.deepEqual(history, [
    "You marked it Done",
    "You moved it to In review",
    "You removed a blocker",
    "You marked a criterion met",
    "You marked it blocked",
    "You started it",
    "You marked it Ready",
    "You wrote this issue",
  ]);
  assert.deepEqual(errors, [], "the browser reported errors");
  await context.close();
});

// The pages before sign-in. The front page's way in, and the way to the
// page about accounts, are reached and used with keys alone.
test("the front page, the page about accounts and sign-in, from the keyboard", async () => {
  const { page, context, errors } = await newPage(browser);
  await page.goto(`${BASE}/`);
  // Every stop the Tab key makes on the page, in order.
  const stops = async () => {
    const total = await page.evaluate(() => [...document.querySelectorAll("a[href], button, input, textarea, select")].filter((el) => el.offsetParent).length);
    const seen = [];
    for (let k = 0; k < total; k++) {
      await page.keyboard.press("Tab");
      const f = await focused(page);
      assert.ok(f.visible, `the focus on “${f.name}” cannot be seen`);
      seen.push(`${f.tag}: ${f.name}`);
    }
    return seen;
  };
  assert.deepEqual(await stops(), ["a: Sign in", "a: Sign in", "a: How to get an account", "a: Sign in", "a: Get an account"], "the front page's stops, in the order they are read");

  // To the page about accounts, with keys.
  await page.goto(`${BASE}/`);
  await tabTo(page, "How to get an account");
  await page.keyboard.press("Enter");
  await page.waitForURL(`${BASE}/register`);
  assert.equal(await page.title(), "Get an account · Zentik");
  assert.deepEqual(await stops(), ["a: Zentik", "a: Sign in", "a: What Zentik is"], "the stops of the page about accounts");

  // And from there to sign-in, where the first stop is the way in.
  await page.goto(`${BASE}/register`);
  await tabTo(page, "Sign in");
  await page.keyboard.press("Enter");
  await page.waitForURL(`${BASE}/sign-in`);
  await page.keyboard.press("Tab");
  assert.equal((await focused(page)).name, "Your name", "the first stop on sign-in is the way in");
  assert.deepEqual(errors, []);
  await context.close();
});

// Nobody can register: the page about accounts takes nothing in and sends
// nothing anywhere, and no other page before sign-in offers a way to.
test("the page about accounts takes nothing in", async () => {
  const { page, context } = await newPage(browser);
  const asked = [];
  page.on("request", (r) => {
    if (r.method() !== "GET") asked.push(`${r.method()} ${new URL(r.url()).pathname}`);
  });
  const got = await page.goto(`${BASE}/register`);
  assert.equal(got.status(), 200);
  assert.equal(await page.locator("form, input, textarea, select, button").count(), 0, "there is something to fill in or press");
  assert.deepEqual(await page.locator("a").evaluateAll((as) => as.map((a) => a.getAttribute("href")).sort()), ["/", "/", "/sign-in"], "its links lead only to the front page and to sign-in");
  assert.deepEqual(await context.cookies(), [], "it sets no cookie");
  await page.goto(`${BASE}/`);
  assert.equal(await page.locator("form, input, textarea, select, button").count(), 0, "the front page has something to fill in or press");
  // Sign-in has its own one field and one button, and no way to sign up.
  await page.goto(`${BASE}/sign-in`);
  assert.deepEqual(await page.locator("a").evaluateAll((as) => as.map((a) => a.getAttribute("href")).sort()), ["/", "/register"], "sign-in links somewhere new");
  assert.equal(await page.locator("form").count(), 1, "sign-in has more than its own form");
  assert.deepEqual(await page.locator("input:not([type=hidden]), textarea, select, button").evaluateAll((els) => els.map((el) => el.id || el.textContent.trim())), ["name", "Sign in"]);
  assert.deepEqual(asked, [], "something was sent");
  // An address that would be a sign-up form, if there were one.
  for (const path of ["/sign-up", "/signup", "/register/start", "/api/register"]) {
    const res = await page.request.post(`${BASE}${path}`, { data: { email: "someone@example.test" }, failOnStatusCode: false, maxRedirects: 0 });
    assert.ok(res.status() === 404 || res.status() === 405, `POST ${path} answered ${res.status()}`);
  }
  await context.close();
});

// A session can end while its cookie is still in the browser. "What Zentik
// is" must then show what Zentik is, not lead back to where it was pressed.
test("with a session that has ended, the front page is still the front page", async () => {
  const { page, context } = await newPage(browser);
  const { hostname } = new URL(BASE);
  await context.addCookies([{ name: "zentik_session", value: "no-longer-good", domain: hostname, path: "/" }]);
  for (const from of ["/sign-in", "/register"]) {
    await page.goto(`${BASE}${from}`);
    await tabTo(page, "What Zentik is");
    await page.keyboard.press("Enter");
    await page.getByRole("heading", { level: 1, name: "Agents do the routine work. People decide what changes." }).waitFor();
    assert.equal(page.url(), `${BASE}/`);
  }
  await context.close();
});

// The web app is started once more, against a stand-in for the tracker that
// counts what it is asked.
test("an agent's login is told so on the front page, and no page before sign-in leads round in a circle", async () => {
  const owner = await newPage(browser);
  const team = await freshTeamAs(owner.page, unique("Owner"));
  const robot = unique("Robot");
  addMember(team, "agent", robot, `dev:${robot.toLowerCase().replace(/ /g, "-")}`);
  await owner.context.close();

  const { page, context } = await newPage(browser);
  const told = async (from) => {
    await page.getByRole("heading", { level: 1, name: "Agents do the routine work. People decide what changes." }).waitFor();
    assert.equal(page.url(), `${BASE}/`, `from ${from}`);
    assert.match(await page.locator('main [role="alert"]').textContent(), /^That login belongs to an agent\./);
    assert.equal(await page.title(), "Not signed in · Zentik");
  };
  await page.goto(`${BASE}/sign-in`);
  await tabTo(page, "Your name");
  await page.keyboard.type(robot);
  await page.keyboard.press("Enter");
  await told("signing in");
  for (const from of ["/register", "/sign-in", "/sign-in?refused=agent"]) {
    await page.goto(`${BASE}${from}`);
    await tabTo(page, "What Zentik is");
    await page.keyboard.press("Enter");
    await told(from);
  }
  // A project is not shown to it either.
  await page.goto(`${BASE}${team.base}`);
  await page.waitForURL(`${BASE}/sign-in?refused=agent`);
  await context.close();
});

test("for someone with no session, the front page and the page about accounts ask the tracker nothing", async () => {
  const asked = [];
  const stand = createServer((req, res) => {
    asked.push(req.url);
    res.writeHead(401, { "Content-Type": "application/json" }).end(`{"error":{"code":"unauthenticated","message":"no"}}`);
  });
  stand.listen(0, "127.0.0.1");
  await once(stand, "listening");
  const free = createServer().listen(0, "127.0.0.1");
  await once(free, "listening");
  const port = free.address().port;
  free.close();
  await once(free, "close");
  const web = spawn(process.execPath, ["node_modules/next/dist/bin/next", "start", "-H", "127.0.0.1", "-p", String(port)], {
    env: { ...process.env, ZENTIK_TRACKER_URL: `http://127.0.0.1:${stand.address().port}` },
    stdio: "ignore",
  });
  try {
    const at = `http://127.0.0.1:${port}`;
    const up = async () => (await fetch(`${at}/healthz`).catch(() => null))?.status === 200;
    for (let k = 0; k < 100 && !(await up()); k++) await new Promise((r) => setTimeout(r, 100));
    for (const path of ["/", "/register"]) assert.equal((await fetch(`${at}${path}`)).status, 200, path);
    assert.deepEqual(asked, [], "the tracker was asked");
    // The stand-in does count: with a session, the front door asks it.
    assert.equal((await fetch(`${at}/`, { headers: { Cookie: "zentik_session=made-up" } })).status, 200);
    assert.equal(asked.length, 1, "the stand-in was not asked, so the check above proves nothing");
  } finally {
    web.kill();
    stand.close();
  }
});

test("on a phone: every control on the pages before sign-in is 44 px or more", async () => {
  const { page, context } = await newPage(browser, { width: 390, height: 844 });
  for (const path of ["/", "/sign-in", "/register"]) {
    await page.goto(`${BASE}${path}`);
    const small = await page.evaluate(() =>
      [...document.querySelectorAll("a, button, input")]
        .filter((el) => el.offsetParent)
        .map((el) => ({ what: el.textContent.trim().slice(0, 40) || el.id, h: Math.round(el.getBoundingClientRect().height) }))
        .filter((x) => x.h < 44),
    );
    assert.deepEqual(small, [], `${path} has a target under 44 px`);
  }
  await context.close();
});

test("a change shows within 100 ms of the key press", async () => {
  const { page, context } = await newPage(browser);
  await page.goto(`${BASE}/sign-in`);
  await tabTo(page, "Your name");
  await page.keyboard.type(unique("Fast"));
  await page.keyboard.press("Enter");
  await page.waitForURL(/\/start/);
  await tabTo(page, "Team name");
  await page.keyboard.type(unique("Fast team"));
  await page.keyboard.press("Tab");
  await page.keyboard.type("Speed");
  await page.keyboard.press("Enter");
  await page.waitForURL(/\/w\/[^/]+\/SPE$/);
  await tabTo(page, "Write an issue");
  await page.keyboard.press("Enter");
  await waitFor(page, async () => (await focused(page)).name, "Title", "the keyboard is in the title");
  await page.keyboard.type("Measure me");
  await page.keyboard.press("Enter");
  await page.waitForURL(/SPE-1$/);
  await waitFor(page, async () => (await focused(page)).name, "Measure me", "the keyboard is on the new issue's heading");
  await tabTo(page, "Mark it Ready");

  // Time from the key going down to the status line reading Ready, as the
  // page itself sees it.
  await page.evaluate(() => {
    window.__took = new Promise((resolve, reject) => {
      let down = 0;
      addEventListener("keydown", (e) => e.key === "Enter" && (down = performance.now()), { capture: true, once: true });
      const status = () => [...document.querySelectorAll(".block:not(.past) > .ln")].find((ln) => ln.querySelector(".lb")?.textContent === "Status")?.querySelector(".val")?.textContent;
      const seen = new MutationObserver(() => {
        if (status() !== "Ready") return;
        seen.disconnect();
        requestAnimationFrame(() => resolve(performance.now() - down));
      });
      seen.observe(document.querySelector(".detail"), { subtree: true, childList: true, characterData: true });
      setTimeout(() => reject(new Error(`the status line still reads “${status()}” after 5 s`)), 5000);
    });
    window.__took.catch(() => {});
  });
  await page.keyboard.press("Enter");
  const took = await page.evaluate(() => window.__took);
  console.log(`status change painted ${took.toFixed(1)} ms after the key press`);
  assert.ok(took < 100, `the change took ${took.toFixed(1)} ms to show`);
  await context.close();
});

test("on a phone: one pane at a time, and the back button returns to the row", async () => {
  const { page, context, errors } = await newPage(browser, { width: 390, height: 844 });
  await page.goto(`${BASE}/sign-in`);
  await tabTo(page, "Your name");
  await page.keyboard.type(unique("Phone"));
  await page.keyboard.press("Enter");
  await page.waitForURL(/\/start/);
  await tabTo(page, "Team name");
  await page.keyboard.type(unique("Phone team"));
  await page.keyboard.press("Tab");
  await page.keyboard.type("Pocket");
  await page.keyboard.press("Enter");
  await page.waitForURL(/\/w\/[^/]+\/POC$/);

  const shows = (selector) => page.evaluate((s) => !!document.querySelector(s)?.offsetParent, selector);
  assert.equal(await shows(".list"), true, "the list is the first pane");
  assert.equal(await shows(".detail"), false, "the open item is not shown beside it");

  await tabTo(page, "Write an issue");
  await page.keyboard.press("Enter");
  await waitFor(page, async () => (await focused(page)).name, "Title", "the keyboard is in the title");
  assert.equal(await shows(".list"), false, "the form replaces the list");
  await page.keyboard.type("Read me on a phone");
  await page.keyboard.press("Enter");
  await page.waitForURL(/POC-1$/);
  await waitFor(page, async () => (await focused(page)).name, "Read me on a phone", "the keyboard is on the new issue's heading");
  assert.equal(await shows(".detail"), true);

  await tabTo(page, "Back to the list", { back: true });
  await page.keyboard.press("Enter");
  await page.waitForURL(/\/POC$/);
  await waitFor(page, () => shows(".list").then(String), "true", "back shows the list again");
  // Backlog is folded, so the issue's row is not there to return to; the
  // keyboard lands on the first thing in the list instead.
  await waitFor(page, async () => (await focused(page)).name, /^In review/, "the keyboard lands in the list");
  assert.deepEqual(errors, []);
  await context.close();
});

// Phase 2: the approval inbox from the keyboard. The team, its issues and
// what the agents did are set up by script; every decision below is a key
// press, and the checks only read the page.

// How long after a key goes down the page shows `done()` to be true.
async function timeKey(page, key, done, arg) {
  await page.evaluate(
    ([key, done, arg]) => {
      window.__took = new Promise((resolve, reject) => {
        let down = 0;
        addEventListener("keydown", (e) => e.key === key && (down = performance.now()), { capture: true, once: true });
        const check = new Function("arg", `return (${done})(arg)`);
        const seen = new MutationObserver(() => {
          if (!down || !check(arg)) return;
          seen.disconnect();
          requestAnimationFrame(() => resolve(performance.now() - down));
        });
        seen.observe(document.querySelector(".detail"), { subtree: true, childList: true, characterData: true, attributes: true });
        setTimeout(() => reject(new Error("nothing showed within 5 s")), 5000);
      });
      window.__took.catch(() => {});
    },
    [key, done.toString(), arg],
  );
  await page.keyboard.press(key);
  return page.evaluate(() => window.__took);
}

async function inboxTeam(page) {
  const team = await freshTeamAs(page, unique("Lead"));
  const narrow = page.viewportSize().width < 760;
  const back = async () => narrow && (await page.getByRole("button", { name: "Back to the list" }).click());
  const first = await writeIssue(page, "Retry failed webhooks with backoff", { priority: "High", ready: true });
  await back();
  const second = await writeIssue(page, "Log the reason for each refund", { priority: "Medium", ready: true });
  await back();
  const planner = await startAgent(team, "planner");
  const builder = await startAgent(team, "builder-1");
  const raise = await planner.ok("propose_change", { kind: "update", issue: first, priority: "urgent", reason: "Three open issues are blocked by this one." });
  const lower = await planner.ok("propose_change", { kind: "update", issue: second, priority: "low", reason: "Nobody asked for it." });
  await builder.ok("claim_issue", { issue: second });
  await builder.ok("ask_person", { issue: second, question: "Can customers see this reason?" });
  return { team, first, second, planner, builder, raise: raise.change_id, lower: lower.change_id, stop: () => (planner.stop(), builder.stop()) };
}

test("approve, reject with a note, answer and take back with the keyboard alone", async () => {
  const { page, context, errors } = await newPage(browser);
  const t = await inboxTeam(page);
  try {
    await page.goto(`${BASE}${t.team.base}`);
    assert.equal(await text(page, ".needs"), "Needs you3 items");

    // Nothing is open: the open pane says what waits and leads to the first.
    assert.equal(await text(page, "#pane-head"), "3 items need you");
    await tabTo(page, "Open planner\u2019s change");
    await page.keyboard.press("Enter");
    await waitFor(page, async () => (await focused(page)).name, `planner wants to raise the priority of ${t.first}`, "the button leads to the first waiting change");
    await page.goto(`${BASE}${t.team.base}`);

    // Open the first waiting change. Arrow keys walk the queue like any rows.
    await tabTo(page, new RegExp(`planner wants to change ${t.first}`));
    await page.keyboard.press("ArrowDown");
    assert.match((await focused(page)).name, new RegExp(`planner wants to change ${t.second}`));
    await page.keyboard.press("ArrowUp");
    await page.keyboard.press("Enter");
    await waitFor(page, async () => (await focused(page)).name, `planner wants to raise the priority of ${t.first}`, "the keyboard is on the change's heading");
    assert.deepEqual(
      await page.evaluate(() => [...document.querySelectorAll(".detail .block .ln")].map((ln) => ln.textContent.replace(/\s+/g, " ").trim())),
      ["\u2212PriorityOld value: High", "+PriorityProposed value: Urgent", "planner\u2019s reason, not checked\u201cThree open issues are blocked by this one.\u201d"],
      "the change is shown as the stored old and new values, with the reason marked as unchecked",
    );
    assert.equal(await rowState(page, t.first), "Change waiting");

    // There is one decision to make here, and no way to make several.
    assert.equal(await page.getByRole("button", { name: /approve/i }).count(), 0, "no button is a bare Approve, and none approves all");

    // Approve. Something shows within 100 ms; the result is the server's.
    await tabTo(page, "Raise to Urgent");
    const took = await timeKey(page, "Enter", () => /Sending your decision|Applied\./.test(document.querySelector(".detail").textContent));
    console.log(`the decision showed as sent ${took.toFixed(1)} ms after the key press`);
    assert.ok(took < 100, `the decision took ${took.toFixed(1)} ms to show`);
    await waitFor(page, async () => (await focused(page)).name, new RegExp(`^Applied\\. ${t.first} is now Urgent`), "the keyboard is on the result");
    await waitFor(page, () => rowState(page, t.first), "Open to agents", "the row lost its chip");
    // The chip goes at once; the row's values come with the list, read again.
    await waitFor(page, () => text(page, `[data-key="${t.first}"] .p`), "Urgent", "the row shows the new priority");

    // The next item is one Tab away: the other change. Reject it.
    await page.keyboard.press("Tab");
    assert.equal((await focused(page)).name, "Next: planner\u2019s change");
    await page.keyboard.press("Enter");
    await waitFor(page, async () => (await focused(page)).name, `planner wants to lower the priority of ${t.second}`, "the keyboard is on the next change");
    await tabTo(page, "Reject with a note");
    await page.keyboard.press("Enter");
    await waitFor(page, async () => (await focused(page)).name, "What should planner do instead?", "the keyboard is in the note");
    await page.keyboard.press("Enter"); // a new line, not a send
    await tabTo(page, "Reject and send");
    await page.keyboard.press("Enter");
    await waitFor(page, () => text(page, "#note-err"), "Write a note first, so planner knows what to do instead.", "an empty note is refused, with the reason");
    assert.equal((await focused(page)).name, "What should planner do instead?", "the keyboard is back in the note");
    assert.equal((await t.planner.ok("check_change", { change_id: t.lower })).status, "waiting", "a rejection without a note did not count");
    await page.keyboard.type("Leave it until the audit is done.");
    await tabTo(page, "Reject and send");
    await page.keyboard.press("Enter");
    await waitFor(page, async () => (await focused(page)).name, new RegExp(`^Rejected\\. ${t.second} stays as it was`), "the keyboard is on the result");
    const told = await t.planner.ok("check_change", { change_id: t.lower });
    assert.equal(told.status, "rejected");
    assert.equal(told.note, "Leave it until the audit is done.", "the agent reads the note");

    // Next: the question. Answer it.
    await page.keyboard.press("Tab");
    assert.equal((await focused(page)).name, "Next: builder-1\u2019s question");
    await page.keyboard.press("Enter");
    await waitFor(page, async () => (await focused(page)).name, "Log the reason for each refund", "the keyboard is on the issue's heading");
    assert.equal(await field(page, "Status"), "In progress, paused");
    assert.equal(await field(page, "Held by"), "builder-1, agent");
    await tabTo(page, "Your answer");
    await page.keyboard.type("No. Only support staff see it.");
    await tabTo(page, "Answer");
    const answered = await timeKey(page, "Enter", () => !document.querySelector(".detail .ask"));
    assert.ok(answered < 100, `the answer took ${answered.toFixed(1)} ms to show`);
    await waitFor(page, async () => (await focused(page)).name, /^Answered\./, "the keyboard is on the result");
    await waitFor(page, () => text(page, ".needs"), "Nothing needs you", "nothing is left waiting");
    assert.match((await t.builder.ok("get_issue", { issue: t.second })).said.at(-1).text, /Only support staff/, "the agent reads the answer");

    // Take it back: the agent's claim ends at once.
    await tabTo(page, "Take it back");
    const taken = await timeKey(page, "Enter", () => ![...document.querySelectorAll(".detail button")].some((b) => b.textContent === "Take it back"));
    assert.ok(taken < 100, `taking it back took ${taken.toFixed(1)} ms to show`);
    await waitFor(page, () => field(page, "Held by"), "Nobody, open to agents", "nobody holds it");
    await waitFor(page, () => field(page, "Status"), "Ready", "it is Ready again");
    await waitFor(page, async () => (await t.builder.call("add_comment", { issue: t.second, text: "Still here?" })).refused, true, "the agent can no longer write to it");
    assert.deepEqual(errors.filter((e) => !/422/.test(e)), [], "the browser reported errors");
  } finally {
    t.stop();
  }
  await context.close();
});

test("on a phone: every control of the inbox is 44 px or more", async () => {
  const { page, context } = await newPage(browser, { width: 390, height: 844 });
  const t = await inboxTeam(page);
  try {
    await page.goto(`${BASE}${t.team.base}`);
    const small = () =>
      page.evaluate(() =>
        [...document.querySelectorAll(".qr, .detail button, .detail a, .detail textarea, .detail input")]
          .filter((el) => el.offsetParent)
          .map((el) => ({ what: el.textContent.trim().slice(0, 40) || el.id, h: Math.round(el.getBoundingClientRect().height) }))
          .filter((x) => x.h < 44),
      );
    assert.deepEqual(await small(), [], "the queue has a target under 44 px");
    await tabTo(page, new RegExp(`planner wants to change ${t.first}`));
    await page.keyboard.press("Enter");
    await waitFor(page, async () => (await focused(page)).name, `planner wants to raise the priority of ${t.first}`, "the change replaces the list");
    assert.deepEqual(await small(), [], "a waiting change has a target under 44 px");
    await tabTo(page, "Reject with a note");
    await page.keyboard.press("Enter");
    await waitFor(page, async () => (await focused(page)).name, "What should planner do instead?", "the keyboard is in the note");
    assert.deepEqual(await small(), [], "the rejection form has a target under 44 px");
    await tabTo(page, "Go back");
    await page.keyboard.press("Enter");
    await tabTo(page, "Raise to Urgent");
    await page.keyboard.press("Enter");
    await waitFor(page, async () => (await focused(page)).name, /^Applied\./, "the keyboard is on the result");
    assert.deepEqual(await small(), [], "the result has a target under 44 px");

    // The question's issue page, with its answer form and Take it back.
    await page.goto(`${BASE}${t.team.base}/${t.second}`);
    await page.locator(".ask").waitFor();
    assert.deepEqual(await small(), [], "an issue with a question has a target under 44 px");
  } finally {
    t.stop();
  }
  await context.close();
});

test("change project, add somebody, change their access and end it with the keyboard alone", async () => {
  const { page, context, errors } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Olive Owner"));
  const press = (key) => page.keyboard.press(key);

  // Another project, through the switcher.
  await page.goto(BASE + team.base);
  await tabTo(page, /^Checkout, change project/);
  await press("Enter");
  await tabTo(page, "Add a project");
  await press("Escape");
  assert.match((await focused(page)).name, /^Checkout, change project/, "Escape closes the switcher and stays on it");
  await press("Tab");
  assert.notEqual((await focused(page)).name, "CheckoutCHE", "a closed switcher keeps its links from the keyboard");
  await press("Shift+Tab");
  await press("Enter");
  await tabTo(page, "Add a project");
  await press("Enter");
  await page.waitForURL(/\/start\?workspace=/);
  await tabTo(page, "Project name");
  await page.keyboard.type("Payroll");
  await tabTo(page, "Create the project");
  await press("Enter");
  await page.waitForURL(/\/PAY$/);
  await tabTo(page, /^Payroll, change project/);
  await press("Enter");
  await tabTo(page, "CheckoutCHE");
  await press("Enter");
  await page.waitForURL(/\/CHE$/);

  // Add somebody. An error puts the keyboard on what has to be put right.
  await tabTo(page, "People");
  await press("Enter");
  await page.waitForURL(/\/people/);
  await tabTo(page, "Add somebody");
  await press("Enter");
  await waitFor(page, async () => (await focused(page)).name, "Name", "the keyboard is in the first field");
  const cam = unique("Cam Lee");
  await page.keyboard.type(cam);
  await press("Enter");
  await waitFor(page, async () => (await focused(page)).name, "Sign-in identifier", "the keyboard is on the missing field");
  await page.keyboard.type(`dev:${cam.toLowerCase().replace(/ /g, "-")}`);
  await tabTo(page, /^Viewer/);
  await press("ArrowDown"); // Member
  await tabTo(page, /^Every project, and/);
  await press("ArrowDown"); // Only the ones chosen
  await tabTo(page, /^Checkout CHE/);
  await press("Space");
  await tabTo(page, "Add them as a member");
  await press("Enter");
  await waitFor(page, async () => (await focused(page)).name, cam, "the keyboard is on the person added");
  assert.equal(await field(page, "Role"), "Member");
  assert.equal(await field(page, "Projects"), "Checkout");

  // Change it, and hear the result.
  await tabTo(page, /^Change role/);
  await press("Enter");
  await tabTo(page, /^Member/);
  await press("ArrowDown"); // Approver
  await tabTo(page, "Change their access");
  await press("Enter");
  await waitFor(page, async () => (await focused(page)).name, new RegExp(`^${cam}.s access is changed`), "the keyboard is on the result");
  assert.equal(await field(page, "Role"), "Approver");

  // End it. The first press asks; going back changes nothing.
  await tabTo(page, "End access");
  await press("Enter");
  await tabTo(page, "Go back");
  await press("Enter");
  await waitFor(page, async () => (await focused(page)).name, "End access", "the keyboard is back on the button");
  await press("Enter");
  await tabTo(page, "End access");
  await press("Enter");
  await waitFor(page, async () => (await focused(page)).name, new RegExp(`^${cam}.s access has ended`), "the keyboard is on the result");
  // Escape goes to the list, on their row; the arrows walk it.
  await press("Escape");
  await waitFor(page, async () => (await focused(page)).name, new RegExp(`${cam}Approver$`), "the keyboard is on their row");
  await press("Home");
  assert.match((await focused(page)).name, /\(you\)/);
  assert.deepEqual(errors, []);
  await context.close();
});

test("on a phone: every control of the People page and the switcher is 44 px or more", async () => {
  const { page, context } = await newPage(browser, { width: 390, height: 844 });
  const team = await freshTeamAs(page, unique("Olive Owner"));
  const small = () =>
    page.evaluate(() =>
      [...document.querySelectorAll(".hd a, .hd button, .row, .choice, .detail button, .detail a, .detail input:not([type=radio], [type=checkbox])")]
        .filter((el) => el.offsetParent)
        .map((el) => ({ what: el.textContent.trim().slice(0, 40) || el.id, h: Math.round(el.getBoundingClientRect().height) }))
        .filter((x) => x.h < 44),
    );
  await page.goto(BASE + team.base);
  await page.getByRole("button", { name: /^Checkout/ }).click();
  assert.deepEqual(await small(), [], "the switcher has a target under 44 px");
  await page.goto(`${BASE}/w/${team.slug}/people`);
  assert.deepEqual(await small(), [], "the people have a target under 44 px");
  await page.locator(".pr").first().click();
  await page.getByRole("button", { name: /^Change role/ }).click();
  assert.deepEqual(await small(), [], "one person has a target under 44 px");
  await page.goto(`${BASE}/w/${team.slug}/people/new`);
  await page.getByRole("radio", { name: "Only the ones chosen here" }).check();
  assert.deepEqual(await small(), [], "adding somebody has a target under 44 px");
  await context.close();
});

// A page answers presses a moment before the router watches the address. A
// press in that moment used to change the address and show nothing.
test("a press at the first moment a page answers one is not lost", async () => {
  const { page, context } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Olive Owner"));
  await (await context.newCDPSession(page)).send("Emulation.setCPUThrottlingRate", { rate: 6 });
  await page.addInitScript(() => {
    const press = () => {
      const link = document.querySelector('.hd a[href$="/people/new"]');
      if (link && Object.keys(link).some((k) => k.startsWith("__reactProps"))) return link.click();
      const soon = new MessageChannel();
      soon.port1.onmessage = press;
      soon.port2.postMessage(0);
    };
    if (window.location.pathname.endsWith("/people")) press();
  });
  for (let k = 0; k < 8; k++) {
    await page.goto(`${BASE}/w/${team.slug}/people`);
    await waitFor(page, async () => (await focused(page)).name, "Name", `try ${k + 1}: the form is there and the keyboard is in it`);
  }
  await context.close();
});
