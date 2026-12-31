// Roles and projects, on the screens: what somebody may not do is not
// offered, and what they cannot open is not named anywhere on the page.
// That the tracker refuses the same is proven in its own tests; this is
// what people see.

import assert from "node:assert/strict";
import { after, before, test } from "node:test";

import { BASE, addMember, freshTeamAs, launch, newPage as openPage, startAgent, unique, writeIssue } from "./helpers.mjs";

let browser;
before(async () => (browser = await launch()));
after(async () => browser?.close());

// Nothing here takes long, so nothing is waited for long.
const newPage = async (b) => {
  const got = await openPage(b);
  got.page.setDefaultTimeout(8000);
  return got;
};
const subjectOf = (name) => `dev:${name.toLowerCase().replace(/[^a-z0-9]+/g, "-")}`;
const signIn = async (page, name) => {
  await page.goto(`${BASE}/sign-in`);
  await page.getByLabel("Your name").fill(name);
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForURL((u) => u.pathname !== "/sign-in");
};
// Everything the page holds: its text, its addresses, and the data it was
// sent. A title that is hidden with a style is not hidden.
const holds = async (page, words) => {
  const all = await page.content();
  return words.filter((w) => all.includes(w));
};

// A team with two projects. Payroll waits behind the switcher; CHE-2 waits
// on an issue in it.
async function twoProjects(page) {
  const name = unique("Olive Owner");
  const team = await freshTeamAs(page, name);
  await page.getByRole("button", { name: /^Checkout/ }).click();
  await page.getByRole("link", { name: "Add a project" }).click();
  await page.getByRole("heading", { level: 1, name: "Add a project" }).waitFor();
  await page.getByLabel("Project name").fill("Payroll");
  await page.getByLabel("Project key").fill("PAY");
  await page.getByRole("button", { name: "Create the project" }).click();
  await page.waitForURL(/\/PAY$/);
  await writeIssue(page, "Salary review", { ready: true });
  await page.goto(BASE + team.base);
  await writeIssue(page, "Fix the totals", { ready: true, criteria: "Totals match" });
  const blocked = await writeIssue(page, "Rounding in refunds", { ready: true });
  await page.locator("#chg-blockers").click();
  await page.getByLabel("This issue waits on").fill("PAY-1");
  await page.getByRole("button", { name: "Mark it blocked by PAY-1" }).click();
  await page.locator(".blockers li").filter({ hasText: "Salary review" }).waitFor();
  return { ...team, name, blocked };
}

