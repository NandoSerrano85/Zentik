import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { test } from "node:test";

import {
  MAX_TOKEN,
  afterSignOut,
  begin,
  cleanName,
  discover,
  finish,
  nameOf,
  readPending,
  readSettings,
  redirectURI,
  signOutURL,
  type Endpoints,
  type Fetcher,
  type Settings,
} from "../lib/oidc.ts";

// Every value here is invented, and the secret is made up at run time.
const SECRET = createHash("sha256").update(`oidc-test-${process.pid}-${Date.now()}`).digest("hex");
const ISSUER = "https://zentik-test.eu.example-idp.com/";
const ENV = {
  ZENTIK_OIDC_ISSUER: ISSUER,
  ZENTIK_OIDC_CLIENT_ID: "client-abc",
  ZENTIK_OIDC_CLIENT_SECRET: SECRET,
  ZENTIK_OIDC_AUDIENCE: "https://zentik.example.com/api",
  ZENTIK_PUBLIC_URL: "https://zentik.example.com",
};
const S: Settings = { issuer: ISSUER, clientId: "client-abc", clientSecret: SECRET, audience: ENV.ZENTIK_OIDC_AUDIENCE, publicURL: "https://zentik.example.com" };
const E: Endpoints = {
  authorization: `${ISSUER}authorize`,
  token: `${ISSUER}oauth/token`,
  userinfo: `${ISSUER}userinfo`,
  endSession: `${ISSUER}oidc/logout`,
};
const DOC = {
  issuer: ISSUER,
  authorization_endpoint: E.authorization,
  token_endpoint: E.token,
  userinfo_endpoint: E.userinfo,
  end_session_endpoint: E.endSession,
  code_challenge_methods_supported: ["S256", "plain"],
};

interface Call {
  url: string;
  init: RequestInit;
}
// A provider that answers every request the same way and remembers what it
// was asked.
function answering(body: unknown, status = 200): { fetcher: Fetcher; calls: Call[] } {
  const calls: Call[] = [];
  const fetcher: Fetcher = async (url, init) => {
    calls.push({ url, init: init ?? {} });
    return new Response(typeof body === "string" ? body : JSON.stringify(body), { status });
  };
  return { fetcher, calls };
}
// Three base64url parts, as a signed token has, put together here from
// plain words so that no file holds anything shaped like a credential.
const tokenLike = (...parts: string[]) => parts.map((part) => Buffer.from(part).toString("base64url")).join(".");
const TOKEN = tokenLike("head", "body", "sig");
const ID_TOKEN = tokenLike("id", "token", "sig");
// An address with a login written into it, put together here so that no
// file holds anything shaped like a password.
const withLogin = (rest: string) => `https://${["someone", "something"].join(":")}@${rest}`;
const GOOD = { access_token: TOKEN, token_type: "Bearer", expires_in: 3600, id_token: ID_TOKEN };

test("sign-in through a provider is off until it is asked for", () => {
  assert.deepEqual(readSettings({}), { mode: "off" });
  assert.deepEqual(readSettings({ ZENTIK_PUBLIC_URL: "https://zentik.example.com", ZENTIK_DEV_SIGNIN: "1" }), { mode: "off" });
  assert.deepEqual(readSettings({ ZENTIK_OIDC_ISSUER: "  " }), { mode: "off" });
});

test("all five settings turn it on", () => {
  assert.deepEqual(readSettings(ENV), { mode: "on", settings: S });
  // The issuer is kept letter for letter, final slash included: the
  // provider's tokens and its own description are compared against it.
  const bare = readSettings({ ...ENV, ZENTIK_OIDC_ISSUER: "https://idp.example.com" });
  assert.equal(bare.mode === "on" && bare.settings.issuer, "https://idp.example.com");
  const local = readSettings({ ...ENV, ZENTIK_OIDC_ISSUER: "http://127.0.0.1:9000", ZENTIK_PUBLIC_URL: "http://localhost:3000/" });
  assert.equal(local.mode === "on" && local.settings.publicURL, "http://localhost:3000");
});

