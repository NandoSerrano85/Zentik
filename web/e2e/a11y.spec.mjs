// Gate, phase 1: an automated accessibility check finds no violations.
//
// The design names three screens: the list of work, the issue page and the
// approval inbox. All three are checked here at three widths, in every
// state they have, and so is every other screen the app has. The inbox
// states are made by real agents working through the MCP server.

import assert from "node:assert/strict";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, before, test } from "node:test";

import { BASE, addMember, deliver, freshTeam, freshTeamAs, launch, linkRepository, newPage, startAgent, unique, violations, writeIssue } from "./helpers.mjs";

let browser;
before(async () => (browser = await launch()));
after(async () => browser?.close());

const clean = async (page, what) => assert.deepEqual(await violations(page), [], `${what} has accessibility violations`);

test("sign in and first run", async () => {
  const { page, context } = await newPage(browser);
  await page.goto(`${BASE}/sign-in`);
  await clean(page, "sign in");
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.locator(".err").first().waitFor();
  await clean(page, "sign in, with its error");

  await page.getByLabel("Your name").fill(unique("Axe"));
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForURL(/\/start/);
  await page.getByRole("heading", { level: 1, name: "Set up your team" }).waitFor();
  await clean(page, "first run");
  assert.equal(await page.title(), "Set up · Zentik");
  await page.getByRole("button", { name: "Create the workspace" }).click();
  await page.locator(".err").first().waitFor();
  await clean(page, "first run, with its error");

  await page.goto(`${BASE}/w/no-such-team/CHK`);
  await clean(page, "not found");
  await context.close();
});

// The pages a person sees before they are signed in. Nobody is signed in
// here, so the front door shows what Zentik is.
for (const [size, viewport] of [["desktop", { width: 1440, height: 1000 }], ["tablet", { width: 834, height: 1112 }], ["phone", { width: 390, height: 844 }], ["narrowest", { width: 320, height: 640 }]]) {
  test(`the front page, sign in and get an account, ${size}`, async () => {
    const { page, context, errors } = await newPage(browser, viewport);
    for (const [path, what, heading] of [
      ["/", "the front page", "Agents do the routine work. People decide what changes."],
      ["/sign-in", "sign in", "Sign in"],
      ["/register", "get an account", "Accounts are opened by hand for now"],
    ]) {
      await page.goto(`${BASE}${path}`);
      assert.equal(page.url(), `${BASE}${path}`, `${what} stays where it is`);
      assert.deepEqual(await page.getByRole("heading", { level: 1 }).allTextContents(), [heading], `${what} has one main heading`);
      assert.equal(await page.getByRole("main").count(), 1, `${what} has one main part`);
      await clean(page, what);
      // No text is cut off by the box it is in, and nothing is wider than
      // the screen.
      const cut = await page.evaluate(() =>
        [...document.querySelectorAll("body *")]
          .filter((el) => el.checkVisibility() && !el.closest(".sr") && getComputedStyle(el).overflowX !== "visible" && el.scrollWidth > el.clientWidth)
          .map((el) => el.textContent.trim().slice(0, 40)),
      );
      assert.deepEqual(cut, [], `${what} cuts text off`);
      const wide = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      assert.equal(wide, 0, `${what} scrolls sideways by ${wide} px`);
    }
    assert.deepEqual(errors, []);
    await context.close();
  });
}

// Some people enlarge the text and nothing else. A label must not run into
// the value beside it, and the change block must not grow past its box.
test("on the front page with text at twice the size, no label runs into its value", async () => {
  for (const width of [320, 390, 834, 1440]) {
    const { page, context } = await newPage(browser, { width, height: 900 });
    await page.goto(`${BASE}/`);
    const { lines, over, wide } = await page.evaluate(() => {
      const all = [...document.querySelectorAll("body, body *")];
      const sizes = all.map((el) => parseFloat(getComputedStyle(el).fontSize));
      all.forEach((el, k) => (el.style.fontSize = `${sizes[k] * 2}px`));
      const box = (el) => {
        const range = document.createRange();
        range.selectNodeContents([...el.childNodes].findLast((n) => n.nodeType === Node.TEXT_NODE));
        return range.getBoundingClientRect();
      };
      const lines = [...document.querySelectorAll(".block .ln")].filter((ln) => ln.querySelector(".lb"));
      const over = lines
        .filter((ln) => {
          const a = box(ln.querySelector(".lb"));
          const b = box(ln.querySelector(".val"));
          return a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
        })
        .map((ln) => ln.textContent);
      const block = document.querySelector(".block");
      return { lines: lines.length, over, wide: block.scrollWidth - block.clientWidth };
    });
    assert.ok(lines >= 2, "there are lines to look at");
    assert.deepEqual(over, [], `at ${width} px a label runs into its value`);
    assert.equal(wide, 0, `at ${width} px the change block is wider than its box`);
    await context.close();
  }
});

