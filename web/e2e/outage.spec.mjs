// What a person sees when a decision does not go as the screen expected:
// the issue changed under the proposal, or the approval service is down.
// Neither may read as "nothing needs you", and neither may read as done.
//
// This file runs last: it stops the approval service and starts it again.

import assert from "node:assert/strict";
import { after, before, test } from "node:test";

import { BASE, freshTeamAs, launch, newPage, startAgent, startApprovals, stopApprovals, unique, violations, writeIssue } from "./helpers.mjs";

let browser;
before(async () => (browser = await launch()));
after(async () => browser?.close());

const text = (page, selector) => page.locator(selector).first().innerText();
const heading = (page) => text(page, "h2.needs");

test("a void proposal and an approval service that is down are said plainly, and nothing is lost", async () => {
  const { page, context, errors } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Lead"));
  const first = await writeIssue(page, "Retry failed webhooks with backoff", { priority: "High", ready: true });
  const second = await writeIssue(page, "Log the reason for each refund", { priority: "Medium", ready: true });
  const planner = await startAgent(team, "planner");
  let down = false;
  try {
    await planner.ok("propose_change", { kind: "update", issue: first, priority: "urgent", reason: "It blocks three others." });
    const kept = await planner.ok("propose_change", { kind: "update", issue: second, priority: "low", reason: "Nobody asked for it." });
    await page.goto(`${BASE}${team.base}`);
    assert.equal((await heading(page)).replace(/\s+/g, " "), "Needs you 2 items");

    // The first change is open on this screen when someone else edits the
    // field it proposes. Approving it now is not applied, and says why.
    await page.getByRole("link", { name: new RegExp(`planner wants to change ${first}`) }).click();
    await page.getByRole("button", { name: "Raise to Urgent" }).waitFor();
    const edited = await page.evaluate(
      async ([slug, issue]) => {
        const at = `/api/t/workspaces/${slug}/issues/${issue}`;
        const now = await (await fetch(at)).json();
        return (await fetch(at, { method: "PATCH", headers: { "content-type": "application/json" }, body: JSON.stringify({ version: now.version, priority: "low" }) })).status;
      },
      [team.slug, first],
    );
    assert.equal(edited, 200, "the edit behind the proposal");
    await page.getByRole("button", { name: "Raise to Urgent" }).click();
    await page.locator(".status-line").waitFor();
    assert.match(await text(page, ".status-line"), /^Not applied\. .*priority changed after this was proposed.*planner must propose again\.$/s);
    assert.equal(await page.getByRole("button", { name: "Raise to Urgent" }).count(), 0, "a void change offers no decision");
    assert.deepEqual(await violations(page), [], "a void change has accessibility violations");
    const issue = await page.evaluate(async ([slug, id]) => (await fetch(`/api/t/workspaces/${slug}/issues/${id}`)).json(), [team.slug, first]);
    assert.equal(issue.priority, "low", "a void proposal wrote nothing");

    // The second change is open when the approval service goes away.
    await page.goto(`${BASE}${team.base}/change/${kept.change_id}`);
    await page.getByRole("button", { name: "Lower to Low" }).waitFor();
    await stopApprovals();
    down = true;
    await page.getByRole("button", { name: "Lower to Low" }).click();
    const fault = page.locator(".detail p.err[role=alert]");
    await fault.waitFor();
    assert.match(await fault.innerText(), /approval service is not answering.*Nothing was changed/s);
    assert.equal(await page.locator(".status-line").count(), 0, "a decision that did not arrive is not shown as made");
    assert.equal(await page.getByRole("button", { name: "Lower to Low" }).isEnabled(), true, "the decision can be tried again");
    assert.deepEqual(await violations(page), [], "a decision that could not be sent has accessibility violations");

    // Opened afresh while it is down: the list says it could not check. It
    // does not say that nothing needs you.
    await page.goto(`${BASE}${team.base}`);
    assert.equal(await heading(page), "Could not check what needs you");
    assert.match(await text(page, ".list p.err[role=alert], main p.err[role=alert]"), /approval service is not answering/);
    assert.equal(await page.getByText("Nothing needs you").count(), 0);
    // With a question waiting, the open pane counts it, and says that the
    // number is not the whole.
    await planner.ok("claim_issue", { issue: second });
    await planner.ok("ask_person", { issue: second, question: "Should this wait?" });
    await page.reload();
    assert.equal(await text(page, "#pane-head"), "1 item needs you");
    assert.match(await text(page, ".detail .sub"), /^Changes that agents proposed could not be checked, so more may be waiting\./);
    assert.deepEqual(await violations(page), [], "the list without the approval service has accessibility violations");

    // Back again: the proposal is still there, and is decided once.
    await startApprovals();
    down = false;
    await page.goto(`${BASE}${team.base}/change/${kept.change_id}`);
    await page.getByRole("button", { name: "Lower to Low" }).click();
    await page.locator(".status-line").waitFor();
    assert.match(await text(page, ".status-line"), new RegExp(`^Applied\\. ${second} is now Low`));
    // The browser logs the refused request itself; nothing else may go wrong.
    assert.deepEqual(errors.filter((e) => !/Failed to load resource/.test(e)), [], "nothing was thrown in the browser");
  } finally {
    if (down) await startApprovals();
    planner.stop();
    await context.close();
  }
});

