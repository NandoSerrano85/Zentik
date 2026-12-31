// Members and GitHub: an approver adds a person, chooses their role, links
// the project to its repository and sets up the webhook, all from the web
// app. What the screen says is then used: the person signs in at the
// address given, and a delivery made from the values shown is taken.

import assert from "node:assert/strict";
import { after, before, test } from "node:test";

import { BASE, addMember, deliver, freshTeamAs, launch, newPage, unique, violations, writeIssue } from "./helpers.mjs";

let browser;
before(async () => (browser = await launch()));
after(async () => browser?.close());

const clean = async (page, what) => assert.deepEqual(await violations(page), [], `${what} has accessibility violations`);
const subjectOf = (name) => `dev:${name.toLowerCase().replace(/[^a-z0-9]+/g, "-")}`;
const people = (page) => page.locator(".people li").allInnerTexts().then((all) => all.map((t) => t.split("\n").slice(-2).join(", ")));

async function signInAs(viewport, name, address) {
  const other = await newPage(browser, viewport);
  await other.page.goto(`${BASE}/sign-in`);
  await other.page.getByLabel("Your name").fill(name);
  await other.page.getByRole("button", { name: "Sign in" }).click();
  await other.page.waitForURL(/\/w\//);
  await other.page.goto(address);
  return other;
}

// Nothing is wider than the screen, and nothing to press is under 44 px on
// a phone.
async function fits(page, what, phone) {
  const wide = await page.evaluate(() => {
    const pane = document.querySelector(".detail");
    return Math.max(document.documentElement.scrollWidth - document.documentElement.clientWidth, pane.scrollWidth - pane.clientWidth);
  });
  assert.equal(wide, 0, `${what} scrolls sideways by ${wide} px`);
  if (!phone) return;
  const small = await page.evaluate(() =>
    [...document.querySelectorAll(".detail button, .detail input:not([type=radio]), .detail .choice")].filter((el) => el.checkVisibility() && el.getBoundingClientRect().height < 44).map((el) => el.textContent || el.id),
  );
  assert.deepEqual(small, [], `${what} has controls under 44 px`);
}

for (const [size, viewport] of [["desktop", { width: 1440, height: 1000 }], ["tablet", { width: 834, height: 1112 }], ["phone", { width: 390, height: 844 }], ["narrowest", { width: 320, height: 640 }]]) {
  test(`members and GitHub, ${size}`, async () => {
    const phone = viewport.width <= 760;
    const { page, context, errors } = await newPage(browser, viewport);
    const lead = unique("Lead");
    const team = await freshTeamAs(page, lead);
    const issue = await writeIssue(page, "Retry failed webhooks", { ready: true });
    await page.getByRole("button", { name: "Start it" }).click();
    if (phone) await page.getByRole("button", { name: "Back to the list" }).click();
    addMember(team, "agent", "builder-1", `agent:${unique("x").replace(" ", "")}`);
    await page.reload();

    await page.getByRole("link", { name: "Members and GitHub" }).click();
    await page.getByRole("heading", { level: 3, name: "Add a person" }).waitFor();
    assert.equal(new URL(page.url()).pathname, `${team.base}/settings`);
    assert.equal(await page.title(), "Members and GitHub · Checkout · Zentik");
    assert.deepEqual(await people(page), [`${lead} (you), Approver`, "builder-1, Agent"]);
    await clean(page, "members and GitHub");
    await fits(page, "members and GitHub", phone);

    // Mistakes are said beside the field, and add nobody.
    const [bo, cy] = [unique("Bo"), unique("Cy")];
    const add = page.getByRole("button", { name: /^Add as / });
    await add.click();
    await page.getByText("Give them a name.").waitFor();
    await page.getByLabel("Name", { exact: true }).fill(bo);
    await add.click();
    await page.getByText("Give their sign-in ID.").waitFor();
    await page.getByLabel("Sign-in ID").fill(team.subject);
    await add.click();
    await page.getByText("Someone in this workspace already has that sign-in.").waitFor();
    assert.equal(await page.evaluate(() => document.activeElement.id), "p-subject", "the keyboard is on the field at fault");
    await clean(page, "adding a person, refused");

    // One member, one approver.
    await page.getByLabel("Sign-in ID").fill(subjectOf(bo));
    await page.getByRole("button", { name: "Add as a member" }).click();
    await page.getByText(`${bo} was added as a member.`).waitFor();
    const address = await page.locator(".status-line .whole").innerText();
    assert.equal(address, `${BASE}${team.base}`);
    await clean(page, "a person, added");
    await fits(page, "a person, added", phone);
    await page.getByLabel("Name", { exact: true }).fill(cy);
    await page.getByLabel("Sign-in ID").fill(subjectOf(cy));
    await page.getByLabel(/^Approver:/).check();
    await page.getByRole("button", { name: "Add as an approver" }).click();
    await page.getByText(`${cy} was added as an approver.`).waitFor();
    assert.deepEqual(await people(page), [`${bo}, Member`, `${cy}, Approver`, `${lead} (you), Approver`, "builder-1, Agent"]);

    // The repository: a mistake, the link, and the webhook to set up.
    await page.getByRole("button", { name: "Link the repository" }).click();
    await page.locator("#g-repo-err").waitFor();
    await page.getByLabel("Repository").fill("https://github.com/acme/checkout");
    await page.getByRole("button", { name: "Link the repository" }).click();
    await page.getByText("Give the repository as owner/name").waitFor();
    await clean(page, "linking a repository, refused");
    await page.getByLabel("Repository").fill("Acme/Checkout");
    await page.getByRole("button", { name: "Link the repository" }).click();
    await page.getByText("Checkout takes pull requests from acme/checkout.").first().waitFor();
    assert.equal(await page.getByText(/^[0-9a-f]{64}$/).count(), 0, "the secret is shown before anyone asked for it");
    await page.getByRole("button", { name: "Show the secret" }).click();
    const secret = await page.locator("td .whole").filter({ hasText: /^[0-9a-f]{64}$/ }).innerText();
    await clean(page, "a linked project, with its webhook");
    await fits(page, "a linked project, with its webhook", phone);

    // The values on the screen are the ones that work.
    const url = await page.locator("tr", { hasText: "Payload URL" }).locator("td").innerText();
    const opened = {
      action: "opened",
      pull_request: { number: 3, state: "open", merged: false, draft: false, title: `${issue}: retry`, body: null, updated_at: "2026-12-25T10:00:00Z", head: { ref: "retry", repo: { full_name: "acme/checkout" } } },
      repository: { full_name: "acme/checkout" },
      sender: { login: "octocat" },
    };
    assert.equal(await deliver({ url, secret }, "pull_request", opened), true);

    // The link is still there after a reload, and the secret is hidden.
    await page.reload();
    await page.getByText("Checkout takes pull requests from acme/checkout.").waitFor();
    assert.equal(await page.getByText(secret).count(), 0);

    // The member can work, and sees who to ask; no way to change anything.
    const member = await signInAs(viewport, bo, `${address}/settings`);
    await member.page.getByText("Only an approver can add people or link a repository.").waitFor();
    assert.equal(await member.page.locator(".detail button, .detail input").count(), 0);
    assert.ok(!(await member.page.content()).includes("/v1/github/"), "the page tells a member where GitHub delivers");
    await clean(member.page, "members and GitHub, for someone who is not an approver");
    await member.context.close();
    const approver = await signInAs(viewport, cy, `${address}/settings`);
    await approver.page.getByRole("button", { name: "Change the repository" }).waitFor();

    // Unlinking is a button of its own, and an empty field is not it.
    await approver.page.getByLabel("Repository").fill("");
    await approver.page.getByRole("button", { name: "Change the repository" }).click();
    await approver.page.locator("#g-repo-err").waitFor();
    await approver.page.getByRole("button", { name: "Unlink acme/checkout" }).click();
    await approver.page.getByText("Checkout is not linked to a repository.").waitFor();
    assert.equal(await approver.page.evaluate(() => document.activeElement.id), "g-repo", "the keyboard was lost with the button");
    assert.deepEqual(approver.errors, []);
    await approver.context.close();

    assert.deepEqual(errors.filter((e) => !/409|422/.test(e)), [], "the browser reported errors");
    await context.close();
  });
}

test("add a person and link a repository with the keyboard alone", async () => {
  const { page, context, errors } = await newPage(browser);
  const team = await freshTeamAs(page, unique("Lead"));
  const tabTo = async (name) => {
    for (let k = 0; k < 80; k++) {
      await page.keyboard.press("Tab");
      const f = await page.evaluate(() => {
        const el = document.activeElement;
        const s = getComputedStyle(el);
        return { name: (el.labels?.[0]?.textContent || el.textContent || "").trim(), visible: s.outlineStyle !== "none" && parseFloat(s.outlineWidth) >= 2 };
      });
      if (f.name.startsWith(name)) return assert.ok(f.visible, `the focus on “${name}” cannot be seen`);
    }
    assert.fail(`Tab never reached “${name}”`);
  };
  await tabTo("Members and GitHub");
  await page.keyboard.press("Enter");
  await page.getByRole("heading", { level: 3, name: "Add a person" }).waitFor();
  assert.equal(await page.evaluate(() => document.activeElement.id), "pane-head", "the keyboard follows the pane");
  const bo = unique("Bo");
  await tabTo("Name");
  await page.keyboard.type(bo);
  await tabTo("Sign-in ID");
  await page.keyboard.type(subjectOf(bo));
  await tabTo("Member:");
  await page.keyboard.press("ArrowDown");
  await tabTo("Add as an approver");
  await page.keyboard.press("Enter");
  await page.getByText(`${bo} was added as an approver.`).waitFor();
  await tabTo("Repository");
  await page.keyboard.type("acme/checkout");
  await page.keyboard.press("Enter");
  await page.getByText("Checkout takes pull requests from acme/checkout.").first().waitFor();
  await tabTo("Show the secret");
  await page.keyboard.press("Enter");
  await page.getByRole("button", { name: "Hide the secret" }).waitFor();
  await page.keyboard.press("Escape");
  await page.waitForURL(`${BASE}${team.base}`);
  assert.deepEqual(errors, []);
  await context.close();
});