test("an owner adds somebody on the People page, and they open one project of two", async () => {
  const { page, context, errors } = await newPage(browser);
  const team = await twoProjects(page);

  // Somebody with a login and no team is told what to send an owner.
  const cam = unique("Cam Lee");
  const theirs = await newPage(browser);
  await signIn(theirs.page, cam);
  await theirs.page.waitForURL(/\/start/);
  const identifier = await theirs.page.getByLabel("Your sign-in identifier").inputValue();
  assert.equal(identifier, subjectOf(cam));

  await page.getByRole("link", { name: "People" }).click();
  await page.waitForURL(/\/people\?from=/);
  await page.getByRole("link", { name: "Add somebody" }).click();
  // Nothing is chosen for the owner: not a role, not the projects.
  await page.getByRole("button", { name: "Add them" }).click();
  await page.getByText("Give their name, as the team knows them.").waitFor();
  await page.getByLabel("Name", { exact: true }).fill(cam);
  await page.getByLabel("Sign-in identifier").fill(identifier);
  await page.getByRole("button", { name: "Add them" }).click();
  await page.getByText("Choose a role.").waitFor();
  await page.getByRole("radio", { name: /^Member/ }).check();
  await page.getByRole("button", { name: "Add them as a member" }).click();
  await page.getByText("Choose every project, or some of them.").waitFor();
  await page.getByRole("radio", { name: "Only the ones chosen here" }).check();
  await page.getByRole("checkbox", { name: /Checkout/ }).check();
  await page.getByRole("button", { name: "Add them as a member" }).click();
  await page.getByRole("heading", { level: 2, name: cam }).waitFor();
  await page.getByText(`You added ${cam}`).waitFor();

  // They look again, and are in: one project, no switcher, no People.
  await theirs.page.goto(BASE);
  await theirs.page.waitForURL(/\/CHE$/);
  assert.equal(await theirs.page.getByRole("button", { name: /^Checkout/ }).count(), 0, "a switcher with one project");
  assert.equal(await theirs.page.getByRole("link", { name: "People" }).count(), 0);
  await theirs.page.locator(`[data-key="${team.blocked}"] .s`).filter({ hasText: "Blocked by work you cannot open" }).waitFor();
  assert.deepEqual(await holds(theirs.page, ["Payroll", "PAY-", "Salary"]), [], "the list names the hidden project");
  await theirs.page.goto(`${BASE}${team.base}/${team.blocked}`);
  await theirs.page.getByText("1 issue in a project you cannot open").waitFor();
  await theirs.page.locator(".past .val").filter({ hasText: "an issue you cannot open" }).waitFor();
  assert.deepEqual(await holds(theirs.page, ["Payroll", "PAY-", "Salary"]), [], "the issue names the hidden project");
  await theirs.page.getByLabel("Find").fill("salary");
  await theirs.page.getByText("No issue matches").waitFor();
  // The hidden issue, asked for by its address, is one that is not there.
  await theirs.page.goto(`${BASE}${team.base}/PAY-1`);
  await theirs.page.getByRole("heading", { level: 2, name: "There is no issue PAY-1" }).waitFor();
  assert.equal((await theirs.page.goto(`${BASE}/w/${team.slug}/PAY`)).status(), 404);
  assert.equal((await theirs.page.goto(`${BASE}/w/${team.slug}/GONE`)).status(), 404);
  await theirs.page.goto(`${BASE}/w/${team.slug}/people`);
  await theirs.page.getByRole("heading", { level: 1, name: "Only an owner manages people" }).waitFor();
  assert.match(await theirs.page.locator(".sub").first().textContent(), new RegExp(`Ask ${team.name}`));

  // Given the second project, the switcher is there, with both and no more.
  await page.getByRole("button", { name: /^Change role/ }).click();
  await page.getByRole("checkbox", { name: /Payroll/ }).check();
  await page.getByRole("button", { name: "Change their access" }).click();
  await page.locator("#result").waitFor();
  await theirs.page.goto(BASE + team.base);
  await theirs.page.getByRole("button", { name: /^Checkout/ }).click();
  const nav = theirs.page.getByRole("navigation", { name: "Projects" });
  assert.deepEqual(await nav.getByRole("link").allTextContents(), ["CheckoutCHE", "PayrollPAY"]);
  await nav.getByRole("link", { name: /Payroll/ }).click();
  await theirs.page.waitForURL(/\/PAY$/);
  await theirs.page.locator('[data-key="PAY-1"]').waitFor();

  // Ended: nothing opens, and what they wrote keeps their name.
  await writeIssue(theirs.page, "Written by Cam");
  await page.getByRole("button", { name: "End access" }).click();
  await page.getByRole("button", { name: "End access" }).click();
  await page.getByText("Their access has ended.").waitFor();
  assert.equal((await theirs.page.goto(BASE + team.base)).status(), 404);
  await page.goto(`${BASE}/w/${team.slug}/PAY/PAY-2`);
  await page.getByText(`${cam} wrote this issue`).waitFor();
  assert.deepEqual(errors, []);
  await theirs.context.close();
  await context.close();
});

