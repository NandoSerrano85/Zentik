import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { afterEach, test } from "node:test";

import { cookieOptions, devSignIn, providerSignIn, secureCookies, signDevToken } from "../lib/signin.ts";

// Made up at run time; nothing here is a real secret.
const secret = (salt: string) => createHash("sha256").update(`${salt}-${process.pid}-${Date.now()}`).digest("hex");
const PROVIDER = {
  ZENTIK_OIDC_ISSUER: "https://idp.example.com/",
  ZENTIK_OIDC_CLIENT_ID: "client-abc",
  ZENTIK_OIDC_CLIENT_SECRET: secret("client"),
  ZENTIK_OIDC_AUDIENCE: "https://zentik.example.com/api",
  ZENTIK_PUBLIC_URL: "https://zentik.example.com",
};
const DEV = { ZENTIK_DEV_SIGNIN: "1", ZENTIK_DEV_AUTH_SECRET: secret("dev") };
const NAMES = [...Object.keys(PROVIDER), ...Object.keys(DEV), "ZENTIK_INSECURE_COOKIE", "NODE_ENV"];

const kept = Object.fromEntries(NAMES.map((n) => [n, process.env[n]]));
function env(values: Record<string, string>) {
  const all = process.env as Record<string, string | undefined>;
  for (const n of NAMES) delete all[n];
  Object.assign(all, values);
}
afterEach(() => env(Object.fromEntries(Object.entries(kept).filter(([, v]) => v !== undefined)) as Record<string, string>));

test("the development sign-in works alone", () => {
  env(DEV);
  assert.equal(devSignIn(), true);
  assert.equal(signDevToken("dev:ana", "Ana").split(".").length, 3);
  env({ ...DEV, ZENTIK_DEV_AUTH_SECRET: "short" });
  assert.equal(devSignIn(), false);
  env({ ZENTIK_DEV_AUTH_SECRET: DEV.ZENTIK_DEV_AUTH_SECRET });
  assert.equal(devSignIn(), false);
});

test("any setting for a provider turns the development sign-in off, a wrong one included", () => {
  const cases: Record<string, string>[] = [
    { ...DEV, ...PROVIDER },
    { ...DEV, ZENTIK_OIDC_ISSUER: PROVIDER.ZENTIK_OIDC_ISSUER },
    { ...DEV, ZENTIK_OIDC_AUDIENCE: "x" },
    { ...DEV, ZENTIK_OIDC_CLIENT_ID: "x" },
    { ...DEV, ZENTIK_OIDC_CLIENT_SECRET: "x" },
    { ...DEV, ...PROVIDER, ZENTIK_OIDC_ISSUER: "http://idp.example.com/" },
  ];
  for (const values of cases) {
    env(values);
    assert.equal(devSignIn(), false, JSON.stringify(Object.keys(values)));
    assert.throws(() => signDevToken("dev:ana", "Ana"), /dev sign-in is off/);
    // And the provider's sign-in is not on either: both set is a fault.
    assert.equal(providerSignIn().mode, "fault");
  }
});

test("cookies are kept from scripts, and from plain http wherever the app is public", () => {
  env(PROVIDER);
  assert.equal(providerSignIn().mode, "on");
  assert.deepEqual(cookieOptions(60), { httpOnly: true, sameSite: "lax", secure: true, path: "/", maxAge: 60 });
  assert.deepEqual(cookieOptions(600, "/sign-in"), { httpOnly: true, sameSite: "lax", secure: true, path: "/sign-in", maxAge: 600 });
  // With a provider the answer follows the public address and nothing else.
  env({ ...PROVIDER, NODE_ENV: "development" });
  assert.equal(secureCookies(), true);
  env({ ...PROVIDER, ZENTIK_PUBLIC_URL: "http://127.0.0.1:3000", NODE_ENV: "production" });
  assert.equal(secureCookies(), false);
  // Without one, as before: secure in production unless told otherwise.
  env({ ...DEV, NODE_ENV: "production" });
  assert.equal(secureCookies(), true);
  env({ ...DEV, NODE_ENV: "production", ZENTIK_INSECURE_COOKIE: "1" });
  assert.equal(secureCookies(), false);
});
