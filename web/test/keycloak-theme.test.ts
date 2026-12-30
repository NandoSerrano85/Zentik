// Zentik's look for Keycloak's pages lives in deploy/keycloak/theme, away
// from this app and its stylesheet. These hold the two together, and hold
// the theme to being only a look.

import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const theme = fileURLToPath(new URL("../../deploy/keycloak/theme/zentik/login/", import.meta.url));
const read = (path: string) => readFileSync(theme + path, "utf8");
const css = read("resources/css/zentik.css");
const ours = readFileSync(new URL("../app/globals.css", import.meta.url), "utf8");
const messages = Object.fromEntries(
  read("messages/messages_en.properties")
    .split("\n")
    .filter((l) => l && !l.startsWith("#"))
    .map((l) => [l.slice(0, l.indexOf("=")), l.slice(l.indexOf("=") + 1)]),
);

// Every value a token is given anywhere, in order: the first is for a desk,
// the next for a narrow screen.
const values = (sheet: string, name: string) => [...sheet.matchAll(new RegExp(`--${name}:\\s*([^;]+);`, "g"))].map((m) => m[1]!.trim());

test("Keycloak's pages use the values this app's stylesheet does", () => {
  const names = [...new Set([...css.matchAll(/^\s*--(?!pf-)([a-z0-9-]+):/gm)].map((m) => m[1]!))];
  assert.ok(names.length >= 15, `only ${names.length} tokens were found`);
  for (const name of names) {
    const [there, here] = [values(css, name), values(ours, name)];
    assert.ok(here.length > 0, `--${name} is not one of this app's`);
    assert.deepEqual(there, here.slice(0, there.length), `--${name}`);
  }
  // A colour is a token or it is not there.
  const body = css.slice(css.indexOf("}", css.indexOf(":root")));
  assert.deepEqual(body.match(/#[0-9a-f]{3,8}\b(?=[;\s,)])|\brgba?\(|\bhsla?\(/gi) ?? [], []);
  assert.doesNotMatch(css, /amber/, "amber means a person is needed, and nothing here is that");
});

test("Keycloak's pages use this app's typeface, from the same files", () => {
  const files = readdirSync(`${theme}resources/fonts`).filter((f) => f.endsWith(".woff2"));
  assert.deepEqual(files.sort(), [400, 500, 600].map((w) => `fira-sans-latin-${w}-normal.woff2`));
  const pack = new URL("../node_modules/@fontsource/fira-sans/", import.meta.url);
  for (const f of files) {
    assert.ok(readFileSync(`${theme}resources/fonts/${f}`).equals(readFileSync(new URL(`files/${f}`, pack))), f);
    assert.ok(css.includes(`url("../fonts/${f}")`), `${f} is not used`);
  }
  assert.equal(read("resources/fonts/LICENSE"), readFileSync(new URL("LICENSE", pack), "utf8"));
});

test("the words beside Keycloak's pages are those beside this app's sign-in", () => {
  const plain = (text: string) => text.replace(/<[^>]+>/g, " ").replace(/\s+/g, " ").trim();
  const front = readFileSync(new URL("../components/Front.tsx", import.meta.url), "utf8");
  const about = plain(front.slice(front.indexOf("<>", front.indexOf("function AboutZentik")) + 2, front.indexOf("</>")));
  const footer = read("footer.ftl");
  assert.ok(about.length > 100);
  assert.equal(plain(footer.slice(footer.indexOf('<div class="zk-side">'), footer.indexOf("</div>"))), about);
});

// Keycloak's templates carry its form fields, its tokens and its fixes. A
// copy of one here would keep the old one after an update.
test("the theme holds no copy of a page of Keycloak's, and loads nothing from elsewhere", () => {
  const files = readdirSync(theme, { recursive: true, encoding: "utf8" }).map((f) => f.replaceAll("\\", "/")).filter((f) => /\.[a-z0-9]+$/.test(f) && !f.endsWith(".woff2"));
  assert.deepEqual(files.sort(), ["footer.ftl", "messages/messages_en.properties", "resources/css/zentik.css", "resources/js/zentik.js", "theme.properties"]);
  for (const f of files) assert.doesNotMatch(read(f), /(https?:)?\/\/[a-z0-9-]+\.[a-z]/i, f);
  assert.match(read("theme.properties"), /^parent=keycloak\.v2$/m);
  // Every link is to Zentik's own address, and to a page it has.
  assert.deepEqual([...read("footer.ftl").matchAll(/href="([^"]*)"/g)].map((m) => m[1]).sort(), ["", "register", "sign-in"].map((p) => `\${properties.zentikUrl}/${p}`));
  assert.doesNotMatch(read("resources/js/zentik.js"), /\.value\b|fetch|XMLHttp|sendBeacon|submit|cookie|localStorage|innerHTML|import/, "the script reads no field and sends nothing");
});

test("an account locked for a while looks the same as a wrong password", () => {
  assert.ok(messages.invalidUserMessage);
  assert.equal(messages.accountTemporarilyDisabledMessage, messages.invalidUserMessage);
  assert.ok(messages.invalidTotpMessage);
  assert.equal(messages.accountTemporarilyDisabledMessageTotp, messages.invalidTotpMessage);
});

test("a new realm is given the theme", () => {
  assert.equal(JSON.parse(readFileSync(new URL("../../deploy/keycloak/zentik-realm.json", import.meta.url), "utf8")).loginTheme, "zentik");
});