test("a viewer reads everything and is offered no change", async () => {
  const { page, context } = await newPage(browser);
  const team = await twoProjects(page);
  const vera = unique("Vera Viewer");
  addMember(team, "person", vera, subjectOf(vera), { role: "viewer" });
  const agent = await startAgent(team, "builder-1", "CHE");
  try {
    await agent.ok("claim_issue", { issue: "CHE-1" });
    await agent.ok("ask_person", { issue: "CHE-1", question: "Which totals?" });
    await agent.ok("propose_change", { kind: "close", issue: team.blocked, reason: "A duplicate." });
    const theirs = await newPage(browser);
    await signIn(theirs.page, vera);
    await theirs.page.waitForURL(/\/CHE$/);
    const buttons = async () => (await theirs.page.locator("button:visible, a.alt:visible, a.go:visible, a.lnk:visible").allTextContents()).map((t) => t.replace(/\s+/g, " ").trim());
    // Nothing needs somebody who can do nothing about it.
    await theirs.page.getByRole("heading", { level: 2, name: "Nothing needs you" }).waitFor();
    assert.equal(await theirs.page.getByText("Agents are carrying on").count(), 0, "said while an agent waits for an answer");
    await theirs.page.getByText("You can read this project and not change it.").waitFor();
    for (const what of ["Write an issue", "Import from Jira", "People"]) assert.ok(!(await buttons()).includes(what), `a viewer is offered “${what}”`);

    await theirs.page.locator('[data-key="CHE-1"]').click();
    await theirs.page.getByText("Which totals?").first().waitFor();
    await theirs.page.getByRole("heading", { level: 3, name: "History" }).waitFor();
    const offered = await theirs.page.locator(".detail button, .detail input:enabled, .detail textarea, .detail select").count();
    assert.equal(offered, 0, `the issue offers a viewer: ${await theirs.page.locator(".detail button").allTextContents()}`);
    await theirs.page.locator(".qr").filter({ hasText: team.blocked }).click();
    await theirs.page.getByText("An approver on this team decides this.").waitFor();
    assert.ok(!(await buttons()).some((b) => /Reject|Close|Approve/.test(b)), "a viewer is offered a decision");
    for (const [path, words] of [["new", "Writing an issue takes the Member role."], ["import", "Importing issues takes the Member role."]]) {
      await theirs.page.goto(`${BASE}${team.base}/${path}`);
      await theirs.page.getByText(words).waitFor();
      assert.equal(await theirs.page.locator(".detail input, .detail textarea").count(), 0);
    }
    await theirs.context.close();
  } finally {
    agent.stop();
  }
  await context.close();
});

test("an issue is offered only to people who can work on it, and an approver decides only in their projects", async () => {
  const { page, context } = await newPage(browser);
  const team = await twoProjects(page);
  const [vera, paul, alan] = [unique("Vera Viewer"), unique("Paul Payroll"), unique("Alan Approver")];
  addMember(team, "person", vera, subjectOf(vera), { role: "viewer" });
  addMember(team, "person", paul, subjectOf(paul), { projects: "PAY" });
  addMember(team, "person", alan, subjectOf(alan), { role: "approver", projects: "CHE" });
  await page.goto(`${BASE}${team.base}/CHE-1`);
  await page.locator("#chg-holder").click();
  const options = await page.getByLabel("Who should hold it").locator("option").allTextContents();
  assert.deepEqual(options, ["Nobody", alan, `${team.name} (you)`]);

  const agent = await startAgent(team, "planner");
  try {
    await agent.ok("propose_change", { kind: "close", issue: "PAY-1", reason: "Salary is settled." });
    await agent.ok("propose_change", { kind: "close", issue: "CHE-1", reason: "A duplicate." });
    await page.goto(BASE + team.base);
    await page.locator(".needs .count").filter({ hasText: "2" }).waitFor();
    const theirs = await newPage(browser);
    await signIn(theirs.page, alan);
    await theirs.page.locator(".needs .count").filter({ hasText: "1" }).waitFor();
    assert.deepEqual(await holds(theirs.page, ["Payroll", "PAY-", "Salary"]), [], "what waits names the hidden project");
    await theirs.context.close();
  } finally {
    agent.stop();
  }
  await context.close();
});

test("the last owner stays", async () => {
  const { page, context } = await newPage(browser);
  const olive = unique("Olive Owner");
  await signIn(page, olive);
  await page.waitForURL(/\/start/);
  await page.getByLabel("Team name").fill(unique("Team"));
  await page.getByLabel("Project name").fill("Checkout");
  await page.getByRole("button", { name: "Create the workspace" }).click();
  await page.waitForURL(/\/w\/[^/]+\/[A-Z]+$/);
  await page.getByRole("link", { name: "People" }).click();
  await page.locator(".pr").first().click();
  await page.getByRole("button", { name: "End access" }).click();
  await page.getByRole("heading", { name: "End your own access?" }).waitFor();
  await page.getByRole("button", { name: "End access" }).click();
  await page.getByText("A workspace keeps at least one owner who has signed in.").waitFor();
  assert.equal(await page.locator(".pr").count(), 1);
  await context.close();
});

