// Gate, phase 1: a person can create, move, block and finish an issue using
// only the keyboard.
//
// Every action below is a key press. Nothing is clicked and no field is
// filled by script. The checks read the page; they never act on it.

import assert from "node:assert/strict";
import { after, before, test } from "node:test";

import { BASE, launch, newPage, unique } from "./helpers.mjs";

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
  await page.keyboard.press("Enter");
  await waitFor(page, () => field(page, "Status"), "Done", "after Mark it Done");
  await waitFor(page, () => sectionCount(page, "Done").then(String), "1", "Done now counts one issue");

  // It was saved, not only shown: once the last change has been answered,
  // a fresh load says the same.
  await page.waitForLoadState("networkidle");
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
