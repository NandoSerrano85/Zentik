// Gate, phase 1: an automated accessibility check finds no violations.
//
// The design names three screens: the list of work, the issue page and the
// approval inbox. The first two exist; the inbox arrives with proposals in
// phase 2, and its place in the list ("Nothing needs you") is checked here.
// Every other screen and state the app has is checked as well.

import assert from "node:assert/strict";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, before, test } from "node:test";

import { BASE, freshTeam, launch, newPage, unique, violations, writeIssue } from "./helpers.mjs";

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
  await clean(page, "first run");
  await page.getByRole("button", { name: "Create the workspace" }).click();
  await page.locator(".err").first().waitFor();
  await clean(page, "first run, with its error");

  await page.goto(`${BASE}/w/no-such-team/CHK`);
  await clean(page, "not found");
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