test("a half-made or unsafe set-up is a fault, and never falls back", () => {
  const faults: [string, Record<string, string | undefined>, RegExp][] = [
    ["no secret", { ...ENV, ZENTIK_OIDC_CLIENT_SECRET: undefined }, /needs ZENTIK_OIDC_CLIENT_SECRET/],
    ["no audience", { ...ENV, ZENTIK_OIDC_AUDIENCE: "" }, /needs ZENTIK_OIDC_AUDIENCE/],
    ["no client", { ...ENV, ZENTIK_OIDC_CLIENT_ID: "" }, /needs ZENTIK_OIDC_CLIENT_ID/],
    ["no issuer", { ...ENV, ZENTIK_OIDC_ISSUER: "" }, /needs ZENTIK_OIDC_ISSUER/],
    ["no public address", { ...ENV, ZENTIK_PUBLIC_URL: "" }, /needs ZENTIK_PUBLIC_URL/],
    ["only the issuer", { ZENTIK_OIDC_ISSUER: ISSUER }, /needs ZENTIK_OIDC_CLIENT_ID, ZENTIK_OIDC_CLIENT_SECRET, ZENTIK_OIDC_AUDIENCE, ZENTIK_PUBLIC_URL/],
    ["with the development sign-in", { ...ENV, ZENTIK_DEV_SIGNIN: "1" }, /Choose one/],
    ["with insecure cookies", { ...ENV, ZENTIK_INSECURE_COOKIE: "1" }, /ZENTIK_INSECURE_COOKIE/],
    ["issuer over plain http", { ...ENV, ZENTIK_OIDC_ISSUER: "http://idp.example.com/" }, /ZENTIK_OIDC_ISSUER must be an https address/],
    ["issuer with a login in it", { ...ENV, ZENTIK_OIDC_ISSUER: withLogin("idp.example.com/") }, /ZENTIK_OIDC_ISSUER/],
    ["issuer that is not an address", { ...ENV, ZENTIK_OIDC_ISSUER: "idp.example.com" }, /ZENTIK_OIDC_ISSUER/],
    ["public address over plain http", { ...ENV, ZENTIK_PUBLIC_URL: "http://zentik.example.com" }, /ZENTIK_PUBLIC_URL/],
    ["public address with a path", { ...ENV, ZENTIK_PUBLIC_URL: "https://example.com/zentik" }, /ZENTIK_PUBLIC_URL/],
    ["public address with a query", { ...ENV, ZENTIK_PUBLIC_URL: "https://example.com/?a=1" }, /ZENTIK_PUBLIC_URL/],
    ["a short secret", { ...ENV, ZENTIK_OIDC_CLIENT_SECRET: "x".repeat(31) }, /at least 32 characters/],
    ["a setting with a line break", { ...ENV, ZENTIK_OIDC_CLIENT_ID: "abc\ndef" }, /ZENTIK_OIDC_CLIENT_ID is not a value/],
    ["a setting far too long", { ...ENV, ZENTIK_OIDC_AUDIENCE: "a".repeat(301) }, /ZENTIK_OIDC_AUDIENCE is not a value/],
  ];
  for (const [name, env, says] of faults) {
    const got = readSettings(env);
    assert.equal(got.mode, "fault", name);
    assert.match(got.mode === "fault" ? got.fault : "", says, name);
    // A fault never repeats the secret.
    assert.ok(!(got.mode === "fault" && got.fault.includes(SECRET)), name);
  }
});

test("the provider's description is read once, without following a redirect", async () => {
  const { fetcher, calls } = answering(DOC);
  assert.deepEqual(await discover(S, fetcher), E);
  assert.equal(calls.length, 1);
  assert.equal(calls[0]!.url, "https://zentik-test.eu.example-idp.com/.well-known/openid-configuration");
  assert.equal(calls[0]!.init.redirect, "error");
  assert.ok(calls[0]!.init.signal, "the request has a time limit");
  // Addresses that are optional may be absent.
  const { userinfo_endpoint: _u, end_session_endpoint: _e, code_challenge_methods_supported: _c, ...least } = DOC;
  assert.deepEqual(await discover(S, answering(least).fetcher), { ...E, userinfo: null, endSession: null });
});

