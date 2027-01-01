// Every address this app answers, compared with a fixed list. Nobody can
// register, and the pages before sign-in are few on purpose: a new page or
// route fails here until someone adds it to the list and says who may
// reach it.

import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const app = fileURLToPath(new URL("../app", import.meta.url));

const WITHOUT_SIGN_IN = ["healthz/route.ts", "join/page.tsx", "page.tsx", "register/page.tsx", "sign-in/callback/route.ts", "sign-in/page.tsx", "sign-in/passkey/[step]/route.ts", "sign-in/start/route.ts"];
const SIGNED_IN = ["api/a/[workspace]/proposals/[[...rest]]/route.ts", "api/t/[...path]/route.ts", "start/page.tsx", "w/[workspace]/[project]/[[...rest]]/page.tsx", "w/[workspace]/people/[[...rest]]/page.tsx"];

test("the app answers these addresses and no others", () => {
  const found = readdirSync(app, { recursive: true, encoding: "utf8" })
    .map((f) => f.replaceAll("\\", "/"))
    .filter((f) => /(^|\/)(page|route)\.[a-z]+$/.test(f));
  assert.deepEqual(found.sort(), [...WITHOUT_SIGN_IN, ...SIGNED_IN].sort());
});

// A server action can be called from any page, so it is an address too.
test("the app has these server actions and no others", () => {
  const root = fileURLToPath(new URL("..", import.meta.url));
  const files = ["app", "components", "lib"].flatMap((d) => readdirSync(`${root}/${d}`, { recursive: true, encoding: "utf8" }).map((f) => `${d}/${f}`)).filter((f) => /\.tsx?$/.test(f));
  assert.deepEqual(files.filter((f) => /^\s*["']use server["']/m.test(readFileSync(`${root}/${f}`, "utf8"))), ["app/actions.ts"]);
  const actions = [...readFileSync(`${app}/actions.ts`, "utf8").matchAll(/^export (?:async function|function|const) (\w+)/gm)].map((m) => m[1]);
  assert.deepEqual(actions.sort(), ["setUp", "signIn", "signOut"].sort());
});
