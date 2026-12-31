// Zentik's look for Keycloak's pages lives in deploy/keycloak/theme, away
// from this app and its stylesheet. These hold the two together, and hold
// the theme to being only a look.

import assert from "node:assert/strict";
import { createHash } from "node:crypto";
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
  // A colour is one of those tokens or it is not there, in whatever way it is
  // written: what can hold one holds a token, a size or one of these words.
  const plain = new Set(["none", "transparent", "solid", "dashed", "inset", "no-repeat", "linear-gradient", "min", "underline", "unset", "graytext", "!important", "light"]);
  const rules = css.replace(/\/\*[^]*?\*\//g, "").replace(/^\s*--(?!pf-)[a-z0-9-]+:[^;]+;/gm, "");
  const odd = [...rules.matchAll(/(?<=[{;]\s*)([a-z-][a-z0-9-]*)\s*:\s*([^;{}]+)(?=[;}])/gi)]
    .filter(([, name]) => /^--|color|background|border|outline|shadow|fill|stroke|filter|blend|decoration|emphasis|image|mask|^content$|^all$/i.test(name!))
    .filter(([, , value]) => value!.replace(/var\(--[a-z0-9-]+\)/g, " ").replace(/"[^"]*"/g, (text) => (text === '""' ? " " : text)).split(/[\s,()/]+/).some((word) => word && !/^-?[\d.]+(px|%|em)?$/.test(word) && !plain.has(word.toLowerCase())))
    .map(([, name, value]) => `${name}: ${value}`);
  assert.deepEqual(odd, []);
  assert.doesNotMatch(css, /amber/, "amber means a person is needed, and nothing here is that");
});

test("Keycloak's pages use this app's typeface, from the same files", () => {
  const files = readdirSync(`${theme}resources/fonts`).filter((f) => f.endsWith(".woff2"));
  const wanted = [400, 500, 600].flatMap((w) => ["latin", "latin-ext"].map((letters) => [w, letters, `fira-sans-${letters}-${w}-normal.woff2`] as const));
  assert.deepEqual(files.sort(), wanted.map(([, , f]) => f).sort());
  const pack = new URL("../node_modules/@fontsource/fira-sans/", import.meta.url);
  for (const f of files) {
    assert.ok(readFileSync(`${theme}resources/fonts/${f}`).equals(readFileSync(new URL(`files/${f}`, pack))), f);
  }
  // These are all the stylesheet loads, each at an address that changes with
  // the file: browsers keep them for 30 days too.
  const marked = wanted.map(([, , f]) => `url("../fonts/${f}?v=${createHash("sha256").update(readFileSync(`${theme}resources/fonts/${f}`)).digest("hex").slice(0, 12)}")`);
  assert.deepEqual(css.match(/url\([^)]*\)/gi), marked, "zentik.css: if the typeface was updated on purpose, write each file's new ?v= there");
  assert.doesNotMatch(css, /@import|image-set|src\(/i);
  // And which letters each file is for, as the package says.
  const range = (text: string) => text.match(/unicode-range:\s*([^;]+);/)?.[1]!.replace(/\s/g, "");
  const faces = css.match(/@font-face \{[^}]*\}/g)!;
  assert.equal(faces.length, wanted.length);
  for (const [at, [w, letters]] of wanted.entries()) {
    const theirs = readFileSync(new URL(`${w}.css`, pack), "utf8");
    assert.ok(range(faces[at]!));
    assert.equal(range(faces[at]!), range(theirs.slice(theirs.indexOf(`/* fira-sans-${letters}-${w}-normal */`))), `${letters} ${w}`);
    assert.match(faces[at]!, new RegExp(`font-weight: ${w};`));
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
  // And the links under the form, with where they lead.
  const links = (text: string, base: string) => [...text.matchAll(/<a\b[^>]*href="([^"]*)"[^>]*>([^<]*)<\/a>/g)].map((m) => [m[1]!.replace(base, ""), plain(m[2]!)]);
  const page = readFileSync(new URL("../app/sign-in/page.tsx", import.meta.url), "utf8");
  const here = links(page.slice(page.indexOf('<nav className="more"')), "");
  assert.equal(here.length, 2);
  assert.deepEqual(links(footer.slice(footer.indexOf('== "login"'), footer.indexOf("<#elseif")), "${properties.zentikUrl}"), here);
});