test("in a workspace with no project yet, its owner makes one and anybody else is told whom to ask", async () => {
  const { page, context } = await newPage(browser);
  const olive = unique("Olive Owner");
  await signIn(page, olive);
  await page.waitForURL(/\/start/);
  // As the first run leaves it when the workspace was made and the project
  // was not.
  const slug = await page.evaluate(async (name) => {
    const made = await fetch("/api/t/workspaces", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ name }) });
    return (await made.json()).workspace.slug;
  }, unique("Team"));
  const cam = unique("Cam Lee");
  addMember({ slug, subject: subjectOf(olive) }, "person", cam, subjectOf(cam));
  const theirs = await newPage(browser);
  await signIn(theirs.page, cam);
  await theirs.page.getByRole("heading", { level: 1, name: "No project is open to you yet" }).waitFor();
  assert.match(await theirs.page.locator(".sub").first().textContent(), new RegExp(`Ask ${olive} to choose`));
  // The address for adding a project sends them back here.
  await theirs.page.goto(`${BASE}/start?workspace=${slug}`);
  await theirs.page.getByRole("heading", { level: 1, name: "No project is open to you yet" }).waitFor();
  await theirs.context.close();
  await page.goto(BASE);
  await page.getByRole("heading", { level: 1, name: "Add your first project" }).waitFor();
  await context.close();
});

// The form scrolls to what the keyboard is on. When the keyboard moved a frame
// after the error showed, that scroll took the button from under the next
// press, and the press was lost.
test("an error on the form and the keyboard arrive together", async () => {
  const { page, context } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Olive Owner"));
  // Frames so slow that whatever waits for one is seen to be late.
  await page.addInitScript(() => (window.requestAnimationFrame = (f) => setTimeout(() => f(performance.now()), 1500)));
  await page.goto(`${BASE}/w/${team.slug}/people/new`);
  const add = page.getByRole("button", { name: /^Add them/ });
  const on = () => page.evaluate(() => document.activeElement.id);
  await add.click();
  await page.getByText("Give their name, as the team knows them.").waitFor();
  assert.equal(await on(), "a-name");
  await page.getByLabel("Name", { exact: true }).fill("Cam");
  await page.getByLabel("Sign-in identifier").fill("dev:cam");
  await add.click();
  await page.getByText("Choose a role.").waitFor();
  assert.equal(await on(), "role-set");
  await page.goto(`${BASE}/w/${team.slug}/people`);
  await page.locator(".pr").first().click();
  await page.getByRole("button", { name: "End access" }).click();
  await page.getByRole("heading", { name: "End your own access?" }).waitFor();
  assert.equal(await on(), "end-head");
  await context.close();
});

const openPerson = async (page, team, name) => {
  await page.goto(`${BASE}/w/${team.slug}/people`);
  await page.locator(".pr").filter({ hasText: name }).click();
  await page.getByRole("heading", { level: 2, name }).waitFor();
};
// What the page's own session may ask of the tracker.
const ask = (page, method, path, body) =>
  page.evaluate(
    async ([method, path, body]) => {
      const res = await fetch(`/api/t${path}`, { method, headers: { "content-type": "application/json" }, body: body && JSON.stringify(body) });
      return { status: res.status, body: await res.json() };
    },
    [method, path, body],
  );

test("an identifier typed wrong is put right until it is used", async () => {
  const { page, context, errors } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Olive Owner"));
  const cam = unique("Cam Lee");
  addMember(team, "person", cam, "dev:mistyped-" + subjectOf(cam).slice(4));
  await openPerson(page, team, cam);
  await page.getByText("They have not opened this workspace yet.").waitFor();
  await page.getByRole("button", { name: "Change role, projects or sign-in" }).click();
  // Nothing chosen is nothing sent, and it says so.
  await page.getByRole("button", { name: "Change their access" }).click();
  await page.getByText("Nothing here is different yet.").waitFor();
  const field = page.getByLabel("Sign-in identifier");
  await field.fill(team.subject);
  await page.getByRole("button", { name: "Change their access" }).click();
  await page.getByText("Someone in this workspace already has that sign-in identifier.").waitFor();
  assert.equal(await page.evaluate(() => document.activeElement.id), "a-sign", "the keyboard is on what has to be put right");
  assert.equal(await field.getAttribute("aria-invalid"), "true");
  await field.fill(subjectOf(cam));
  await page.getByRole("button", { name: "Change their access" }).click();
  await page.locator("#result").waitFor();
  await page.locator(".past .val").filter({ hasText: "dev:mistyped-" }).waitFor();

  const theirs = await newPage(browser);
  await signIn(theirs.page, cam);
  await theirs.page.waitForURL(/\/CHE$/);
  await theirs.context.close();
  await openPerson(page, team, cam);
  await page.getByRole("button", { name: "Change role or projects" }).click();
  assert.equal(await field.count(), 0, "an identifier in use is offered for changing");
  // The browser itself notes the one that was refused.
  assert.deepEqual(errors.filter((e) => !e.includes("409")), []);
  await context.close();
});