// The first issue of a project may be one an agent proposed. The open pane
// leads to it before it offers a blank form, and when somebody else decides
// it, a keyboard that was on the button is not sent to the top of the page.
test("in an empty project the open pane leads to what waits, and keeps the keyboard when it goes", async () => {
  const { page, context, errors } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Lead"));
  const planner = await startAgent(team, "planner");
  try {
    assert.equal(await text(page, "#pane-head"), "No issues yet");
    const made = await planner.ok("propose_change", { kind: "create", project: team.base.split("/")[3], title: "Write the first check", reason: "There is none." });
    await page.goto(`${BASE}${team.base}`);
    assert.equal(await text(page, "#pane-head"), "1 item needs you");
    assert.deepEqual(await violations(page), [], "an empty project with a change waiting has accessibility violations");
    await page.getByRole("button", { name: "Open planner\u2019s new issue" }).focus();
    const status = await page.evaluate(async ([slug, id]) => (await fetch(`/api/a/${slug}/proposals/${id}/reject`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ note: "Not yet." }) })).status, [team.slug, made.change_id]);
    assert.equal(status, 200, "the decision made elsewhere");
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await page.getByRole("heading", { level: 2, name: "No issues yet" }).waitFor();
    await page.waitForFunction(() => document.activeElement !== document.body);
    assert.equal(await page.evaluate(() => document.activeElement.id), "pane-head");
    assert.deepEqual(errors, []);
  } finally {
    planner.stop();
    await context.close();
  }
});

