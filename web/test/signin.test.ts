import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { afterEach, test } from "node:test";

import { cookieOptions, devSignIn, idCookie, outCookie, pendingCookie, providerSignIn, secureCookies, sessionCookie, signDevToken } from "../lib/signin.ts";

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
const NAMES = [...Object.keys(PROVIDER), ...Object.keys(DEV), "ZENTIK_OIDC_ISSUR", "ZENTIK_INSECURE_COOKIE", "NODE_ENV"];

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
    // A slip of the hand in a name.
    { ...DEV, ZENTIK_OIDC_ISSUR: PROVIDER.ZENTIK_OIDC_ISSUER },
  ];
  for (const values of cases) {
    env(values);
    assert.equal(devSignIn(), false, JSON.stringify(Object.keys(values)));
    assert.throws(() => signDevToken("dev:ana", "Ana"), /dev sign-in is off/);
    // And the provider's sign-in is not on either: both set is a fault.
    assert.equal(providerSignIn().mode, "fault");
  }
});

const names = () => [sessionCookie(), idCookie(), outCookie(), pendingCookie()];

test("with a provider, every cookie is Secure, kept from scripts, and named so that no other site can plant it", () => {
  env(PROVIDER);
  assert.equal(providerSignIn().mode, "on");
  assert.deepEqual(cookieOptions(60), { httpOnly: true, sameSite: "lax", secure: true, path: "/", maxAge: 60 });
  // Removing a cookie carries the same marks, or a browser would not take it.
  assert.deepEqual(cookieOptions(0), { httpOnly: true, sameSite: "lax", secure: true, path: "/", maxAge: 0 });
  assert.deepEqual(names(), ["__Host-zentik_session", "__Host-zentik_id", "__Host-zentik_out", "__Host-zentik_signin"]);
  // Whatever else is set: this is not a thing a setting changes.
  const others: Record<string, string>[] = [{ NODE_ENV: "development" }, { NODE_ENV: "production" }, { ZENTIK_PUBLIC_URL: "http://127.0.0.1:3000" }];
  for (const more of others) {
    env({ ...PROVIDER, ...more });
    assert.equal(secureCookies(), true, JSON.stringify(more));
    assert.deepEqual(names(), ["__Host-zentik_session", "__Host-zentik_id", "__Host-zentik_out", "__Host-zentik_signin"], JSON.stringify(more));
  }
  // A set-up that is a fault sets no cookie worth having, and still no plain one.
  env({ ...PROVIDER, ZENTIK_INSECURE_COOKIE: "1" });
  assert.equal(providerSignIn().mode, "fault");
  assert.equal(secureCookies(), true);
  assert.equal(sessionCookie(), "__Host-zentik_session");
});

test("without a provider, cookies are as before", () => {
  env({ ...DEV, NODE_ENV: "production" });
  assert.equal(secureCookies(), true);
  assert.equal(sessionCookie(), "__Host-zentik_session");
  env({ ...DEV, NODE_ENV: "production", ZENTIK_INSECURE_COOKIE: "1" });
  assert.equal(secureCookies(), false);
  assert.deepEqual(names(), ["zentik_session", "zentik_id", "zentik_out", "zentik_signin"]);
  assert.deepEqual(cookieOptions(60), { httpOnly: true, sameSite: "lax", secure: false, path: "/", maxAge: 60 });
  env({ ...DEV, NODE_ENV: "development" });
  assert.equal(secureCookies(), false);
  assert.equal(sessionCookie(), "zentik_session");
});