// Two owners have the same person open. The second is told, sees what the
// first chose, and does not undo it by pressing again.
test("a form that is behind catches up, and sends only what was changed in it", async () => {
  const { page, context } = await newPage(browser);
  const team = await twoProjects(page);
  const cam = unique("Cam Lee");
  addMember(team, "person", cam, subjectOf(cam), { projects: "CHE" });
  await openPerson(page, team, cam);
  const id = page.url().split("/").at(-1);
  const path = `/workspaces/${team.slug}/people/${id}`;
  await page.getByRole("button", { name: /^Change role/ }).click();
  await page.getByRole("checkbox", { name: /Payroll/ }).check();
  assert.equal((await ask(page, "PATCH", path, { version: 1, role: "viewer" })).status, 200);
  await page.getByRole("button", { name: "Change their access" }).click();
  await page.getByText("access changed since you opened it. Nothing was saved.").waitFor();
  assert.ok(await page.getByRole("radio", { name: /^Viewer/ }).isChecked(), "the form still shows the role as it was");
  assert.ok(!(await page.getByRole("checkbox", { name: /Payroll/ }).isChecked()), "a choice made about something else is still made");
  const sent = page.waitForRequest((r) => r.method() === "PATCH");
  await page.getByRole("checkbox", { name: /Payroll/ }).check();
  await page.getByRole("button", { name: "Change their access" }).click();
  assert.deepEqual((await sent).postDataJSON(), { version: 2, all_projects: false, projects: ["CHE", "PAY"] });
  await page.locator("#result").waitFor();
  const now = (await ask(page, "GET", `/workspaces/${team.slug}/people`)).body.people.find((p) => p.id === id);
  assert.deepEqual([now.role, now.projects], ["viewer", ["CHE", "PAY"]]);
  await context.close();
});

test("the history of somebody's access is read a page at a time", async () => {
  const { page, context } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Olive Owner"));
  const cam = unique("Cam Lee");
  addMember(team, "person", cam, subjectOf(cam));
  await openPerson(page, team, cam);
  const path = `/workspaces/${team.slug}/people/${page.url().split("/").at(-1)}`;
  assert.equal(
    await page.evaluate(async (path) => {
      for (let v = 1; v <= 51; v++) {
        const res = await fetch(`/api/t${path}`, { method: "PATCH", headers: { "content-type": "application/json" }, body: JSON.stringify({ version: v, role: v % 2 ? "viewer" : "member" }) });
        if (!res.ok) return v;
      }
      return 0;
    }, path),
    0,
  );
  await page.reload();
  const entries = page.locator(".entry");
  await entries.first().waitFor();
  assert.equal(await entries.count(), 50);
  // Pressed twice before the first press is answered: read once, shown once.
  await page.route("**/history?*", async (r) => (await new Promise((ok) => setTimeout(ok, 300)), r.continue()));
  await page.getByRole("button", { name: "Show older changes" }).dblclick();
  await page.getByText(`added ${cam}`).waitFor();
  await page.waitForTimeout(500);
  assert.equal(await entries.count(), 52);
  assert.equal(await entries.nth(50).evaluate((e) => e === document.activeElement), true, "the keyboard is on the first change that was added");
  await page.locator('[role="status"]').filter({ hasText: "2 changes added to the list." }).waitFor({ state: "attached" });
  assert.equal(await page.getByRole("button", { name: "Show older changes" }).count(), 0);
  // One that cannot be read says so, and can be asked for again.
  await page.route("**/history", (r) => r.abort());
  await page.reload();
  await page.locator(".detail .err").waitFor();
  await page.unroute("**/history");
  await page.getByRole("button", { name: "Try again" }).click();
  await entries.first().waitFor();
  assert.equal(await entries.first().evaluate((e) => e === document.activeElement), true, "the keyboard is on the newest change");
  await context.close();
});

