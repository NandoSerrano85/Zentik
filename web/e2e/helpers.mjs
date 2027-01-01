// Shared by the end-to-end checks. They drive a real browser against a
// running web app and tracker (see scripts/e2e.sh), signed in through the
// development sign-in, and each makes its own workspace.

import assert from "node:assert/strict";
import { createHmac, randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";

import * as playwright from "playwright";

export const BASE = process.env.ZENTIK_WEB_URL ?? "http://127.0.0.1:3000";

const require = createRequire(import.meta.url);
const AXE = readFileSync(require.resolve("axe-core/axe.min.js"), "utf8");

// ZENTIK_E2E_BROWSER names another browser Playwright has: firefox, or webkit,
// which is Safari's engine. CI runs the pages before sign-in and open-pane.spec.mjs in both.
export async function launch() {
  const name = process.env.ZENTIK_E2E_BROWSER || "chromium";
  assert.ok(["chromium", "firefox", "webkit"].includes(name), `no browser called ${name}`);
  return playwright[name].launch();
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
  // The address changes a few milliseconds before the page it names is in,
  // and in between the document has no title. So the title is waited for; a
  // page that never gets one fails here.
  await page.waitForFunction(() => document.title !== "", null, { timeout: 5000 }).catch(() => assert.fail(`${page.url()} has no title`));
  await page.addScriptTag({ content: AXE });
  const found = await page.evaluate(async () => {
    const res = await window.axe.run(document, { runOnly: { type: "tag", values: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"] } });
    return res.violations.map((v) => `${v.id}: ${v.help} (${v.nodes.length}) ${v.nodes.slice(0, 3).map((n) => n.target.join(" ")).join(" | ")}`);
  });
  return found;
}

// ---- Agents -------------------------------------------------------------
//
// The inbox checks need agents. An agent reaches the tracker only through
// the MCP server, so each one here is a real MCP server process, spoken to
// over stdio as an agent's own client would. scripts/e2e.sh says where the
// server and its secret are; the approval service it started shares the
// same state.

import { spawn, execFileSync } from "node:child_process";
import { writeFileSync as write } from "node:fs";
import { join as path } from "node:path";
import { createInterface } from "node:readline";

const TOOLS = ["find_ready_issues", "search_issues", "get_issue", "claim_issue", "release_issue", "add_comment", "submit_for_review", "ask_person", "propose_change", "check_change"];

function need(name) {
  const value = process.env[name];
  if (!value) throw new Error(`${name} is not set: run these checks with scripts/e2e.sh`);
  return value;
}

// Signs in as a new person (an approver, as the maker of a workspace is),
// sets up a workspace, and returns what the other helpers need.
export async function freshTeamAs(page, name, project = "Checkout") {
  await page.goto(`${BASE}/sign-in`);
  await page.getByLabel("Your name").fill(name);
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForURL(/\/start/);
  await page.getByLabel("Team name").fill(unique("Team"));
  await page.getByLabel("Project name").fill(project);
  await page.getByRole("button", { name: "Create the workspace" }).click();
  await page.waitForURL(/\/w\/[^/]+\/[A-Z]+$/);
  const base = new URL(page.url()).pathname;
  return { base, slug: base.split("/")[2], subject: `dev:${name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "")}` };
}

// Adds a member the way an operator does, which is the only way for an
// agent. What they may do and open is always said: --projects takes keys, or
// "all".
export function addMember(team, kind, name, subject, { role = "member", projects = "all" } = {}) {
  execFileSync(
    need("ZENTIK_E2E_TRACKER_BIN"),
    ["add-member", "--workspace", team.slug, "--as", team.subject, "--kind", kind, "--name", name, "--subject", subject, ...(kind === "person" ? ["--role", role] : []), "--projects", projects],
    { stdio: "pipe" },
  );
}

// Adds an agent to the team and starts its MCP server. Returns a way to
// call its tools; `ok` fails the test when the server refuses.
export async function startAgent(team, name, projects = "all") {
  const subject = `agent:${Math.random().toString(36).slice(2, 12)}`;
  addMember(team, "agent", name, subject, { projects });
  const dir = need("ZENTIK_E2E_MCP_DIR");
  const scopes = path(dir, `scopes-${subject.slice(6)}.toml`);
  write(
    scopes,
    `[users.agent]\nsubject = "${subject}"\nservice = true\ntools = [${TOOLS.map((t) => `"${t}"`).join(", ")}]\nassignment_groups = []\nmay_add_work_notes = false\nmay_set_states = []\n\n` +
      "[limits]\ncalls_per_minute = 600\nall_users_calls_per_minute = 6000\npending_change_minutes = 10\napproval_token_minutes = 5\nsearch_cursor_minutes = 10\n",
  );
  const child = spawn(need("ZENTIK_E2E_MCP_BIN"), ["serve"], {
    stdio: ["pipe", "pipe", "pipe"],
    env: {
      PATH: process.env.PATH,
      HOME: dir,
      TICKET_MCP_BACKEND: "tracker",
      TICKET_MCP_USER: "agent",
      TICKET_MCP_SCOPES: scopes,
      TICKET_MCP_STATE: path(dir, "state.sqlite"),
      TICKET_MCP_TRACKER_URL: need("ZENTIK_TRACKER_URL"),
      TICKET_MCP_TRACKER_SECRET_FILE: path(dir, "secret"),
    },
  });
  let log = "";
  child.stderr.on("data", (d) => (log += d));
  const waiting = new Map();
  createInterface({ input: child.stdout }).on("line", (line) => {
    try {
      const message = JSON.parse(line);
      waiting.get(message.id)?.(message);
      waiting.delete(message.id);
    } catch {
      /* not a message */
    }
  });
  let next = 0;
  const request = (method, params) =>
    new Promise((resolve, reject) => {
      const id = ++next;
      const timer = setTimeout(() => reject(new Error(`the MCP server did not answer ${method}: ${log}`)), 10_000);
      waiting.set(id, (m) => (clearTimeout(timer), resolve(m)));
      child.stdin.write(`${JSON.stringify({ jsonrpc: "2.0", id, method, params })}\n`);
    });
  await request("initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "zentik-e2e", version: "1" } });
  child.stdin.write(`${JSON.stringify({ jsonrpc: "2.0", method: "notifications/initialized" })}\n`);
  const call = async (tool, args = {}) => {
    const { result } = await request("tools/call", { name: tool, arguments: args });
    return { refused: result?.isError === true, said: (result?.content ?? []).map((c) => c.text).join("") };
  };
  return {
    name,
    call,
    async ok(tool, args) {
      const got = await call(tool, args);
      if (got.refused) throw new Error(`${name} was refused ${tool}: ${got.said}`);
      return JSON.parse(got.said);
    },
    stop: () => child.kill(),
  };
}

// Stops the MCP server's approval service, as an outage would, and starts it
// again the way scripts/e2e.sh did. The process id is kept in a file so the
// script stops whichever one is running at the end.
const approvalsPid = () => path(need("ZENTIK_E2E_MCP_DIR"), "approvals.pid");
const approvalsUp = async () => {
  try {
    return (await fetch(`${need("ZENTIK_APPROVALS_URL")}/healthz`)).ok;
  } catch {
    return false;
  }
};
async function until(want, what) {
  for (let i = 0; i < 100; i++) {
    if ((await approvalsUp()) === want) return;
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(what);
}

export async function stopApprovals() {
  process.kill(Number(readFileSync(approvalsPid(), "utf8")));
  await until(false, "the approval service did not stop");
}

export async function startApprovals() {
  const dir = need("ZENTIK_E2E_MCP_DIR");
  const child = spawn(need("ZENTIK_E2E_MCP_BIN"), ["approvals", "--port", need("ZENTIK_E2E_APPROVALS_PORT")], {
    stdio: "ignore",
    detached: true,
    env: {
      PATH: process.env.PATH,
      HOME: dir,
      TICKET_MCP_BACKEND: "tracker",
      TICKET_MCP_SCOPES: path(dir, "limits.toml"),
      TICKET_MCP_STATE: path(dir, "state.sqlite"),
      TICKET_MCP_TRACKER_URL: need("ZENTIK_TRACKER_URL"),
      TICKET_MCP_TRACKER_SECRET_FILE: path(dir, "secret"),
    },
  });
  child.unref();
  write(approvalsPid(), String(child.pid));
  await until(true, "the approval service did not start again");
}

// Links the team's project to a repository the way an operator does, and
// returns the address GitHub would deliver to, as the command prints it.
export function linkRepository(team, repository) {
  const project = team.base.split("/")[3];
  const said = execFileSync(need("ZENTIK_E2E_TRACKER_BIN"), ["link-repository", "--workspace", team.slug, "--as", team.subject, "--project", project, "--repository", repository], { encoding: "utf8" });
  const address = /(\/v1\/github\/[0-9a-f-]{36})/.exec(said);
  assert.ok(address, `link-repository printed no address: ${said}`);
  // Each workspace has a webhook secret of its own, which the operator
  // gives GitHub. It is read here as they would read it.
  const secret = execFileSync(need("ZENTIK_E2E_TRACKER_BIN"), ["webhook-secret", "--workspace", team.slug, "--as", team.subject], { encoding: "utf8" }).trim();
  return { url: need("ZENTIK_TRACKER_URL") + address[1], secret };
}

// Sends one delivery as GitHub would: signed with the workspace's secret.
export async function deliver(address, event, payload) {
  const body = JSON.stringify(payload);
  const response = await fetch(address.url, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-GitHub-Event": event,
      "X-GitHub-Delivery": randomUUID(),
      "X-Hub-Signature-256": "sha256=" + createHmac("sha256", address.secret).update(body).digest("hex"),
    },
    body,
  });
  const said = await response.text();
  assert.equal(response.status, 200, `the delivery was refused: ${said}`);
  return JSON.parse(said).changed;
}