test("a description that is not this provider's, or not safe, is not used", async () => {
  const bad: [string, unknown, number?][] = [
    ["another issuer", { ...DOC, issuer: "https://elsewhere.example.com/" }],
    ["the issuer without its final slash", { ...DOC, issuer: ISSUER.slice(0, -1) }],
    ["no issuer", { ...DOC, issuer: undefined }],
    ["sign-in page over plain http", { ...DOC, authorization_endpoint: "http://idp.example.com/authorize" }],
    ["a script for a sign-in page", { ...DOC, authorization_endpoint: "javascript:alert(1)" }],
    ["token address over plain http", { ...DOC, token_endpoint: "http://idp.example.com/token" }],
    ["token address with a login in it", { ...DOC, token_endpoint: withLogin("idp.example.com/token") }],
    ["no token address", { ...DOC, token_endpoint: undefined }],
    ["a token address that is not text", { ...DOC, token_endpoint: 7 }],
    ["an address far too long", { ...DOC, token_endpoint: `https://idp.example.com/${"a".repeat(2000)}` }],
    ["no S256", { ...DOC, code_challenge_methods_supported: ["plain"] }],
    ["S256 list that is not a list", { ...DOC, code_challenge_methods_supported: "S256" }],
    ["a bad optional address", { ...DOC, userinfo_endpoint: "http://idp.example.com/userinfo" }],
    ["a bad sign-out address", { ...DOC, end_session_endpoint: "ftp://idp.example.com/out" }],
    ["an error status", DOC, 500],
    ["not JSON", "<html>"],
    ["a list", [DOC]],
    ["null", "null"],
    ["more than it should ever be", { ...DOC, padding: "x".repeat(70_000) }],
  ];
  for (const [name, body, status] of bad) {
    assert.equal(await discover(S, answering(body, status ?? 200).fetcher), null, name);
  }
  const down: Fetcher = async () => {
    throw new Error("no route");
  };
  assert.equal(await discover(S, down), null, "unreachable");
});

test("a sign-in begins with a fresh state and a PKCE challenge", () => {
  const { url, cookie } = begin(S, E);
  const pending = readPending(cookie);
  assert.ok(pending);
  const u = new URL(url);
  assert.equal(`${u.origin}${u.pathname}`, E.authorization);
  const q = Object.fromEntries(u.searchParams);
  assert.deepEqual(q, {
    response_type: "code",
    client_id: "client-abc",
    redirect_uri: "https://zentik.example.com/sign-in/callback",
    scope: "openid profile",
    audience: "https://zentik.example.com/api",
    state: pending.state,
    code_challenge: createHash("sha256").update(pending.verifier).digest("base64url"),
    code_challenge_method: "S256",
  });
  // The verifier stays in the cookie; the secret is not in the address.
  assert.ok(!url.includes(pending.verifier));
  assert.ok(!url.includes(SECRET));
  assert.notEqual(begin(S, E).cookie, cookie);
  assert.equal(redirectURI(S), "https://zentik.example.com/sign-in/callback");
});

test("only a cookie this app wrote counts as a sign-in in progress", () => {
  const a = "A".repeat(43);
  assert.deepEqual(readPending(`${a}.${a}`), { state: a, verifier: a });
  for (const bad of [undefined, null, "", "x.y", `${a}.${a}.`, `${a}.${a.slice(1)}`, `${a} .${a}`, `${a}.${"!".repeat(43)}`, "a".repeat(5000)]) {
    assert.equal(readPending(bad), null, String(bad).slice(0, 40));
  }
});

test("the code is traded for a token with the verifier and the secret", async () => {
  const { cookie } = begin(S, E);
  const pending = readPending(cookie)!;
  const { fetcher, calls } = answering(GOOD);
  const got = await finish(S, E, { code: "the-code", state: pending.state, error: null }, cookie, fetcher);
  assert.deepEqual(got, { ok: true, token: TOKEN, seconds: 3600, idToken: GOOD.id_token });
  assert.equal(calls.length, 1);
  assert.equal(calls[0]!.url, E.token);
  assert.equal(calls[0]!.init.method, "POST");
  assert.equal(calls[0]!.init.redirect, "error");
  assert.deepEqual(Object.fromEntries(new URLSearchParams(String(calls[0]!.init.body))), {
    grant_type: "authorization_code",
    code: "the-code",
    redirect_uri: "https://zentik.example.com/sign-in/callback",
    client_id: "client-abc",
    client_secret: SECRET,
    code_verifier: pending.verifier,
  });
});