test("Escape does not throw away what was typed", async () => {
  const { page, context } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Olive Owner"));
  await page.goto(`${BASE}/w/${team.slug}/people/new`);
  const name = page.getByLabel("Name", { exact: true });
  await name.fill("Cam");
  await name.press("Escape");
  await page.waitForTimeout(150);
  assert.match(page.url(), /\/people\/new$/);
  assert.equal(await name.inputValue(), "Cam");
  // Nor does the link to the form that is open, or a look at somebody else.
  const steps = await page.evaluate(() => window.history.length);
  await page.getByRole("link", { name: "Add somebody" }).click();
  assert.equal(await page.evaluate(() => document.activeElement.id), "a-name", "the keyboard is on the form");
  assert.equal(await page.evaluate(() => window.history.length), steps, "an address was added to the browser's history");
  await page.locator(".list .row").first().click();
  await page.waitForURL(/\/people\/[0-9a-f-]{36}$/);
  await page.getByRole("link", { name: "Add somebody" }).click();
  assert.equal(await name.inputValue(), "Cam");
  await name.fill("");
  await name.press("Escape");
  await page.waitForURL(/\/people$/);

  const cam = unique("Cam Lee");
  addMember(team, "person", cam, subjectOf(cam));
  await openPerson(page, team, cam);
  await page.getByRole("button", { name: "Change role, projects or sign-in" }).click();
  const field = page.getByLabel("Sign-in identifier");
  for (const [what, edit, undo] of [
    ["a role", () => page.getByRole("radio", { name: /^Viewer/ }).check(), () => page.getByRole("radio", { name: /^Member/ }).check()],
    ["the projects", () => page.getByRole("radio", { name: /^Only the ones/ }).check(), () => page.getByRole("radio", { name: /^Every project/ }).check()],
    ["an identifier", () => field.fill("dev:other"), () => field.fill(subjectOf(cam))],
  ]) {
    await edit();
    await field.press("Escape");
    await page.waitForTimeout(150);
    assert.equal(await field.count(), 1, `Escape threw away ${what}`);
    await undo();
  }
  await field.press("Escape");
  await page.waitForURL(/\/people$/);
  await context.close();
});

// What the page says of somebody is the answer to the change itself. It does
// not wait for the rest to be read again, and does not follow to another page.
test("ended access is shown as ended, on that person's page alone", async () => {
  const { page, context } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Olive Owner"));
  const [cam, bo] = [unique("Cam Lee"), unique("Bo Diaz")];
  for (const who of [cam, bo]) addMember(team, "person", who, subjectOf(who));
  await openPerson(page, team, cam);
  await page.locator(".list .row").filter({ hasText: bo }).click();
  await page.getByRole("heading", { level: 2, name: bo }).waitFor();
  await page.route("**/people", (r) => r.abort());
  await page.getByRole("button", { name: "End access" }).click();
  await page.getByRole("button", { name: "End access" }).click();
  await page.locator("#result").filter({ hasText: "access has ended" }).waitFor();
  await page.getByText("Their access has ended.").waitFor();
  assert.equal(await page.getByRole("button", { name: "End access" }).count(), 0);
  await page.locator('section[aria-labelledby="g-ended"] .row').filter({ hasText: bo }).waitFor();
  await page.goBack();
  await page.getByRole("heading", { level: 2, name: cam }).waitFor();
  assert.equal(await page.locator("#result").count(), 0, "what was said of one person is on another's page");
  await context.close();
});

// The person comes in for the first time while an owner has the form open.
test("a form notices that the person has signed in", async () => {
  const { page, context } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Olive Owner"));
  const cam = unique("Cam Lee");
  addMember(team, "person", cam, subjectOf(cam));
  await openPerson(page, team, cam);
  await page.getByRole("button", { name: "Change role, projects or sign-in" }).click();
  await page.getByLabel("Sign-in identifier").fill("dev:somebody-else");
  await page.getByRole("radio", { name: /^Viewer/ }).check();
  const theirs = await newPage(browser);
  await signIn(theirs.page, cam);
  await theirs.page.waitForURL(/\/CHE$/);
  await theirs.context.close();
  await page.getByRole("button", { name: "Change their access" }).click();
  await page.getByText("so it stays theirs").waitFor();
  assert.equal(await page.getByLabel("Sign-in identifier").count(), 0);
  assert.equal(await page.getByText("They have not opened this workspace yet.").count(), 0);
  // The role that was chosen is still chosen, and goes through on its own.
  await page.getByRole("button", { name: "Change their access" }).click();
  await page.locator("#result").waitFor();
  await page.locator(".block .val").filter({ hasText: /^Viewer$/ }).first().waitFor();
  await context.close();
});