// In forced colours every fill is taken away. A button and an agent's mark
// are fills, so an edge has to be left.
test("in forced colours the main button and the agent mark can still be seen", async () => {
  const { page, context } = await newPage(browser);
  await page.emulateMedia({ forcedColors: "active" });
  await page.goto(`${BASE}/`);
  assert.ok(await page.evaluate(() => matchMedia("(forced-colors: active)").matches), "forced colours are on");
  for (const what of [".lead .go", ".mk.agent"]) {
    const edge = await page.locator(what).first().evaluate((el) => {
      const s = getComputedStyle(el);
      return { width: parseFloat(s.borderTopWidth), style: s.borderTopStyle, color: s.borderTopColor, ground: getComputedStyle(document.body).backgroundColor };
    });
    assert.ok(edge.width >= 1 && edge.style === "solid", `${what} has no edge`);
    assert.doesNotMatch(edge.color, /^rgba\(.*, 0\)$/, `${what} has an edge nobody can see`);
    assert.notEqual(edge.color, edge.ground, `${what} has an edge the colour of the page`);
  }
  await context.close();
});

for (const [size, viewport] of [["desktop", { width: 1440, height: 1000 }], ["tablet", { width: 834, height: 1112 }], ["phone", { width: 390, height: 844 }]]) {
  test(`the list and the issue page, ${size}`, async () => {
    const { page, context, errors } = await newPage(browser, viewport);
    const base = await freshTeam(page);
    await clean(page, "an empty project");

    await page.getByRole("link", { name: "Write an issue" }).click();
    await page.getByRole("button", { name: "Add it to Backlog" }).click();
    await page.locator(".err").first().waitFor();
    await clean(page, "write an issue, with its error");

    const back = async () => {
      if (size === "phone") await page.getByRole("button", { name: "Back to the list" }).click();
    };
    await page.getByRole("button", { name: "Go back" }).click();
    const blocker = await writeIssue(page, "Rotate the payment provider keys", { priority: "High", ready: true });
    await back();
    const key = await writeIssue(page, "Split the payment form into steps and keep every field a customer typed when they go back", {
      description: "Customers abandon the form on phones.\nShow address, delivery and payment one at a time.",
      criteria: "Each step works with a keyboard and a screen reader\nGoing back keeps every field",
      priority: "Urgent",
      ready: true,
    });

    // Give the issue a history: started, blocked, ticked, commented.
    await page.getByRole("button", { name: "Start it" }).click();
    await page.getByRole("button", { name: "Change what blocks it" }).click();
    await page.getByLabel("This issue waits on").fill(blocker);
    await page.getByRole("button", { name: `Mark it blocked by ${blocker}` }).click();
    await page.getByRole("button", { name: `Stop waiting on ${blocker}` }).waitFor();
    await clean(page, "the issue page, editing blockers");
    await page.getByLabel("This issue waits on").fill(key);
    await page.getByRole("button", { name: `Mark it blocked by ${key}` }).click();
    await page.locator(".err").first().waitFor();
    await clean(page, "the issue page, with a refused blocker");
    await page.getByRole("button", { name: "Go back" }).click();

    await page.getByLabel("Each step works with a keyboard and a screen reader").check();
    await page.getByLabel("Add a comment").fill("Steps one and two work.");
    await page.getByRole("button", { name: "Comment" }).click();
    await page.getByText("You commented").waitFor();
    await clean(page, "the issue page");

    for (const what of ["the status", "who holds it", "the priority"]) {
      await page.getByRole("button", { name: `Change ${what}` }).click();
      await clean(page, `the issue page, changing ${what}`);
      await page.getByRole("button", { name: "Go back" }).click();
    }
    await page.getByRole("button", { name: "Edit the title, description and criteria" }).click();
    await clean(page, "the issue page, editing its text");
    await page.getByRole("button", { name: "Go back" }).click();

    // The list, with a blocked row, a selected row and every section open.
    await back();
    for (const name of ["Backlog", "Done"]) await page.getByRole("button", { name: new RegExp(`^${name} `) }).click();
    await clean(page, "the list");
    await page.getByLabel("Find").fill("nothing matches this");
    await page.getByText("No issue matches").waitFor();
    await clean(page, "the list, with a search that finds nothing");
    await page.getByLabel("Find").fill("");

    // Import, with a summary that has skipped rows and notes.
    await page.getByRole("link", { name: "Import from Jira" }).click();
    await clean(page, "import");
    await page.getByRole("button", { name: "Import the file" }).click();
    await page.locator(".err").first().waitFor();
    await clean(page, "import, with its error");
    const file = join(mkdtempSync(join(tmpdir(), "zentik-")), "jira.csv");
    writeFileSync(file, "Summary,Issue key,Status,Priority,Assignee\nImported one,OLD-1,To Do,High,\nNo status here,OLD-2,Awaiting Legal,Low,\nGone person,OLD-3,Done,Low,Someone Else\n");
    await page.getByLabel("CSV file").setInputFiles(file);
    await page.getByRole("button", { name: "Import the file" }).click();
    await page.getByRole("heading", { name: /^Imported 2 issues of 3 rows/ }).waitFor();
    await clean(page, "import, with its summary");

    // An issue key that does not exist.
    await page.goto(`${BASE}${base}/${key.replace(/\d+$/, "999")}`);
    await page.getByRole("heading", { name: /There is no issue/ }).waitFor();
    await clean(page, "a missing issue");
    assert.deepEqual(errors.filter((e) => !/404|422/.test(e)), [], "the browser reported errors");
    await context.close();
  });
}

