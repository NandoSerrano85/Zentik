import assert from "node:assert/strict";
import { test } from "node:test";

import { fromThisMachine, tokenSafeURL } from "../lib/local.ts";

const req = (h: Record<string, string>) => (name: string) => h[name] ?? null;

test("the development sign-in answers this machine", () => {
  const local: Record<string, string>[] = [
    { host: "127.0.0.1:3000" },
    { host: "localhost:3000" },
    { host: "localhost" },
    { host: "[::1]:3000" },
    // What Next.js adds itself for a direct connection.
    { host: "127.0.0.1:3000", "x-forwarded-host": "127.0.0.1:3000", "x-forwarded-for": "127.0.0.1" },
    { host: "localhost:3000", "x-forwarded-host": "localhost:3000", "x-forwarded-for": "::1" },
    { host: "localhost:3000", "x-forwarded-for": "::ffff:127.0.0.1" },
  ];
  for (const h of local) {
    assert.equal(fromThisMachine(req(h)), true, JSON.stringify(h));
  }
});

test("and nobody else", () => {
  const others: Record<string, string>[] = [
    {},
    { host: "" },
    { host: "zentik.example.com" },
    { host: "zentik.example.com:443" },
    { host: "10.0.0.4:3000" },
    { host: "192.168.1.20:3000" },
    { host: "0.0.0.0:3000" },
    { host: "127.0.0.1.example.com" },
    { host: "localhost.example.com:3000" },
    { host: "[2001:db8::1]:3000" },
    // Passed on by a proxy.
    { host: "127.0.0.1:3000", "x-forwarded-for": "203.0.113.9" },
    { host: "127.0.0.1:3000", "x-forwarded-for": "203.0.113.9, 127.0.0.1" },
    { host: "127.0.0.1:3000", "x-forwarded-host": "zentik.example.com" },
    { host: "127.0.0.1:3000", "x-real-ip": "203.0.113.9" },
    { host: "127.0.0.1:3000", forwarded: "for=203.0.113.9" },
    { host: "localhost:3000", via: "1.1 proxy" },
  ];
  for (const h of others) {
    assert.equal(fromThisMachine(req(h)), false, JSON.stringify(h));
  }
});

test("a person's token goes only to https, or to http on this machine", () => {
  assert.equal(tokenSafeURL("https://approvals.example.com/"), "https://approvals.example.com");
  assert.equal(tokenSafeURL("http://127.0.0.1:8001"), "http://127.0.0.1:8001");
  assert.equal(tokenSafeURL("http://localhost:8001/"), "http://localhost:8001");
  assert.equal(tokenSafeURL("http://[::1]:8001"), "http://[::1]:8001");
  for (const bad of ["http://approvals.example.com", "http://10.0.0.5:8001", "http://127.0.0.1.example.com", "http://localhost.example.com:8001", "ftp://127.0.0.1", "//127.0.0.1", "127.0.0.1:8001", "https://user:pw@example.com", "https://example.com/?next=x", "", "not an address"]) {
    assert.equal(tokenSafeURL(bad), null, bad);
  }
});