// Keycloak's templates carry its form fields, its tokens and its fixes. A
// copy of one here would keep the old one after an update.
test("the theme holds no copy of a page of Keycloak's, and loads nothing from elsewhere", () => {
  const files = readdirSync(theme, { recursive: true, encoding: "utf8" }).map((f) => f.replaceAll("\\", "/")).filter((f) => /\.[a-z0-9]+$/.test(f) && !f.endsWith(".woff2"));
  assert.deepEqual(files.sort(), ["footer.ftl", "messages/messages_en.properties", "resources/css/zentik.css", "resources/js/zentik.js", "theme.properties"]);
  for (const f of files) assert.doesNotMatch(read(f), /\/\/\S|https?:/i, f);
  // Every setting, whole: another script, a stylesheet from somewhere else or
  // another address to link to is a change to this list. Browsers keep these
  // files for 30 days, so a new one needs a new address; and the script runs
  // where a password is typed, so no change to it goes unnoticed.
  const mark = (path: string) => `${path}?v=${createHash("sha256").update(readFileSync(`${theme}resources/${path}`)).digest("hex").slice(0, 12)}`;
  assert.deepEqual(
    read("theme.properties").split("\n").filter((l) => l && !l.startsWith("#")),
    ["parent=keycloak.v2", "import=common/keycloak", `styles=css/styles.css ${mark("css/zentik.css")}`, `scripts=${mark("js/zentik.js")}`, "darkMode=false", "zentikUrl=${env.ZENTIK_PUBLIC_URL}"],
    "theme.properties: if you changed the stylesheet or the script on purpose, write its new ?v= there",
  );
  // The footer is words and links, and runs nothing.
  assert.doesNotMatch(read("footer.ftl"), /<script|<iframe|<img|<style|\son[a-z]+\s*=|javascript:|\?no_esc|\?eval|\?interpret|\?new/i);
  assert.deepEqual([...read("footer.ftl").matchAll(/\$\{([^}]*)\}/g)].map((m) => m[1]), Array(4).fill("properties.zentikUrl"));
  // Every link is to Zentik's own address, and to a page it has.
  assert.deepEqual([...read("footer.ftl").matchAll(/href="([^"]*)"/g)].map((m) => m[1]).sort(), ["", "", "register", "sign-in"].map((p) => `\${properties.zentikUrl}/${p}`));
  // This finds an honest mistake. It cannot prove that a script sends
  // nothing; that takes somebody reading the script, which its ?v= asks for.
  assert.doesNotMatch(read("resources/js/zentik.js"), /\.value\b|fetch|XMLHttp|sendBeacon|submit|cookie|Storage|innerHTML|import|\.src\b|\.href\b|location|window\.open|\.style\b/, "the script has no use for these");
});

// scripts/e2e-keycloak.sh asks the same of Keycloak's own file, so that one
// it adds later is not missed.
test("an account that is locked, for a while or for good, looks the same as a wrong password", () => {
  assert.ok(messages.invalidUserMessage);
  assert.ok(messages.invalidTotpMessage);
  for (const how of ["Temporarily", "Permanently"]) {
    assert.equal(messages[`account${how}DisabledMessage`], messages.invalidUserMessage);
    assert.equal(messages[`account${how}DisabledMessageTotp`], messages.invalidTotpMessage);
  }
});

// Keycloak reads a lone ' as the start of a quotation and drops it, so that
// "didn't" is shown as "didnt".
test("no message holds an apostrophe that would vanish", () => {
  assert.ok(Object.keys(messages).length > 40);
  for (const [key, text] of Object.entries(messages)) assert.doesNotMatch(text.replaceAll("''", ""), /'/, `${key}: write '' for '`);
});

test("a new realm is given the theme", () => {
  assert.equal(JSON.parse(readFileSync(new URL("../../deploy/keycloak/zentik-realm.json", import.meta.url), "utf8")).loginTheme, "zentik");
});