// Any amber on the page, as the colours the stylesheet names for it.
const amberOn = (page, among = "body *") =>
  page.evaluate((among) => {
    const amber = new Set(["rgb(255, 176, 0)", "rgb(255, 230, 161)"]);
    return [...document.querySelectorAll(among)]
      .filter((el) => {
        const s = getComputedStyle(el);
        return amber.has(s.backgroundColor) || amber.has(s.color) || amber.has(s.borderTopColor) || s.boxShadow.includes("255, 176, 0");
      })
      .map((el) => `${el.tagName.toLowerCase()}.${el.className}`);
  }, among);

for (const [size, viewport] of [["desktop", { width: 1440, height: 1000 }], ["tablet", { width: 834, height: 1112 }], ["phone", { width: 390, height: 844 }]]) {
  test(`the approval inbox, ${size}`, async () => {
    const { page, context, errors } = await newPage(browser, viewport);
    const lead = unique("Lead");
    const team = await freshTeamAs(page, lead);
    const back = async () => {
      if (size === "phone") await page.getByRole("button", { name: "Back to the list" }).click();
    };
    const first = await writeIssue(page, "Retry failed webhooks with backoff", { description: "A failed webhook is retried once and then dropped.", priority: "High", ready: true });
    await back();
    const second = await writeIssue(page, "Log the reason for each refund", { priority: "Medium", ready: true });
    await back();
    assert.deepEqual(await amberOn(page), [], "nothing needs a person, yet something is amber");

    const planner = await startAgent(team, "planner");
    const builder = await startAgent(team, "builder-1");
    try {
      await planner.ok("propose_change", { kind: "update", issue: first, priority: "urgent", reason: "Three open issues are blocked by this one." });
      await planner.ok("propose_change", { kind: "create", project: team.base.split("/")[3], title: "Delete the unused discount table", description: "Nothing has read it since the new codes shipped.", reason: "Found while reading the refund code." });
      const closing = await planner.ok("propose_change", { kind: "close", issue: first, reason: "It looks finished." });
      await builder.ok("claim_issue", { issue: second });
      await builder.ok("ask_person", { issue: second, question: "Can customers see this reason?" });

      // The list, with the queue at its top and chips on the rows.
      await page.reload();
      await page.getByRole("heading", { level: 2, name: /^Needs you/ }).waitFor();
      assert.equal(await page.locator(".qr").count(), 4);
      await clean(page, "the list, with things waiting");
      // With no issue open, the open pane leads to what waits.
      await page.goto(`${BASE}${team.base}`);
      if (size === "phone") {
        await page.getByRole("heading", { level: 2, name: /^Needs you/ }).waitFor();
        assert.equal(await page.locator("#pane-head").isVisible(), false, "on a phone the list is shown alone");
      } else {
        assert.equal(await page.locator("#pane-head").innerText(), "4 items need you");
        assert.ok((await amberOn(page)).length > 0, "the list is amber");
        assert.deepEqual(await amberOn(page, ".detail *"), [], "the open pane is not");
        await clean(page, "nothing open, with things waiting");
      }

      // A waiting change, as an approver sees it.
      await page.getByRole("link", { name: /planner wants to change/ }).first().click();
      await page.getByRole("heading", { level: 2, name: `planner wants to raise the priority of ${first}` }).waitFor();
      await page.getByText("A failed webhook is retried once").waitFor();
      await clean(page, "a waiting change");
      await page.getByRole("button", { name: "Reject with a note" }).click();
      await clean(page, "a waiting change, rejecting");
      await page.getByRole("button", { name: "Reject and send" }).click();
      await page.getByText("Write a note first, so planner knows what to do instead.").waitFor();
      await clean(page, "a waiting change, rejecting with no note");
      await page.getByRole("button", { name: "Go back" }).click();
      await page.getByRole("button", { name: "Raise to Urgent" }).click();
      await page.locator(".status-line", { hasText: "Applied." }).waitFor();
      await clean(page, "a change, applied");

      // The next one is offered: the new issue. Reject it.
      await page.getByRole("button", { name: /^Next: planner/ }).click();
      await page.getByRole("heading", { level: 2, name: /^planner wants to add an issue to the Backlog of [A-Z]+$/ }).waitFor();
      await clean(page, "a waiting new issue");
      await page.getByRole("button", { name: "Reject with a note" }).click();
      await page.getByLabel("What should planner do instead?").fill("Ask the data team first.");
      await page.getByRole("button", { name: "Reject and send" }).click();
      await page.locator(".status-line", { hasText: "Rejected." }).waitFor();
      await clean(page, "a change, rejected");

      // The close proposal was made when the priority read High. It does
      // not touch the priority, so it still stands; shown on the issue.
      await page.getByRole("button", { name: /^Next: planner/ }).click();
      await page.getByRole("heading", { level: 2, name: `planner wants to mark ${first} Done` }).waitFor();
      await page.getByRole("button", { name: `Open ${first}` }).click();
      await page.getByRole("button", { name: /^Review/ }).first().waitFor();
      await clean(page, "an issue with a change waiting on it");
      await back();

      // The question: the issue page with it, an empty answer, an answer.
      await page.getByRole("link", { name: `builder-1 has a question on ${second}` }).click();
      await page.locator(".ask", { hasText: "Can customers see this reason?" }).waitFor();
      await clean(page, "an issue with a question");
      await page.getByRole("button", { name: "Answer" }).click();
      await page.getByText("Write an answer first, so builder-1 can carry on.").waitFor();
      await clean(page, "an issue with a question, and no answer typed");
      await page.getByLabel("Your answer").fill("No. Only support staff see it.");
      await page.getByRole("button", { name: "Answer" }).click();
      await page.locator(".status-line", { hasText: "Answered." }).waitFor();
      await page.getByText("You answered").waitFor();
      // The agent's claim runs again from the answer: the claim meter says
      // so in words, over a 2px bar 96px wide, part filled.
      const meter = page.locator(".claim-meter");
      assert.match(await meter.locator(".left").innerText(), /^(30|29) min left$/);
      const bar = await meter.locator(".bar").boundingBox();
      const fill = await meter.locator(".bar span").boundingBox();
      assert.deepEqual([Math.round(bar.width), Math.round(bar.height)], [96, 2], "the claim meter's bar is not 96 by 2");
      assert.ok(fill.width > 90 && fill.width <= 96 && Math.round(fill.height) === 2, `the bar is filled ${fill.width}px of 96 with 29 minutes or more left`);
      await clean(page, "an issue, answered, still held by an agent");
      await page.getByRole("button", { name: "Take it back" }).click();
      await page.getByText("You took it back").waitFor();
      await clean(page, "an issue, taken back");
      await back();

      // Someone who is not an approver sees the change and no way to decide it.
      const bo = unique("Bo");
      addMember(team, "person", bo, `dev:${bo.toLowerCase().replace(/[^a-z0-9]+/g, "-")}`);
      const other = await newPage(browser, viewport);
      await other.page.goto(`${BASE}/sign-in`);
      await other.page.getByLabel("Your name").fill(bo);
      await other.page.getByRole("button", { name: "Sign in" }).click();
      await other.page.waitForURL(/\/w\//);
      await other.page.goto(`${BASE}${team.base}/change/${closing.change_id}`);
      await other.page.getByText("An approver on this team decides this.").waitFor();
      assert.equal(await other.page.getByRole("button", { name: `Mark ${first} Done` }).count(), 0);
      assert.equal(await other.page.getByRole("button", { name: "Reject with a note" }).count(), 0);
      await clean(other.page, "a waiting change, for someone who cannot decide it");
      await other.page.goto(`${BASE}${team.base}`);
      await other.page.getByRole("heading", { level: 2, name: "Waiting for an approver 1 item" }).waitFor();
      assert.equal(await other.page.locator("h2.needs").first().innerText(), "Nothing needs you");
      await clean(other.page, "the list, for someone who cannot decide what waits");
      await other.context.close();

      // Decide the last one; nothing waits, and nothing is amber.
      await page.goto(`${BASE}${team.base}/change/${closing.change_id}`);
      await page.getByRole("button", { name: `Mark ${first} Done` }).click();
      await page.locator(".status-line", { hasText: "Applied." }).waitFor();
      await page.goto(`${BASE}${team.base}/change/${closing.change_id}`);
      await page.getByRole("heading", { level: 2, name: "This change is no longer waiting" }).waitFor();
      await clean(page, "a change that is no longer waiting");
      await page.goto(`${BASE}${team.base}`);
      await page.getByRole("heading", { level: 2, name: "Nothing needs you" }).waitFor();
      assert.deepEqual(await amberOn(page), [], "nothing needs a person, yet something is amber");
      await clean(page, "the list, with nothing waiting");
    } finally {
      planner.stop();
      builder.stop();
    }
    assert.deepEqual(errors.filter((e) => !/404|422/.test(e)), [], "the browser reported errors");
    await context.close();
  });
}

// An issue as GitHub moves it: a pull request that names the key links
// itself, opening it hands the issue over, a review sends it back, and the
// merge finishes it. The history says GitHub did each, in words.
for (const [size, viewport] of [["desktop", { width: 1440, height: 1000 }], ["phone", { width: 390, height: 844 }]]) {
  test(`an issue GitHub moves, ${size}`, async () => {
    const { page, context, errors } = await newPage(browser, viewport);
    const team = await freshTeamAs(page, unique("Lead"));
    const issue = await writeIssue(page, "Retry failed webhooks with backoff", { ready: true });
    const address = linkRepository(team, "acme/checkout");
    const builder = await startAgent(team, "builder-1");
    // Each delivery is a second newer than the last, by GitHub's own time
    // on the pull request: the tracker does not act on old news.
    let seen = Date.UTC(2026, 11, 25, 10, 0, 0);
    const pull = (action, over = {}) => ({
      action,
      pull_request: { number: 12, state: "open", merged: false, draft: false, title: `${issue}: retry with backoff`, body: null, updated_at: new Date((seen += 1000)).toISOString().replace(".000Z", "Z"), head: { ref: "retry", repo: { full_name: "acme/checkout" } }, ...over },
      repository: { full_name: "acme/checkout" },
      sender: { login: "octocat" },
    });
    try {
      await builder.ok("claim_issue", { issue });
      await page.reload();
      await page.getByText("builder-1 claimed it").waitFor();
      assert.match(await page.locator(".claim-meter .left").innerText(), /^(30|29) min left$/);
      await clean(page, "an issue an agent holds, with its claim meter");

      // The pull request links itself. The issue stays with its agent, who
      // hands it over itself.
      assert.equal(await deliver(address, "pull_request", pull("opened")), true);
      await page.reload();
      await page.getByText("octocat, on GitHub, opened a pull request").waitFor();
      await page.getByText("acme/checkout#12, open", { exact: true }).waitFor();
      assert.match(await page.locator(".claim-meter .left").innerText(), /^(30|29) min left$/);
      await clean(page, "an issue whose pull request GitHub reported");

      await builder.ok("submit_for_review", { issue, pull_request: "acme/checkout#12" });
      await page.reload();
      await page.getByText("builder-1 handed it over for review").waitFor();
      assert.equal(await page.locator(".claim-meter").count(), 0, "nobody holds it, and a claim meter is shown");

      // A review from someone with no say in the repository moves nothing.
      assert.equal(await deliver(address, "pull_request_review", { ...pull("submitted"), review: { state: "changes_requested", author_association: "NONE" } }), false);
      // One from a member sends the issue to the queue, and to no agent.
      assert.equal(await deliver(address, "pull_request_review", { ...pull("submitted"), review: { state: "changes_requested", author_association: "MEMBER" } }), true);
      await page.reload();
      await page.getByText("octocat, on GitHub, asked for changes").waitFor();
      assert.equal(await page.locator(".claim-meter").count(), 0, "a review gave an agent the issue");
      await clean(page, "an issue sent back by a review");

      const merged = pull("closed", { state: "closed", merged: true });
      assert.equal(await deliver(address, "pull_request", merged), true);
      // The same news again changes nothing.
      assert.equal(await deliver(address, "pull_request", merged), false);
      await page.reload();
      await page.getByText("octocat, on GitHub, merged the pull request").waitFor();
      await page.getByText("acme/checkout#12, merged", { exact: true }).first().waitFor();
      assert.equal(await page.getByText("merged the pull request").count(), 1);
      await clean(page, "an issue GitHub finished");
      assert.deepEqual(errors, []);
    } finally {
      builder.stop();
      await context.close();
    }
  });
}

// Who can do what: the People page in every state it has, the switcher, and
// what somebody who only reads is shown.
for (const [size, viewport] of [["desktop", { width: 1440, height: 1000 }], ["tablet", { width: 834, height: 1112 }], ["phone", { width: 390, height: 844 }], ["narrowest", { width: 320, height: 640 }]]) {
  test(`people and roles, ${size}`, async () => {
    const { page, context, errors } = await newPage(browser, viewport);
    // Besides axe: nothing is wider than the screen, and no text runs out of
    // its row or its box.
    const good = async (on, what) => {
      await clean(on, what);
      const over = await on.evaluate(() => [
        ...(document.documentElement.scrollWidth > document.documentElement.clientWidth ? ["the page"] : []),
        ...[...document.querySelectorAll(".pr, .pr *, .block, .choice, .choice span, .switch nav, .list, .detail")].filter((el) => el.checkVisibility() && el.scrollWidth > el.clientWidth + 1 && getComputedStyle(el).display !== "inline").map((el) => `${el.className}: ${el.textContent.trim().slice(0, 40)}`),
      ]);
      assert.deepEqual(over, [], `${what} runs over sideways`);
    };
    const subject = (name) => `dev:${name.toLowerCase().replace(/[^a-z0-9]+/g, "-")}`;
    const team = await freshTeamAs(page, unique("Olive Owner"));
    const issue = await writeIssue(page, "Rotate the payment provider keys", { criteria: "The old keys are refused", ready: true });
    await page.goto(`${BASE}/start?workspace=${team.slug}`);
    await good(page, "add a project");
    await page.getByLabel("Project name").fill("Payroll and everything else the finance team asks for");
    await page.getByLabel("Project key").fill("PAY");
    await page.getByRole("button", { name: "Create the project" }).click();
    await page.waitForURL(/\/PAY$/);
    await writeIssue(page, "Salary review", { ready: true });
    await page.goto(BASE + team.base);
    await page.evaluate(async ([slug, key]) => fetch(`/api/t/workspaces/${slug}/issues/${key}/blockers/PAY-1`, { method: "PUT" }), [team.slug, issue]);
    await page.getByRole("button", { name: /^Checkout/ }).click();
    await good(page, "the switcher, open");
    const cut = await page.locator(".switch h1 .nm").evaluate((el) => el.scrollWidth > el.clientWidth);
    assert.equal(cut, false, "the project's name is cut off with room beside it");

    const vera = unique("Vera Viewer");
    addMember(team, "person", vera, subject(vera), { role: "viewer", projects: team.base.split("/")[3] });
    addMember(team, "agent", "builder-1", `agent:${unique("b")}`.replace(/ /g, "-"));
    await page.goto(`${BASE}/w/${team.slug}/people`);
    await good(page, "the people");
    await page.getByRole("link", { name: /^Vera/ }).or(page.locator(".pr").filter({ hasText: vera })).first().click();
    await page.getByRole("heading", { level: 2, name: vera }).waitFor();
    await good(page, "one person");
    await page.getByRole("button", { name: /^Change role/ }).click();
    await good(page, "one person, changing their access");
    await page.getByRole("checkbox", { name: /Checkout/ }).uncheck();
    await page.getByRole("button", { name: "Change their access" }).click();
    await page.locator(".err").first().waitFor();
    await good(page, "one person, with a refused change");
    await page.getByRole("button", { name: "Go back" }).click();
    await page.getByRole("button", { name: "End access" }).click();
    await good(page, "one person, ending their access");
    await page.getByRole("button", { name: "Go back" }).click();
    await page.goto(`${BASE}/w/${team.slug}/people/new`);
    await page.getByRole("radio", { name: /^Member/ }).check();
    await page.getByRole("radio", { name: "Only the ones chosen here" }).check();
    await good(page, "add somebody");
    // The longest name a project can have, with nowhere to break it.
    const long = await page.evaluate(async (slug) => (await fetch(`/api/t/workspaces/${slug}/projects`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ name: "W".repeat(80), key: "LONG" }) })).status, team.slug);
    assert.equal(long, 201);
    await page.reload();
    await page.getByRole("radio", { name: /^Member/ }).check();
    await page.getByRole("radio", { name: "Only the ones chosen here" }).check();
    await page.getByRole("checkbox", { name: /WWW/ }).check();
    await good(page, "add somebody, with a long project name");
    await page.getByRole("button", { name: "Add them as a member" }).click();
    await page.locator(".err").first().waitFor();
    await good(page, "add somebody, with its error");

    // The viewer's own screens.
    const theirs = await newPage(browser, viewport);
    await theirs.page.goto(`${BASE}/sign-in`);
    await theirs.page.getByLabel("Your name").fill(vera);
    await theirs.page.getByRole("button", { name: "Sign in" }).click();
    await theirs.page.waitForURL(/\/w\//);
    await theirs.page.locator(`[data-key="${issue}"]`).waitFor();
    await good(theirs.page, "a viewer's list");
    await theirs.page.locator(`[data-key="${issue}"]`).click();
    await theirs.page.getByText("1 issue in a project you cannot open").waitFor();
    await theirs.page.getByRole("heading", { level: 3, name: "History" }).waitFor();
    await good(theirs.page, "a viewer's issue");
    await theirs.page.goto(`${BASE}${team.base}/new`);
    await good(theirs.page, "writing an issue, for a viewer");
    await theirs.page.goto(`${BASE}/w/${team.slug}/people`);
    await good(theirs.page, "the people, for a viewer");
    // Made a member, and a viewer again in the middle of writing.
    const role = (role) =>
      page.evaluate(
        async ([slug, name, role]) => {
          const path = `/api/t/workspaces/${slug}/people`;
          const who = (await (await fetch(path)).json()).people.find((p) => p.name === name);
          return (await fetch(`${path}/${who.id}`, { method: "PATCH", headers: { "content-type": "application/json" }, body: JSON.stringify({ version: who.version, role }) })).status;
        },
        [team.slug, vera, role],
      );
    assert.equal(await role("member"), 200);
    await theirs.page.goto(`${BASE}${team.base}/new`);
    await theirs.page.getByLabel("Title").fill("Half a thought");
    assert.equal(await role("viewer"), 200);
    await theirs.page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await theirs.page.locator("#lost").waitFor();
    await good(theirs.page, "an issue that can no longer be saved");
    const small = await theirs.page.locator(".lost button").evaluate((e) => e.getBoundingClientRect().height < 44);
    assert.equal(small && size !== "desktop" && size !== "tablet", false, "the way on is under 44 px");

    await page.locator(".detail").waitFor();
    await page.goto(`${BASE}/w/${team.slug}/people`);
    await page.locator(".pr").filter({ hasText: vera }).click();
    await page.getByRole("button", { name: "End access" }).click();
    await page.getByRole("button", { name: "End access" }).click();
    await page.getByRole("button", { name: "Give access back" }).waitFor();
    await good(page, "one person, whose access ended");
    if (size === "phone" || size === "narrowest") await page.getByRole("button", { name: "Back to the list" }).click();
    await good(page, "the people, with somebody whose access ended");
    assert.deepEqual([...errors, ...theirs.errors], [], "the browser reported errors");
    await theirs.context.close();
    await context.close();
  });
}
