// The open pane when nothing is open and something waits on a person: who
// can act on it, which project it is about, and where the keyboard goes
// when what waits comes, changes and goes while somebody is looking. CI runs
// this in Firefox and WebKit too. On a phone the list is shown alone, which
// a11y.spec.mjs holds.

import assert from "node:assert/strict";
import { after, before, test } from "node:test";

import { BASE, addMember, freshTeamAs, launch, newPage, startAgent, unique, violations, writeIssue } from "./helpers.mjs";

let browser;
before(async () => (browser = await launch()));
after(async () => browser?.close());

const DESK = { width: 1440, height: 1000 };
const TABLET = { width: 834, height: 1112 };
const head = (page) => page.locator("#pane-head").innerText();
const say = (page) => page.locator(".detail .sub").first().innerText();
const held = (page) => page.evaluate(() => document.activeElement.id || document.activeElement.textContent.trim());
// What a person elsewhere does, with this person's session.
const elsewhere = (page, path, body) =>
  page.evaluate(async ([path, body]) => (await fetch(path, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(body) })).status, [path, body]);
// The screen reads the server again, as it does every 30 seconds and when
// its tab is looked at.
const refresh = (page) => page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
// Opens a page once the one before it has all it asked for. Firefox reports a
// font it was still fetching when the page was left, and newPage holds a
// test to no errors at all.
async function go(page, path) {
  await page.locator("#pane-head").waitFor();
  await page.evaluate(() => document.fonts.ready.then(() => {}));
  await page.goto(`${BASE}${path}`);
}
// The pane fits: nothing is cut off at the side, and its button is a target
// a finger can hit.
async function fits(page, what) {
  assert.deepEqual(await violations(page), [], what);
  const seen = await page.evaluate(() => {
    const [pane, button] = [document.querySelector(".detail"), document.querySelector(".detail .go")];
    return { sideways: document.documentElement.scrollWidth > innerWidth || pane.scrollWidth > pane.clientWidth, height: button.getBoundingClientRect().height };
  });
  assert.equal(seen.sideways, false, `${what}: something is cut off`);
  assert.ok(seen.height >= 44, `${what}: the button is ${seen.height}px high`);
}

test("the open pane leads to a question when a question is all that waits", async () => {
  for (const viewport of [DESK, TABLET]) {
    const { page, context, errors } = await newPage(browser, viewport);
    const team = await freshTeamAs(page, unique("Lead"));
    const issue = await writeIssue(page, "Log the reason for each refund", { priority: "Medium", ready: true });
    const builder = await startAgent(team, "builder-1");
    try {
      await builder.ok("claim_issue", { issue });
      await builder.ok("ask_person", { issue, question: "Can customers see this reason?" });
      await go(page, team.base);
      assert.equal(await head(page), "1 item needs you");
      assert.equal(await say(page), "A question waits until someone on the team answers it.");
      await fits(page, "a question waiting");
      await page.getByRole("button", { name: "Open builder-1\u2019s question" }).focus();
      await page.keyboard.press("Enter");
      await page.waitForURL(`${BASE}${team.base}/${issue}`);
      await page.getByLabel("Your answer").waitFor();
      await page.waitForFunction(() => document.activeElement.id === "pane-head");
      assert.equal(await head(page), "Log the reason for each refund");
      assert.deepEqual(errors, []);
    } finally {
      builder.stop();
      await context.close();
    }
  }
});