test("an answer that does not match this browser's sign-in asks the provider nothing", async () => {
  const { cookie } = begin(S, E);
  const pending = readPending(cookie)!;
  const other = readPending(begin(S, E).cookie)!;
  const cases: [string, { code: string | null; state: string | null; error: string | null }, string | undefined][] = [
    ["no cookie", { code: "c", state: pending.state, error: null }, undefined],
    ["a cookie this app did not write", { code: "c", state: pending.state, error: null }, "junk"],
    ["no state", { code: "c", state: null, error: null }, cookie],
    ["another sign-in's state", { code: "c", state: other.state, error: null }, cookie],
    ["the verifier offered as the state", { code: "c", state: pending.verifier, error: null }, cookie],
    ["a state with one letter changed", { code: "c", state: `${pending.state.slice(0, -1)}${pending.state.endsWith("A") ? "B" : "A"}`, error: null }, cookie],
    ["a very long state", { code: "c", state: "s".repeat(5000), error: null }, cookie],
    // An error is believed no sooner than a code is.
    ["an error with another state", { code: null, state: other.state, error: "access_denied" }, cookie],
    ["an error with no state", { code: null, state: null, error: "access_denied" }, cookie],
  ];
  for (const [name, back, jar] of cases) {
    const { fetcher, calls } = answering(GOOD);
    assert.deepEqual(await finish(S, E, back, jar, fetcher), { ok: false, problem: "restart" }, name);
    assert.equal(calls.length, 0, name);
  }
});

test("what the provider says went wrong is sorted, never repeated", async () => {
  const { cookie } = begin(S, E);
  const state = readPending(cookie)!.state;
  const { fetcher, calls } = answering(GOOD);
  assert.deepEqual(await finish(S, E, { code: null, state, error: "access_denied" }, cookie, fetcher), { ok: false, problem: "stopped" });
  assert.deepEqual(await finish(S, E, { code: null, state, error: "<script>alert(1)</script>" }, cookie, fetcher), { ok: false, problem: "provider" });
  // An error wins over a code sent with it.
  assert.deepEqual(await finish(S, E, { code: "c", state, error: "server_error" }, cookie, fetcher), { ok: false, problem: "provider" });
  assert.deepEqual(await finish(S, E, { code: null, state, error: null }, cookie, fetcher), { ok: false, problem: "provider" });
  assert.deepEqual(await finish(S, E, { code: "", state, error: null }, cookie, fetcher), { ok: false, problem: "provider" });
  assert.deepEqual(await finish(S, E, { code: "c".repeat(2049), state, error: null }, cookie, fetcher), { ok: false, problem: "provider" });
  assert.equal(calls.length, 0);
});

test("only a token the tracker could check starts a session", async () => {
  const { cookie } = begin(S, E);
  const back = { code: "c", state: readPending(cookie)!.state, error: null };
  const bad: [string, unknown, number?][] = [
    ["the provider refused the code", { error: "invalid_grant" }, 403],
    ["a 200 with an error in it", { error: "invalid_grant" }],
    ["a token under an error status", GOOD, 403],
    ["no token", { ...GOOD, access_token: undefined }],
    ["a token that is not text", { ...GOOD, access_token: { a: 1 } }],
    // What a provider gives when it was not told which API the token is for.
    ["an opaque token", { ...GOOD, access_token: "kq3J9fZ0opaque" }],
    ["a token in five parts", { ...GOOD, access_token: "a.b.c.d.e" }],
    ["a token with a line break", { ...GOOD, access_token: "a.b.c\nset-cookie: x=y" }],
    ["a token with a semicolon", { ...GOOD, access_token: "a.b.c; Path=/" }],
    ["a token too long for a cookie", { ...GOOD, access_token: `a.b.${"c".repeat(MAX_TOKEN)}` }],
    ["another kind of token", { ...GOOD, token_type: "DPoP" }],
    ["no kind of token", { ...GOOD, token_type: undefined }],
    ["no lifetime", { ...GOOD, expires_in: undefined }],
    ["a lifetime that is text", { ...GOOD, expires_in: "3600" }],
    ["a lifetime of seconds", { ...GOOD, expires_in: 5 }],
    ["a lifetime below zero", { ...GOOD, expires_in: -1 }],
    ["not JSON", "<html>"],
    ["more than it should ever be", { ...GOOD, padding: "x".repeat(70_000) }],
  ];
  for (const [name, body, status] of bad) {
    assert.deepEqual(await finish(S, E, back, cookie, answering(body, status ?? 200).fetcher), { ok: false, problem: "provider" }, name);
  }
  const down: Fetcher = async () => {
    throw new Error("no route");
  };
  assert.deepEqual(await finish(S, E, back, cookie, down), { ok: false, problem: "provider" }, "unreachable");
});

