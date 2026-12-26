// The colours in the stylesheet, checked against WCAG 2.2 AA: 4.5:1 for
// text, 3:1 for the edge of a control and for the focus ring. The automated
// browser check covers text only, so the edges are held here.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

const css = readFileSync(new URL("../app/globals.css", import.meta.url), "utf8");
const root = css.slice(css.indexOf(":root"), css.indexOf("}", css.indexOf(":root")));
const token = Object.fromEntries([...root.matchAll(/--([a-z0-9-]+):\s*(#[0-9a-f]{6})\b/gi)].map((m) => [m[1]!, m[2]!]));

function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(token[a]!), luminance(token[b]!)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
}

test("the stylesheet names the colours this test reads", () => {
  for (const name of ["ground", "paper", "ink", "ink-2", "rule-control", "focus", "blocked", "pass"]) {
    assert.match(token[name] ?? "", /^#[0-9a-f]{6}$/i, `--${name} is missing`);
  }
});

test("text is 4.5:1 or more on both sheets", () => {
  for (const ink of ["ink", "ink-2", "blocked", "pass"]) {
    for (const sheet of ["paper", "ground"]) {
      assert.ok(contrast(ink, sheet) >= 4.5, `${ink} on ${sheet} is ${contrast(ink, sheet).toFixed(2)}:1`);
    }
  }
});

// Amber carries ink text: the count, a chip, a proposed line and a question.
test("text on amber and on the amber wash is 4.5:1 or more", () => {
  for (const band of ["amber", "amber-wash", "band"]) {
    assert.ok(contrast("ink", band) >= 4.5, `ink on ${band} is ${contrast("ink", band).toFixed(2)}:1`);
  }
  assert.ok(contrast("ink-2", "band") >= 4.5, `ink-2 on band is ${contrast("ink-2", "band").toFixed(2)}:1`);
  // Nothing sets a lighter ink on amber: every rule with an amber ground names ink, or no colour at all.
  const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({ selector: m[1]!.trim(), body: m[2]! }));
  const amber = rules.filter((r) => /background:\s*var\(--amber(-wash)?\)/.test(r.body));
  assert.ok(amber.length >= 4, "found no amber grounds to check");
  for (const r of amber) assert.doesNotMatch(r.body, /(^|[;\s])color:\s*var\(--(?!ink\))/, `${r.selector} sets a colour other than ink on amber`);
});

// The Amber Rule: amber is only for what waits on a person.
test("amber appears only on what waits on a person", () => {
  const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({ selector: m[1]!.trim().split("\n").pop()!.trim(), body: m[2]! }));
  const allowed = /^(\.needs \.count|\.qr \.what \.nx|\.chip|\.ln\.pend|\.ln\.pend \.g|\.ask|from)$/;
  for (const r of rules.filter((x) => /--amber/.test(x.body) && !x.selector.startsWith(":root"))) {
    assert.match(r.selector, allowed, `${r.selector} uses amber`);
  }
});

test("the edge of a field and the focus ring are 3:1 or more on both sheets", () => {
  for (const edge of ["rule-control", "focus", "ink"]) {
    for (const sheet of ["paper", "ground"]) {
      assert.ok(contrast(edge, sheet) >= 3, `${edge} on ${sheet} is ${contrast(edge, sheet).toFixed(2)}:1`);
    }
  }
});

test("every field takes its border from the control colour", () => {
  const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({ selector: m[1]!.trim(), body: m[2]! }));
  const fields = rules.filter((r) => /(^|[\s,])\.(input|textarea|select)\b|\.find input/.test(r.selector) && /\bborder:/.test(r.body));
  assert.ok(fields.length >= 2, "found no field borders to check");
  for (const r of fields) {
    assert.match(r.body, /border:\s*1px solid var\(--(rule-control|blocked)\)/, `${r.selector} has another border`);
  }
});