// Someone else decides first, or the tracker does not record an answer. The
// screen says what the server said, and never that this person's decision or
// answer went through.
test("a decision or an answer the server refused is not shown as made", async () => {
  const { page, context } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Lead"));
  const first = await writeIssue(page, "Retry failed webhooks with backoff", { priority: "High", ready: true });
  const second = await writeIssue(page, "Log the reason for each refund", { priority: "Medium", ready: true });
  const project = first.split("-")[0];
  const planner = await startAgent(team, "planner");
  const builder = await startAgent(team, "builder-1");
  try {
    // A new issue names the project it would go to.
    const made = await planner.ok("propose_change", { kind: "create", project, title: "Delete the unused table", reason: "Nothing reads it." });
    await page.goto(`${BASE}${team.base}/change/${made.change_id}`);
    await page.getByRole("button", { name: `Create the issue in ${project}` }).waitFor();
    assert.equal((await text(page, "#pane-head")).replace(/\s+/g, " "), `planner wants to add an issue to the Backlog of ${project}`);
    assert.match((await page.locator(".detail .block .ln").first().innerText()).replace(/\s+/g, " "), new RegExp(`Project.*${project}`));
    assert.deepEqual(await violations(page), [], "a proposed new issue has accessibility violations");

    // This change is open here when it is approved somewhere else.
    const raced = await planner.ok("propose_change", { kind: "update", issue: first, priority: "urgent", reason: "It blocks three others." });
    await page.goto(`${BASE}${team.base}/change/${raced.change_id}`);
    await page.getByRole("button", { name: "Raise to Urgent" }).waitFor();
    const elsewhere = await page.evaluate(async ([slug, id]) => (await fetch(`/api/a/${slug}/proposals/${id}/approve`, { method: "POST" })).status, [team.slug, raced.change_id]);
    assert.equal(elsewhere, 200, "the approval made elsewhere");
    await page.getByRole("button", { name: "Raise to Urgent" }).click();
    const refused = page.locator(".detail p.err[role=alert]");
    await refused.waitFor();
    assert.match(await refused.innerText(), /This was already approved by Lead/, "the server's own words are shown");
    assert.equal(await page.getByText("Nothing was changed by you").count(), 0);
    // What waits is read again: nothing is left to decide on this change.
    await page.getByRole("heading", { name: "This change is no longer waiting" }).waitFor();
    assert.equal(await page.getByRole("button", { name: "Raise to Urgent" }).count(), 0);
    assert.equal(await page.getByRole("button", { name: /Reject/ }).count(), 0);
    assert.deepEqual(await violations(page), [], "a refused decision has accessibility violations");

    // An answer the tracker does not record: the typed words come back with
    // the form, and nothing says "Answered".
    await builder.ok("claim_issue", { issue: second });
    await builder.ok("ask_person", { issue: second, question: "Should the reason be visible to the customer?" });
    await page.goto(`${BASE}${team.base}/${second}`);
    await page.getByLabel("Your answer").fill("No. Only support staff see it.");
    await page.route("**/issues/*/answer", (route) => route.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ error: { code: "busy", message: "The tracker is busy. Nothing was written. Try again." } }) }));
    await page.getByRole("button", { name: "Answer", exact: true }).click();
    await page.locator(".detail p.err[role=alert]").waitFor();
    assert.match(await text(page, ".detail p.err[role=alert]"), /Nothing was written/);
    await page.getByLabel("Your answer").waitFor();
    assert.equal(await page.getByLabel("Your answer").inputValue(), "No. Only support staff see it.", "what was typed is not lost");
    assert.equal(await page.getByText("Answered.").count(), 0, "an answer that was not recorded is not called answered");
    await page.unroute("**/issues/*/answer");

    // Someone else answers first. This person's answer is refused, and the
    // screen does not say it was theirs that the agent will read.
    const first409 = await page.evaluate(
      async ([slug, issue]) => (await fetch(`/api/t/workspaces/${slug}/issues/${issue}/answer`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ text: "Yes, show it." }) })).status,
      [team.slug, second],
    );
    assert.equal(first409, 200, "the answer given elsewhere");
    await page.getByRole("button", { name: "Answer", exact: true }).click();
    await page.locator(".detail p.err[role=alert]").waitFor();
    await page.getByText("Yes, show it.").first().waitFor();
    assert.equal(await page.getByText("Answered.").count(), 0, "someone else's answer is not shown as this person's");
    assert.equal(await page.getByText("Only support staff see it.").count(), 0, "the refused answer is not in the history");
    assert.deepEqual(await violations(page), [], "a refused answer has accessibility violations");

    // Taking it back says the claim has ended only when the tracker ended it.
    // The tracker's answer is held back, so the screen is read while the
    // request is still on its way.
    let answerNow;
    const held = new Promise((resolve) => (answerNow = resolve));
    await page.route("**/issues/*/claim", async (route) => {
      await held;
      await route.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ error: { code: "busy", message: "The tracker is busy. Nothing was written. Try again." } }) });
    });
    await page.getByRole("button", { name: "Take it back" }).click();
    await page.getByRole("button", { name: "Take it back" }).waitFor({ state: "detached" });
    assert.equal(await page.getByText(/Taken back/).count(), 0, "a claim is not called ended before the tracker has ended it");
    answerNow();
    await page.locator(".detail p.err[role=alert]").waitFor();
    await page.getByRole("button", { name: "Take it back" }).waitFor();
    assert.equal(await page.getByText(/Taken back/).count(), 0, "a claim that did not end is not called ended");
    await page.unroute("**/issues/*/claim");
    await page.getByRole("button", { name: "Take it back" }).click();
    await page.getByText("Taken back. The agent\u2019s claim has ended.").or(page.getByText("Taken back. The agent's claim has ended.")).first().waitFor({ state: "attached" });
  } finally {
    planner.stop();
    builder.stop();
    await context.close();
  }
});
