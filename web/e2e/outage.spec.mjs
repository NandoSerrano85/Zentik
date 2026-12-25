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
