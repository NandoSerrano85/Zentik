// Shared by the end-to-end checks. They drive a real browser against a
// running web app and tracker (see scripts/e2e.sh), signed in through the
// development sign-in, and each makes its own workspace.

import { readFileSync } from "node:fs";
import { createRequire } from "node:module";

import { chromium } from "playwright";

export const BASE = process.env.ZENTIK_WEB_URL ?? "http://127.0.0.1:3000";

const require = createRequire(import.meta.url);
const AXE = readFileSync(require.resolve("axe-core/axe.min.js"), "utf8");

export async function launch() {
  return chromium.launch();
}

export function unique(prefix) {
  return `${prefix} ${Math.random().toString(36).slice(2, 8)}`;
}

// A page that fails the test on any error the browser reports.
export async function newPage(browser, viewport = { width: 1440, height: 1000 }) {
  const context = await browser.newContext({ viewport });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(String(e)));
  page.on("console", (m) => {
    if (m.type() === "error") errors.push(m.text());
  });
  return { page, context, errors };
}

// Signs in as a new person and sets up a workspace with one project, using
// the screens a new team would use.
export async function freshTeam(page, project = "Checkout") {
  await page.goto(`${BASE}/sign-in`);
  await page.getByLabel("Your name").fill(unique("Tester"));
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForURL(/\/start/);
  await page.getByLabel("Team name").fill(unique("Team"));
  await page.getByLabel("Project name").fill(project);
  await page.getByRole("button", { name: "Create the workspace" }).click();
  await page.waitForURL(/\/w\/[^/]+\/[A-Z]+$/);
  return new URL(page.url()).pathname;
}

export async function writeIssue(page, title, fields = {}) {
  await page.getByRole("link", { name: "Write an issue" }).click();
  await page.getByLabel("Title").fill(title);
  if (fields.description) await page.getByLabel("Description").fill(fields.description);
  if (fields.criteria) await page.getByLabel("Acceptance criteria").fill(fields.criteria);
  if (fields.priority) await page.getByLabel("Priority").selectOption({ label: fields.priority });
  if (fields.ready) await page.getByLabel(/^Ready,/).check();
  await page.getByRole("button", { name: /^Add it to/ }).click();
  await page.getByRole("heading", { level: 2, name: title }).waitFor();
  return new URL(page.url()).pathname.split("/").pop();
}

// Runs axe-core against the page as it stands and returns what it found,
// as short readable lines. WCAG 2.2 AA is the target the design sets.
export async function violations(page) {
  await page.addScriptTag({ content: AXE });
  const found = await page.evaluate(async () => {
    const res = await window.axe.run(document, { runOnly: { type: "tag", values: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"] } });
    return res.violations.map((v) => `${v.id}: ${v.help} (${v.nodes.length}) ${v.nodes.slice(0, 3).map((n) => n.target.join(" ")).join(" | ")}`);
  });
  return found;
}