test("a session lasts no longer than the token, and never more than 12 hours", async () => {
  const { cookie } = begin(S, E);
  const back = { code: "c", state: readPending(cookie)!.state, error: null };
  const seconds = async (expires_in: number) => {
    const got = await finish(S, E, back, cookie, answering({ ...GOOD, expires_in }).fetcher);
    return got.ok ? got.seconds : null;
  };
  assert.equal(await seconds(600.9), 600);
  assert.equal(await seconds(86_400), 43_200);
  assert.equal(await seconds(1e12), 43_200);
  // The ID token is optional, and one too long to keep is dropped.
  for (const id_token of [undefined, 7, "opaque", `a.b.${"c".repeat(MAX_TOKEN)}`]) {
    const got = await finish(S, E, back, cookie, answering({ ...GOOD, id_token }).fetcher);
    assert.equal(got.ok && got.idToken, "", String(id_token).slice(0, 20));
  }
});

test("a name from the provider is made safe to show", () => {
  assert.equal(cleanName("  Ana   Reyes "), "Ana Reyes");
  assert.equal(cleanName("Ana\nReyes\t(admin)"), "Ana Reyes (admin)");
  assert.equal(cleanName("Ana\u202eseyeR\u200b\u0000"), "Ana seyeR");
  assert.equal([...cleanName("é".repeat(200))].length, 80);
  assert.equal(cleanName("😀".repeat(81)), "😀".repeat(80));
  for (const not of [undefined, null, 7, {}, ["Ana"], "", "   ", "\u200b"]) assert.equal(cleanName(not), "");
});

test("the provider is asked for a name with the person's own token", async () => {
  const { fetcher, calls } = answering({ sub: "idp|1", name: " Ana  Reyes ", nickname: "ana" });
  assert.equal(await nameOf(E, TOKEN, fetcher), "Ana Reyes");
  assert.equal(calls[0]!.url, E.userinfo);
  assert.equal(new Headers(calls[0]!.init.headers).get("authorization"), `Bearer ${TOKEN}`);
  assert.equal(calls[0]!.init.redirect, "error");
  assert.equal(await nameOf(E, TOKEN, answering({ nickname: "ana" }).fetcher), "ana");
  assert.equal(await nameOf(E, TOKEN, answering({ name: 7, preferred_username: "ana.r" }).fetcher), "ana.r");
  assert.equal(await nameOf(E, TOKEN, answering({ name: "Ana" }, 401).fetcher), "");
  assert.equal(await nameOf(E, TOKEN, answering("<html>").fetcher), "");
  const none = answering({ name: "Ana" });
  assert.equal(await nameOf({ ...E, userinfo: null }, TOKEN, none.fetcher), "");
  assert.equal(none.calls.length, 0);
});

test("signing out sends the person to the provider's own sign-out", () => {
  const url = new URL(signOutURL(S, E, ID_TOKEN)!);
  assert.equal(`${url.origin}${url.pathname}`, E.endSession);
  assert.deepEqual(Object.fromEntries(url.searchParams), {
    id_token_hint: ID_TOKEN,
    client_id: "client-abc",
    post_logout_redirect_uri: "https://zentik.example.com/sign-in",
  });
  assert.equal(afterSignOut(S), "https://zentik.example.com/sign-in");
  // A cookie that is not an ID token is not passed on.
  for (const junk of ["", null, undefined, "not a token", "a.b.c&client_id=other", `a.b.${"c".repeat(MAX_TOKEN)}`]) {
    assert.equal(new URL(signOutURL(S, E, junk)!).searchParams.has("id_token_hint"), false, String(junk).slice(0, 20));
  }
  assert.equal(signOutURL(S, { ...E, endSession: null }, "a.b.c"), null);
});