test("the open pane and the list say that something needs only somebody who can act on it", async () => {
  const { page, context } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Lead"));
  const issue = await writeIssue(page, "Retry failed webhooks with backoff", { priority: "High", ready: true });
  const asking = await writeIssue(page, "Log the reason for each refund", { priority: "Medium", ready: true });
  const planner = await startAgent(team, "planner");
  const builder = await startAgent(team, "builder-1");
  const heads = (of) => of.locator("h2.needs").evaluateAll((all) => all.map((h) => h.textContent.trim()));
  try {
    await planner.ok("propose_change", { kind: "update", issue, priority: "urgent", reason: "It blocks three others." });
    const bo = unique("Bo");
    addMember(team, "person", bo, `dev:${bo.toLowerCase().replace(/[^a-z0-9]+/g, "-")}`);
    const other = await newPage(browser);
    await other.page.goto(`${BASE}/sign-in`);
    await other.page.getByLabel("Your name").fill(bo);
    await other.page.getByRole("button", { name: "Sign in" }).click();
    await other.page.waitForURL(/\/w\//);
    const none = async (what) => {
      assert.deepEqual(await heads(other.page), ["Nothing needs you", "Waiting for an approver1 item"], what);
      assert.equal(await head(other.page), "No issue is open", what);
      assert.equal(await other.page.locator(".detail .go").count(), 0, `${what}: the pane offers nothing`);
      assert.equal(await other.page.getByText("Agents are carrying on").count(), 0, what);
      assert.deepEqual(await violations(other.page), [], what);
    };
    for (const viewport of [DESK, TABLET]) {
      await other.page.setViewportSize(viewport);
      await go(other.page, team.base);
      await none(`${viewport.width} wide`);
    }
    // The count is not amber, which would say that it needs them.
    assert.equal(await other.page.locator("#approver-head .count").evaluate((el) => getComputedStyle(el).backgroundColor), "rgba(0, 0, 0, 0)");
    // It can still be read, and offers them no decision.
    await other.page.getByRole("link", { name: `planner wants to change ${issue}` }).click();
    await other.page.getByText("An approver on this team decides this.").waitFor();
    assert.equal(await other.page.getByRole("button", { name: /Raise|Reject/ }).count(), 0);

    // A question is anyone's to answer, so it does need them. It is counted
    // alone, and opened first.
    await builder.ok("claim_issue", { issue: asking });
    await builder.ok("ask_person", { issue: asking, question: "Can customers see this reason?" });
    await go(other.page, team.base);
    assert.deepEqual(await heads(other.page), ["Needs you1 item", "Waiting for an approver1 item"]);
    assert.equal(await head(other.page), "1 item needs you");
    assert.equal(await say(other.page), "A question waits until someone on the team answers it.");
    await fits(other.page, "a question, for someone who may not decide changes");
    await other.page.getByRole("button", { name: "Open builder-1\u2019s question" }).click();
    await other.page.getByLabel("Your answer").fill("No. Only support staff see it.");
    await other.page.getByRole("button", { name: "Answer", exact: true }).click();
    await other.page.locator(".status-line", { hasText: "Answered." }).waitFor();
    // Nothing else is theirs, so the change is not offered as the next.
    assert.equal(await other.page.getByRole("button", { name: /^Next:/ }).count(), 0);
    await go(other.page, team.base);
    await none("after the answer");
    assert.deepEqual(other.errors, []);
    await other.context.close();

    // For the approver the same change is counted with what needs them.
    await go(page, team.base);
    assert.deepEqual(await heads(page), ["Needs you1 item"]);
    assert.equal(await head(page), "1 item needs you");
  } finally {
    planner.stop();
    builder.stop();
    await context.close();
  }
});

test("the open pane says when what waits is about another project", async () => {
  const { page, context, errors } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Lead"));
  const here = team.base.split("/")[3];
  assert.equal(await elsewhere(page, `/api/t/workspaces/${team.slug}/projects`, { key: "BIL", name: "Billing" }), 201, "a second project");
  const planner = await startAgent(team, "planner");
  try {
    // Something waits in Billing, and this project is empty.
    await planner.ok("propose_change", { kind: "create", project: "BIL", title: "Round the tax once", reason: "It is rounded twice." });
    await go(page, team.base);
    assert.equal(await head(page), "1 item needs you");
    assert.match(await say(page), /^It is about another project in this workspace\. /);
    await fits(page, "a change about another project");
    // The same change, looked at from the project it is about.
    await go(page, `/w/${team.slug}/BIL`);
    assert.equal(await head(page), "1 item needs you");
    assert.match(await say(page), /^A change expires/);
    // One for each, seen from both, the second after a refresh.
    await planner.ok("propose_change", { kind: "create", project: here, title: "Write the first check", reason: "There is none." });
    await refresh(page);
    await page.getByRole("heading", { level: 2, name: "2 items need you" }).waitFor();
    assert.match(await say(page), /^1 of them is about another project in this workspace\. /);
    await go(page, team.base);
    assert.match(await say(page), /^1 of them is about another project in this workspace\. /);
    assert.deepEqual(errors, []);
  } finally {
    planner.stop();
    await context.close();
  }
});

// The first issue of a project may be one an agent proposed. The pane leads
// to it before it offers a blank form.
test("the open pane keeps the keyboard while what waits comes and goes", async () => {
  for (const viewport of [DESK, TABLET]) {
    const { page, context, errors } = await newPage(browser, viewport);
    const team = await freshTeamAs(page, unique("Lead"));
    const planner = await startAgent(team, "planner");
    const propose = (title) => planner.ok("propose_change", { kind: "create", project: team.base.split("/")[3], title, reason: "There is none." });
    const reject = async (made) => assert.equal(await elsewhere(page, `/api/a/${team.slug}/proposals/${made.change_id}/reject`, { note: "Not yet." }), 200, "a decision made elsewhere");
    try {
      assert.equal(await head(page), "No issues yet");
      const first = await propose("Write the first check");
      await go(page, team.base);
      assert.equal(await head(page), "1 item needs you");
      await fits(page, "an empty project with a change waiting");
      const button = page.getByRole("button", { name: "Open planner\u2019s new issue" });
      await button.focus();

      // Another comes, and the first goes: the number follows, and the
      // keyboard stays on the button, which now opens the other.
      const second = await propose("Write the second check");
      await refresh(page);
      await page.getByRole("heading", { level: 2, name: "2 items need you" }).waitFor();
      assert.equal(await held(page), "Open planner\u2019s new issue");
      await reject(first);
      await refresh(page);
      await page.getByRole("heading", { level: 2, name: "1 item needs you" }).waitFor();
      assert.equal(await held(page), "Open planner\u2019s new issue");

      // The last goes: the keyboard is on the pane's heading, which is what
      // a screen reader then reads, and not at the top of the page.
      await reject(second);
      await refresh(page);
      await page.getByRole("heading", { level: 2, name: "No issues yet" }).waitFor();
      await page.waitForFunction(() => document.activeElement !== document.body);
      assert.equal(await held(page), "pane-head");
      assert.deepEqual(errors, []);
    } finally {
      planner.stop();
      await context.close();
    }
  }
});

test("the open pane shows what its button opens within 100 ms", async () => {
  const { page, context } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Lead"));
  const planner = await startAgent(team, "planner");
  try {
    await planner.ok("propose_change", { kind: "create", project: team.base.split("/")[3], title: "Write the first check", reason: "There is none." });
    await go(page, team.base);
    await page.getByRole("button", { name: "Open planner\u2019s new issue" }).focus();
    await page.evaluate(() => {
      window.__took = new Promise((resolve, reject) => {
        let down = 0;
        addEventListener("keydown", (e) => e.key === "Enter" && (down = performance.now()), { capture: true, once: true });
        const seen = new MutationObserver(() => {
          if (!document.getElementById("pane-head")?.textContent.startsWith("planner wants to add an issue")) return;
          seen.disconnect();
          requestAnimationFrame(() => resolve(performance.now() - down));
        });
        seen.observe(document.body, { subtree: true, childList: true, characterData: true });
        setTimeout(() => reject(new Error("the change was not shown in 5 s")), 5000);
      });
      window.__took.catch(() => {});
    });
    await page.keyboard.press("Enter");
    const took = await page.evaluate(() => window.__took);
    console.log(`what waits was shown ${took.toFixed(1)} ms after the key press`);
    assert.ok(took < 100, `it took ${took.toFixed(1)} ms to show`);
  } finally {
    planner.stop();
    await context.close();
  }
});