// Somebody is in the middle of a sentence when an owner takes from them what
// they need to save it. The words stay until their writer goes on.
test("what somebody is writing outlives the role, the project and the access they wrote it with", async () => {
  const { page, context } = await newPage(browser);
  const team = await twoProjects(page);
  const cam = unique("Cam Lee");
  addMember(team, "person", cam, subjectOf(cam));
  const theirs = await newPage(browser);
  const cams = theirs.page;
  await signIn(cams, cam);
  await cams.waitForURL(/\/CHE$/);
  const id = (await ask(page, "GET", `/workspaces/${team.slug}/people`)).body.people.find((p) => p.name === cam).id;
  let version = 0;
  const change = async (body) => assert.equal((await ask(page, "PATCH", `/workspaces/${team.slug}/people/${id}`, { version: ++version, ...body })).status, 200);
  const looks = () => cams.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  const lost = cams.locator("#lost");
  const onReason = () => cams.evaluate(() => document.activeElement.id);

  // A new issue, and the role.
  await cams.getByRole("link", { name: "Write an issue" }).click();
  await cams.getByLabel("Title").fill("Half a thought");
  await cams.getByLabel("Description").fill("And the other half");
  await change({ role: "viewer" });
  await looks();
  await lost.filter({ hasText: "Your role is now Viewer" }).waitFor();
  assert.equal(await onReason(), "lost", "the keyboard is on the reason");
  assert.equal(await cams.getByRole("link", { name: "Write an issue" }).count(), 0);
  // Sent all the same, it is refused, and still there.
  await cams.getByRole("button", { name: "Add it to Backlog" }).click();
  await looks();
  await cams.waitForTimeout(400);
  assert.equal(await cams.getByLabel("Title").inputValue(), "Half a thought");
  assert.equal(await cams.getByLabel("Description").inputValue(), "And the other half");
  // Given back in time, it is saved after all.
  await change({ role: "member" });
  await looks();
  await lost.waitFor({ state: "detached" });
  await change({ role: "viewer" });
  await looks();
  await lost.waitFor();
  await cams.getByRole("button", { name: "Go on without it" }).click();
  await cams.getByRole("heading", { level: 2, name: "You can read this project and not change it" }).waitFor();
  await cams.waitForFunction(() => document.activeElement.id === "pane-head");

  // A comment, sent before the page has noticed: refused, and given back.
  await change({ role: "member" });
  await looks();
  await cams.goto(`${BASE}${team.base}/CHE-1`);
  await cams.getByLabel("Add a comment").fill("I looked, and");
  await change({ role: "viewer" });
  await cams.getByRole("button", { name: "Comment", exact: true }).click();
  await lost.waitFor();
  assert.equal(await cams.getByLabel("Add a comment").inputValue(), "I looked, and");

  // The same for the text of an issue.
  await change({ role: "member" });
  await cams.reload();
  await cams.getByRole("button", { name: "Edit the title, description and criteria" }).click();
  await cams.getByLabel("Description").fill("Rewritten");
  await change({ role: "viewer" });
  await cams.getByRole("button", { name: "Save the text" }).click();
  await lost.waitFor();
  assert.equal(await cams.getByLabel("Description").inputValue(), "Rewritten");

  // The project, and then all access.
  await change({ role: "member" });
  for (const [body, why, to] of [
    [{ all_projects: false, projects: ["PAY"] }, "You can no longer open this project", /\/PAY$/],
    [{ ended: true }, "Your access to this workspace has ended", /\/start/],
  ]) {
    await cams.goto(`${BASE}/`);
    await cams.waitForURL(/\/(CHE|PAY)$/);
    await cams.locator(".list .row[data-key]").first().click();
    await cams.getByLabel("Add a comment").fill("In the middle of");
    await change(body);
    await looks();
    await lost.filter({ hasText: why }).waitFor();
    await cams.waitForTimeout(400);
    assert.equal(await cams.getByLabel("Add a comment").inputValue(), "In the middle of");
    await cams.getByRole("button", { name: "Go on without it" }).click();
    await cams.waitForURL(to);
  }
  await theirs.context.close();
  await context.close();
});

// Two answers about the reader's role, the first of them held up on the way.
test("an older answer about somebody's role does not replace a newer one", async () => {
  const { page, context } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Olive Owner"));
  const cam = unique("Cam Lee");
  addMember(team, "person", cam, subjectOf(cam), { role: "viewer" });
  const theirs = await newPage(browser);
  await signIn(theirs.page, cam);
  await theirs.page.getByText("You can read this project and not change it.").waitFor();
  const id = (await ask(page, "GET", `/workspaces/${team.slug}/people`)).body.people.find((p) => p.name === cam).id;
  const looks = () => theirs.page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  let first = true;
  let arrived;
  const late = new Promise((ok) => (arrived = ok));
  await theirs.page.route(new RegExp(`/api/t/workspaces/${team.slug}$`), async (r) => {
    if (!first) return r.continue();
    first = false;
    const old = await r.fetch();
    await new Promise((ok) => setTimeout(ok, 1500));
    await r.fulfill({ response: old });
    arrived();
  });
  await looks();
  await theirs.page.waitForTimeout(500);
  assert.equal((await ask(page, "PATCH", `/workspaces/${team.slug}/people/${id}`, { version: 1, role: "member" })).status, 200);
  await looks();
  await theirs.page.getByRole("link", { name: "Write an issue" }).waitFor();
  await late;
  await theirs.page.waitForTimeout(300);
  assert.equal(await theirs.page.getByRole("link", { name: "Write an issue" }).count(), 1);
  await theirs.context.close();
  await context.close();
});

// An open page learns what became of its reader the next time it looks.
test("a page that is open follows a change of role, and leaves when access ends", async () => {
  const { page, context } = await newPage(browser);
  const team = await twoProjects(page);
  const cam = unique("Cam Lee");
  addMember(team, "person", cam, subjectOf(cam));
  const theirs = await newPage(browser);
  await signIn(theirs.page, cam);
  await theirs.page.getByRole("link", { name: "Write an issue" }).waitFor();
  const id = (await ask(page, "GET", `/workspaces/${team.slug}/people`)).body.people.find((p) => p.name === cam).id;
  const change = async (body) => assert.equal((await ask(page, "PATCH", `/workspaces/${team.slug}/people/${id}`, body)).status, 200);
  const looks = () => theirs.page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));

  await page.goto(`${BASE}${team.base}/CHE-1`);
  await page.locator("#chg-holder").click();
  await page.getByLabel("Who should hold it").selectOption({ label: cam });
  await page.locator("form:has(#holder) button[type=submit]").click();
  await page.locator('[data-key="CHE-1"] .s').filter({ hasText: "Next for" }).waitFor();
  await change({ version: 1, role: "viewer" });
  await looks();
  await theirs.page.getByText("You can read this project and not change it.").waitFor();
  assert.equal(await theirs.page.getByRole("link", { name: "Write an issue" }).count(), 0);
  // What they hold stays with them, and everybody can see that it is stuck.
  await page.reload();
  await page.getByText(`${cam}, who can no longer work on it`).waitFor();
  await page.locator('[data-key="CHE-1"]').filter({ hasText: "who cannot work on it" }).waitFor();

  await change({ version: 2, all_projects: false, projects: ["PAY"] });
  await looks();
  await theirs.page.waitForURL(/\/PAY$/);
  await change({ version: 3, ended: true });
  await looks();
  await theirs.page.waitForURL(/\/start/);
  await theirs.context.close();
  await context.close();
});

test("what an agent proposed cannot be approved once the agent has lost access, and can be rejected", async () => {
  const { page, context } = await newPage(browser);
  const team = await twoProjects(page);
  const agent = await startAgent(team, "planner");
  try {
    await agent.ok("propose_change", { kind: "close", issue: "CHE-1", reason: "A duplicate." });
    await page.goto(BASE + team.base);
    await page.locator(".qr").filter({ hasText: "CHE-1" }).click();
    await page.getByRole("button", { name: "Reject with a note" }).waitFor();
    assert.equal(await page.locator(".detail .go").count(), 1, "it can be approved before");
    const id = (await ask(page, "GET", `/workspaces/${team.slug}/people`)).body.people.find((p) => p.name === "planner").id;
    assert.equal((await ask(page, "PATCH", `/workspaces/${team.slug}/people/${id}`, { version: 1, all_projects: false, projects: ["PAY"] })).status, 200);
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await page.getByText("planner can no longer open every project this is in").waitFor();
    assert.equal(await page.locator(".detail .go").count(), 0, "an approval that would be refused is offered");
    assert.equal((await ask(page, "PATCH", `/workspaces/${team.slug}/people/${id}`, { version: 2, ended: true })).status, 200);
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await page.getByText("access has ended, so it cannot be written.").waitFor();
    await page.getByRole("button", { name: "Reject with a note" }).click();
    await page.getByLabel(/do instead/).fill("No longer needed.");
    await page.getByRole("button", { name: "Reject and send" }).click();
    await page.locator(".detail .status-line").waitFor();
  } finally {
    agent.stop();
  }
  await context.close();
});
