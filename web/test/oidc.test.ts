import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mock, test } from "node:test";

import {
  KEEP_BAD_MS,
  KEEP_GOOD_MS,
  MAX_SECONDS,
  MAX_TOKEN,
  TRADES_A_CALLER,
  TRADES_A_MINUTE,
  WAIT_MS,
  afterSignOut,
  begin,
  callerOf,
  cleanName,
  discover,
  finish,
  gate,
  keepSignOut,
  keptSignOut,
  nameOf,
  ownPage,
  readPending,
  readSettings,
  redirectURI,
  remembering,
  signOutAddress,
  signOutURL,
  trackerTakes,
  type Endpoints,
  type Fetcher,
  type Found,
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
  endSession: `${ISSUER}oidc/logout`,
  userinfo: `${ISSUER}userinfo`,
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
const down: Fetcher = async () => {
  throw new Error("no route");
};
// The provider's description, already read, and a count of how often it
// was asked for.
function known(found: Found = { ok: true, endpoints: E }) {
  const asked = { times: 0 };
  return {
    asked,
    endpoints: async () => {
      asked.times++;
      return found;
    },
  };
}

// Three base64url parts, as a signed token has, put together here from
// plain words so that no file holds anything shaped like a credential.
const tokenLike = (...parts: string[]) => parts.map((part) => Buffer.from(part).toString("base64url")).join(".");
const TOKEN = tokenLike("head", "body", "sig");
const ID_TOKEN = tokenLike("id", "token", "sig");
// An address with a login written into it, put together the same way.
const withLogin = (rest: string) => `https://${["someone", "something"].join(":")}@${rest}`;
const GOOD = { access_token: TOKEN, token_type: "Bearer", expires_in: 3600, id_token: ID_TOKEN };

// ---- settings -------------------------------------------------------------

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
  const local = readSettings({ ...ENV, ZENTIK_OIDC_ISSUER: "http://127.0.0.1:9000", ZENTIK_PUBLIC_URL: "http://localhost:3000/", ZENTIK_TRACKER_URL: "http://127.0.0.1:8080" });
  assert.equal(local.mode === "on" && local.settings.publicURL, "http://localhost:3000");
  assert.equal(readSettings({ ...ENV, ZENTIK_TRACKER_URL: "https://api.zentik.example.com" }).mode, "on");
});

test("a half-made or unsafe set-up is a fault, and never falls back", () => {
  const faults: [string, Record<string, string | undefined>, RegExp][] = [
    ["no secret", { ...ENV, ZENTIK_OIDC_CLIENT_SECRET: undefined }, /needs ZENTIK_OIDC_CLIENT_SECRET/],
    ["no audience", { ...ENV, ZENTIK_OIDC_AUDIENCE: "" }, /needs ZENTIK_OIDC_AUDIENCE/],
    ["no client", { ...ENV, ZENTIK_OIDC_CLIENT_ID: "" }, /needs ZENTIK_OIDC_CLIENT_ID/],
    ["no issuer", { ...ENV, ZENTIK_OIDC_ISSUER: "" }, /needs ZENTIK_OIDC_ISSUER/],
    ["no public address", { ...ENV, ZENTIK_PUBLIC_URL: "" }, /needs ZENTIK_PUBLIC_URL/],
    ["only the issuer", { ZENTIK_OIDC_ISSUER: ISSUER }, /needs ZENTIK_OIDC_CLIENT_ID, ZENTIK_OIDC_CLIENT_SECRET, ZENTIK_OIDC_AUDIENCE, ZENTIK_PUBLIC_URL/],
    // A slip of the hand in a name is still asking for a provider.
    ["a mistyped name alone", { ZENTIK_OIDC_ISSUR: ISSUER }, /ZENTIK_OIDC_ISSUR is not a setting Zentik has/],
    ["a mistyped name beside the development sign-in", { ZENTIK_OIDC_ISSUR: ISSUER, ZENTIK_DEV_SIGNIN: "1" }, /ZENTIK_OIDC_ISSUR/],
    ["a name Zentik does not have beside the five", { ...ENV, ZENTIK_OIDC_SCOPES: "openid" }, /ZENTIK_OIDC_SCOPES is not a setting/],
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
    // The tracker would then take an ID token as a pass to the API.
    ["the client ID given as the audience", { ...ENV, ZENTIK_OIDC_AUDIENCE: ENV.ZENTIK_OIDC_CLIENT_ID }, /ZENTIK_OIDC_AUDIENCE is this app's client ID/],
    ["a tracker reached over plain http", { ...ENV, ZENTIK_TRACKER_URL: "http://tracker.internal:8080" }, /ZENTIK_TRACKER_URL must be an https address/],
  ];
  for (const [name, env, says] of faults) {
    const got = readSettings(env);
    assert.equal(got.mode, "fault", name);
    assert.match(got.mode === "fault" ? got.fault : "", says, name);
    // A fault never repeats the secret.
    assert.ok(!(got.mode === "fault" && got.fault.includes(SECRET)), name);
  }
});

// ---- the provider's description ---------------------------------------------

test("the provider's description is read once, without following a redirect", async () => {
  const { fetcher, calls } = answering(DOC);
  assert.deepEqual(await discover(S, fetcher), { ok: true, endpoints: E });
  assert.equal(calls.length, 1);
  assert.equal(calls[0]!.url, "https://zentik-test.eu.example-idp.com/.well-known/openid-configuration");
  assert.equal(calls[0]!.init.redirect, "error");
  // The user-info address and the list of PKCE methods may be absent.
  const { userinfo_endpoint: _u, code_challenge_methods_supported: _c, ...least } = DOC;
  assert.deepEqual(await discover(S, answering(least).fetcher), { ok: true, endpoints: { ...E, userinfo: null } });
  // A provider on this machine may name addresses on this machine.
  const here = "http://127.0.0.1:9000/";
  const local = { ...DOC, issuer: here, authorization_endpoint: `${here}a`, token_endpoint: `${here}t`, end_session_endpoint: `${here}o`, userinfo_endpoint: `${here}u` };
  assert.equal((await discover({ ...S, issuer: here }, answering(local).fetcher)).ok, true);
});

test("a description that is not this provider's, or not safe, is not used, and trying again would not help", async () => {
  const unfit: [string, unknown, RegExp][] = [
    ["another issuer", { ...DOC, issuer: "https://elsewhere.example.com/" }, /names itself differently/],
    ["the issuer without its final slash", { ...DOC, issuer: ISSUER.slice(0, -1) }, /final slash/],
    ["no issuer", { ...DOC, issuer: undefined }, /names itself differently/],
    ["sign-in page over plain http", { ...DOC, authorization_endpoint: "http://idp.example.com/authorize" }, /not https/],
    ["a script for a sign-in page", { ...DOC, authorization_endpoint: "javascript:alert(1)" }, /not https/],
    ["token address over plain http", { ...DOC, token_endpoint: "http://idp.example.com/token" }, /not https/],
    // An https provider that names a port on this machine would be handed
    // the client secret there.
    ["token address on this machine", { ...DOC, token_endpoint: "http://127.0.0.1:6379/token" }, /not https/],
    ["sign-in page on this machine", { ...DOC, authorization_endpoint: "http://localhost:9000/authorize" }, /not https/],
    ["token address with a login in it", { ...DOC, token_endpoint: withLogin("idp.example.com/token") }, /not https/],
    ["no token address", { ...DOC, token_endpoint: undefined }, /not https/],
    ["a token address that is not text", { ...DOC, token_endpoint: 7 }, /not https/],
    ["an address far too long", { ...DOC, token_endpoint: `https://idp.example.com/${"a".repeat(2000)}` }, /not https/],
    ["no S256", { ...DOC, code_challenge_methods_supported: ["plain"] }, /S256/],
    ["S256 list that is not a list", { ...DOC, code_challenge_methods_supported: "S256" }, /S256/],
    ["a bad user-info address", { ...DOC, userinfo_endpoint: "http://idp.example.com/userinfo" }, /user-info/],
    ["a user-info address on this machine", { ...DOC, userinfo_endpoint: "http://127.0.0.1:9000/userinfo" }, /user-info/],
    // Without the provider's own sign-out, signing out would not ask the
    // next person at this browser who they are.
    ["no sign-out address", { ...DOC, end_session_endpoint: undefined }, /no sign-out address/],
    ["a null sign-out address", { ...DOC, end_session_endpoint: null }, /no sign-out address/],
    ["a bad sign-out address", { ...DOC, end_session_endpoint: "ftp://idp.example.com/out" }, /sign-out address that is not https/],
    ["a sign-out address on this machine", { ...DOC, end_session_endpoint: "http://127.0.0.1/out" }, /sign-out address that is not https/],
  ];
  for (const [name, body, says] of unfit) {
    const got = await discover(S, answering(body).fetcher);
    assert.equal(!got.ok && got.problem, "setup", name);
    assert.match(got.ok ? "" : got.why, says, name);
  }
});

test("a provider that cannot be read may be tried again", async () => {
  const unread: [string, unknown, number?][] = [
    ["an error status", DOC, 500],
    ["not JSON", "<html>"],
    ["a list", [DOC]],
    ["null", "null"],
    ["more than it should ever be", { ...DOC, padding: "x".repeat(70_000) }],
  ];
  for (const [name, body, status] of unread) {
    const got = await discover(S, answering(body, status ?? 200).fetcher);
    assert.equal(!got.ok && got.problem, "provider", name);
  }
  const got = await discover(S, down);
  assert.equal(!got.ok && got.problem, "provider", "unreachable");
});

test("the provider is given ten seconds, for the whole of its answer", async (t) => {
  assert.equal(WAIT_MS, 10_000);
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const settle = () => new Promise((resolve) => setImmediate(resolve));
  // One that never answers at all, and one that starts to and stops.
  const silent: Fetcher = (_url, init) => new Promise((_resolve, reject) => init!.signal!.addEventListener("abort", () => reject(new Error("gave up"))));
  const stalls: Fetcher = async () => new Response(new ReadableStream({ start: (c) => c.enqueue(new TextEncoder().encode('{"issuer":')) }));
  for (const [name, fetcher] of [["no answer", silent], ["half an answer", stalls]] as const) {
    let got: Found | null = null;
    void discover(S, fetcher).then((found) => {
      got = found;
    });
    await settle();
    t.mock.timers.tick(WAIT_MS - 1);
    await settle();
    assert.equal(got, null, `${name}: still waiting just short of ten seconds`);
    t.mock.timers.tick(1);
    await settle();
    await settle();
    assert.deepEqual(got && { ok: (got as Found).ok, problem: !(got as Found).ok && (got as { problem: string }).problem }, { ok: false, problem: "provider" }, name);
  }
  mock.timers.reset();
});

test("however many ask, the provider's description is read once at a time, and a failure waits five seconds", async () => {
  let clock = 1_000_000;
  let reads = 0;
  let next: Found = { ok: true, endpoints: E };
  let release: () => void = () => undefined;
  let held = false;
  const read = async (): Promise<Found> => {
    reads++;
    if (held) await new Promise<void>((resolve) => (release = resolve));
    return next;
  };
  const bad: Found = { ok: false, problem: "provider", why: "down" };

  // A failure is kept for five seconds: nobody makes this server ask more.
  next = bad;
  let get = remembering(read, () => clock);
  assert.deepEqual(await get(), bad);
  assert.deepEqual(await get(), bad);
  clock += KEEP_BAD_MS - 1;
  assert.deepEqual(await get(), bad);
  assert.equal(reads, 1);
  clock += 1;
  next = { ok: true, endpoints: E };
  assert.deepEqual(await get(), next);
  assert.equal(reads, 2);

  // A good answer is kept for ten minutes.
  clock += KEEP_GOOD_MS - 1;
  await get();
  assert.equal(reads, 2);

  // While one read is in flight, everyone waits for that one.
  reads = 0;
  held = true;
  get = remembering(read, () => clock);
  const all = [get(), get(), get(), get(), get()];
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(reads, 1);
  release();
  for (const got of await Promise.all(all)) assert.deepEqual(got, next);
  held = false;

  // When a later read fails, the last good answer still stands, so that
  // signing out goes on reaching the provider.
  clock += KEEP_GOOD_MS;
  next = bad;
  assert.deepEqual(await get(), { ok: true, endpoints: E });
  assert.equal(reads, 2);
  assert.deepEqual(await get(), { ok: true, endpoints: E });
  assert.equal(reads, 2, "and the failed read is not repeated at once");
});

// ---- beginning ------------------------------------------------------------

test("a sign-in begins with a fresh state and a PKCE challenge", () => {
  const { url, cookie } = begin(S, E);
  const pending = readPending(S, cookie);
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
  assert.ok(!cookie.includes(SECRET));
  assert.notEqual(begin(S, E).cookie, cookie);
  assert.equal(redirectURI(S), "https://zentik.example.com/sign-in/callback");
});

test("only a cookie this app wrote counts as a sign-in in progress", () => {
  const { cookie } = begin(S, E);
  const [state, verifier, sealed] = cookie.split(".") as [string, string, string];
  assert.deepEqual(readPending(S, cookie), { state, verifier });
  const a = "A".repeat(43);
  const flip = (text: string) => `${text.slice(0, -1)}${text.endsWith("A") ? "B" : "A"}`;
  const forged: (string | undefined | null)[] = [
    undefined,
    null,
    "",
    "x.y.z",
    // The right shape, made by somebody else.
    `${a}.${a}.${a}`,
    `${a}.${a}`,
    `${state}.${verifier}`,
    // This app's own cookie with one part changed.
    `${flip(state)}.${verifier}.${sealed}`,
    `${state}.${flip(verifier)}.${sealed}`,
    `${state}.${verifier}.${flip(sealed)}`,
    `${verifier}.${state}.${sealed}`,
    `${cookie}.`,
    ` ${cookie}`,
    "a".repeat(5000),
  ];
  for (const bad of forged) assert.equal(readPending(S, bad), null, String(bad).slice(0, 40));
  // Written by a server with another secret.
  assert.equal(readPending({ ...S, clientSecret: `${SECRET}x` }, cookie), null);
});

// ---- finishing ------------------------------------------------------------

test("the code is traded for a token with the verifier and the secret", async () => {
  const { cookie } = begin(S, E);
  const pending = readPending(S, cookie)!;
  const { fetcher, calls } = answering(GOOD);
  const got = await finish(S, known().endpoints, { code: "the-code", state: pending.state, error: null }, cookie, fetcher);
  assert.deepEqual(got, { ok: true, matched: true, token: TOKEN, seconds: 3600, idToken: ID_TOKEN, endSession: E.endSession });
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

test("an answer that does not match this browser's sign-in asks the provider nothing, and leaves that sign-in as it was", async () => {
  const { cookie } = begin(S, E);
  const pending = readPending(S, cookie)!;
  const other = readPending(S, begin(S, E).cookie)!;
  const a = "A".repeat(43);
  const cases: [string, { code: string | null; state: string | null; error: string | null }, string | undefined][] = [
    ["no cookie", { code: "c", state: pending.state, error: null }, undefined],
    ["a cookie this app did not write", { code: "c", state: pending.state, error: null }, "junk"],
    // The shape of a cookie, and a state to match it, made by a caller who
    // never visited the sign-in page.
    ["a cookie made by the caller", { code: "c", state: a, error: null }, `${a}.${a}.${a}`],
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
    const doc = known();
    assert.deepEqual(await finish(S, doc.endpoints, back, jar, fetcher), { ok: false, matched: false, problem: "restart" }, name);
    assert.equal(calls.length, 0, name);
    // Not even the provider's description is asked for.
    assert.equal(doc.asked.times, 0, name);
  }
});

test("what the provider says went wrong is sorted, never repeated", async () => {
  const { cookie } = begin(S, E);
  const state = readPending(S, cookie)!.state;
  const { fetcher, calls } = answering(GOOD);
  const doc = known();
  const end = async (back: { code: string | null; error: string | null }) => finish(S, doc.endpoints, { ...back, state }, cookie, fetcher);
  assert.deepEqual(await end({ code: null, error: "access_denied" }), { ok: false, matched: true, problem: "stopped", why: undefined });
  assert.deepEqual(await end({ code: null, error: "<script>alert(1)</script>" }), { ok: false, matched: true, problem: "provider", why: undefined });
  // An error wins over a code sent with it.
  assert.equal(((await end({ code: "c", error: "server_error" })) as { problem: string }).problem, "provider");
  assert.equal(((await end({ code: null, error: null })) as { problem: string }).problem, "provider");
  assert.equal(((await end({ code: "", error: null })) as { problem: string }).problem, "provider");
  assert.equal(((await end({ code: "c".repeat(2049), error: null })) as { problem: string }).problem, "provider");
  assert.equal(calls.length, 0);
  assert.equal(doc.asked.times, 0);
});

test("only a token the tracker could check starts a session", async () => {
  const { cookie } = begin(S, E);
  const back = { code: "c", state: readPending(S, cookie)!.state, error: null };
  const bad: [string, unknown, number?][] = [
    ["the provider refused the code", { error: "invalid_grant" }, 403],
    ["a 200 with an error in it", { error: "invalid_grant" }],
    ["a token under an error status", GOOD, 403],
    ["no token", { ...GOOD, access_token: undefined }],
    ["a token that is not text", { ...GOOD, access_token: { a: 1 } }],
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
    assert.deepEqual(await finish(S, known().endpoints, back, cookie, answering(body, status ?? 200).fetcher), { ok: false, matched: true, problem: "provider", why: undefined }, name);
  }
  assert.equal(((await finish(S, known().endpoints, back, cookie, down)) as { problem: string }).problem, "provider", "unreachable");
});

test("a token this server will never take says so, with the reason for the log", async () => {
  const { cookie } = begin(S, E);
  const back = { code: "c", state: readPending(S, cookie)!.state, error: null };
  const never: [string, unknown, RegExp][] = [
    // What a provider gives when it was not told which API the token is for.
    ["an opaque token", { ...GOOD, access_token: "kq3J9fZ0opaque" }, /not a signed one/],
    ["a token in five parts", { ...GOOD, access_token: "a.b.c.d.e" }, /not a signed one/],
    ["a token with a line break", { ...GOOD, access_token: "a.b.c\nset-cookie: x=y" }, /not a signed one/],
    ["a token with a semicolon", { ...GOOD, access_token: "a.b.c; Path=/" }, /not a signed one/],
    ["a token too long for a cookie", { ...GOOD, access_token: `a.b.${"c".repeat(MAX_TOKEN)}` }, /more than a cookie holds/],
    // A token outlives its cookie: a copy works at the tracker until the
    // token itself expires. Auth0's own default is 24 hours.
    ["a token that lasts a day", { ...GOOD, expires_in: 86_400 }, /lasts 86400 seconds; set the API's token lifetime at the provider to 43200 or less/],
    ["a token that lasts one second over", { ...GOOD, expires_in: MAX_SECONDS + 1 }, /43200 or less/],
    ["a token that lasts for ever", { ...GOOD, expires_in: 1e12 }, /43200 or less/],
  ];
  for (const [name, body, says] of never) {
    const got = await finish(S, known().endpoints, back, cookie, answering(body).fetcher);
    assert.equal(!got.ok && got.problem, "setup", name);
    assert.match((!got.ok && got.why) || "", says, name);
    // The reason never repeats the token.
    assert.ok(!(!got.ok && got.why?.includes("kq3J9")), name);
  }
  // A provider whose description is unfit, or unread, gives its own reason.
  const unfit: Found = { ok: false, problem: "setup", why: "no sign-out address" };
  assert.deepEqual(await finish(S, known(unfit).endpoints, back, cookie, answering(GOOD).fetcher), { ok: false, matched: true, problem: "setup", why: "no sign-out address" });
});

test("a session lasts exactly as long as its token, 12 hours at most", async () => {
  assert.equal(MAX_SECONDS, 43_200);
  const { cookie } = begin(S, E);
  const back = { code: "c", state: readPending(S, cookie)!.state, error: null };
  const seconds = async (expires_in: number) => {
    const got = await finish(S, known().endpoints, back, cookie, answering({ ...GOOD, expires_in }).fetcher);
    return got.ok ? got.seconds : null;
  };
  assert.equal(await seconds(600.9), 600);
  assert.equal(await seconds(43_200), 43_200);
  // The ID token is optional, and one too long to keep is dropped.
  for (const id_token of [undefined, 7, "opaque", `a.b.${"c".repeat(MAX_TOKEN)}`]) {
    const got = await finish(S, known().endpoints, back, cookie, answering({ ...GOOD, id_token }).fetcher);
    assert.equal(got.ok && got.idToken, "", String(id_token).slice(0, 20));
  }
});

test("one sign-in trades one code, and the server trades no more than its limit a minute", async () => {
  let clock = 5_000_000;
  const mayTrade = gate(3, 3, () => clock);
  const signIn = () => {
    const { cookie } = begin(S, E);
    return { cookie, back: { code: "c", state: readPending(S, cookie)!.state, error: null } };
  };
  const end = async (who: ReturnType<typeof signIn>, provider = answering(GOOD)) => {
    const got = await finish(S, known().endpoints, who.back, who.cookie, provider.fetcher, mayTrade);
    return { got, asked: provider.calls.length };
  };
  // The same sign-in, sent again: the provider is not asked a second time.
  const first = signIn();
  assert.equal((await end(first)).got.ok, true);
  assert.deepEqual(await end(first), { got: { ok: false, matched: true, problem: "restart", why: undefined }, asked: 0 });
  // Three in a minute are traded; the fourth is not, and asks nothing.
  assert.equal((await end(signIn())).asked, 1);
  assert.equal((await end(signIn())).asked, 1);
  const fourth = signIn();
  assert.deepEqual(await end(fourth), { got: { ok: false, matched: true, problem: "busy", why: undefined }, asked: 0 });
  // It was turned away, not spent: a minute on, it is traded.
  clock += 60_000;
  assert.equal((await end(fourth)).got.ok, true);
  // A sign-in is remembered as spent for as long as its cookie could live.
  clock += 9 * 60_000;
  assert.equal(((await end(fourth)).got as { problem: string }).problem, "restart");
  assert.equal(TRADES_A_MINUTE, 60);
  // An answer that does not match is never counted against the limit.
  const strict = gate(1, 1, () => clock);
  const stranger = signIn();
  for (let i = 0; i < 5; i++) await finish(S, known().endpoints, { ...stranger.back, state: "x" }, stranger.cookie, answering(GOOD).fetcher, strict);
  assert.equal((await finish(S, known().endpoints, stranger.back, stranger.cookie, answering(GOOD).fetcher, strict)).ok, true);
});

test("one caller cannot use the whole server's share of trades", async () => {
  assert.equal(TRADES_A_CALLER, 20);
  assert.ok(TRADES_A_CALLER * 3 <= TRADES_A_MINUTE, "it takes three callers or more to keep everyone out");
  let clock = 9_000_000;
  const mayTrade = gate(5, 2, () => clock);
  let n = 0;
  const ask = (caller?: string) => mayTrade(`state-${n++}`, caller);
  // Two for one caller; the third is turned away, and others are not.
  assert.deepEqual([ask("203.0.113.7"), ask("203.0.113.7"), ask("203.0.113.7")], ["yes", "yes", "busy"]);
  assert.deepEqual([ask("198.51.100.9"), ask("198.51.100.9"), ask("198.51.100.9")], ["yes", "yes", "busy"]);
  // The limit for all still holds: four are traded, so one more is, and then none.
  assert.deepEqual([ask("192.0.2.1"), ask("192.0.2.2")], ["yes", "busy"]);
  // A caller turned away is not remembered as having traded.
  clock += 60_000;
  assert.deepEqual([ask("203.0.113.7"), ask("203.0.113.7"), ask("203.0.113.7")], ["yes", "yes", "busy"]);
  // With no caller named, everyone is one caller.
  const plain = gate(5, 2, () => clock);
  assert.deepEqual([plain("a"), plain("b"), plain("c")], ["yes", "yes", "busy"]);

  // A thousand callers at one moment get the server's limit and no more,
  // which is also all that is ever remembered of them.
  const many = gate(60, 20, () => clock);
  let let_through = 0;
  for (let i = 0; i < 1000; i++) if (many(`s${i}`, `10.0.${i >> 8}.${i & 255}`) === "yes") let_through++;
  assert.equal(let_through, 60);
});

test("who is asking is the address the nearest proxy wrote, not one the caller wrote", () => {
  const from = (xff?: string) => callerOf((name) => (name === "x-forwarded-for" ? (xff ?? null) : null));
  assert.equal(from(), "direct");
  assert.equal(from(""), "direct");
  assert.equal(from("203.0.113.7"), "203.0.113.7");
  // A caller can write the front of the list. The proxy writes the end.
  assert.equal(from("10.0.0.1, 198.51.100.9 ,203.0.113.7"), "203.0.113.7");
  assert.equal(from("203.0.113.7, "), "direct");
  assert.equal(from("2001:DB8::1"), "2001:db8::1");
  assert.equal(from(`1.2.3.4, ${"9".repeat(5000)}`).length, 64);
});

test("the same answer arriving twice at one moment trades one code", async () => {
  const mayTrade = gate();
  const { cookie } = begin(S, E);
  const back = { code: "c", state: readPending(S, cookie)!.state, error: null };
  const calls: string[] = [];
  // A provider that takes its time, so both answers are in hand together.
  const slow: Fetcher = async (url) => {
    calls.push(url);
    await new Promise((r) => setImmediate(r));
    return new Response(JSON.stringify(GOOD), { status: 200 });
  };
  const got = await Promise.all(Array.from({ length: 25 }, () => finish(S, known().endpoints, back, cookie, slow, mayTrade)));
  assert.equal(got.filter((g) => g.ok).length, 1);
  assert.equal(got.filter((g) => !g.ok && g.problem === "restart").length, 24);
  assert.equal(calls.length, 1);
});

test("nothing secret is in a reason written to the log", async () => {
  // Values that could be told apart if they turned up anywhere.
  const code = "CODE-that-must-not-be-logged";
  const secretToken = tokenLike("ACCESS", "must-not-be-logged", "sig");
  const secretId = tokenLike("ID", "must-not-be-logged", "sig");
  const { cookie } = begin(S, E);
  const pending = readPending(S, cookie)!;
  const back = { code, state: pending.state, error: null };
  const whys: string[] = [];
  const keep = (why?: string) => void (why && whys.push(why));
  const answers: unknown[] = [
    { access_token: "opaque-ACCESS-must-not-be-logged", token_type: "Bearer", expires_in: 3600, id_token: secretId },
    { access_token: `${secretToken}${"x".repeat(MAX_TOKEN)}`, token_type: "Bearer", expires_in: 3600, id_token: secretId },
    { access_token: secretToken, token_type: "Bearer", expires_in: 86_400, id_token: secretId },
    { access_token: secretToken, token_type: "mac", expires_in: 3600 },
    { error: "invalid_grant", error_description: `the code ${code} was used` },
    "<html>must-not-be-logged</html>",
  ];
  for (const body of answers) {
    const got = await finish(S, known().endpoints, back, cookie, answering(body, typeof body === "object" && body !== null && "error" in body ? 403 : 200).fetcher);
    assert.equal(got.ok, false);
    if (!got.ok) keep(got.why);
  }
  for (const doc of [{ ...DOC, issuer: "https://must-not-be-logged.example.com/" }, { ...DOC, token_endpoint: withLogin("must-not-be-logged.example.com/token") }, { ...DOC, end_session_endpoint: 7 }]) {
    const found = await discover(S, answering(doc).fetcher);
    if (!found.ok) keep(found.why);
    const got = await finish(S, async () => found, back, cookie, answering(GOOD).fetcher);
    if (!got.ok) keep(got.why);
  }
  for (const env of [{ ...ENV, ZENTIK_OIDC_CLIENT_SECRET: "short-must-not-be-logged" }, { ...ENV, ZENTIK_OIDC_ISSUER: withLogin("must-not-be-logged.example.com/") }, { ...ENV, ZENTIK_OIDC_AUDIENCE: "must not be logged" }]) {
    const read = readSettings(env);
    assert.equal(read.mode, "fault");
    if (read.mode === "fault") keep(read.fault);
  }
  assert.ok(whys.length >= 9, `only ${whys.length} reasons were gathered`);
  for (const why of whys) {
    for (const secret of [SECRET, code, pending.state, pending.verifier, cookie, secretToken, secretId, "must-not-be-logged", "must not be logged", "someone", "something"]) {
      assert.equal(why.includes(secret), false, `${why.slice(0, 60)}… holds ${secret.slice(0, 12)}…`);
    }
    assert.ok(why.length < 300);
  }
});

// ---- names, sign-out, where a request came from, the tracker ----------------

test("a name from the provider is made safe to show", () => {
  assert.equal(cleanName("  Ana   Reyes "), "Ana Reyes");
  assert.equal(cleanName("Ana\nReyes\t(admin)"), "Ana Reyes (admin)");
  assert.equal(cleanName("Ana\u202eseyeR\u200b\u0000"), "Ana seyeR");
  assert.equal([...cleanName("é".repeat(200))].length, 80);
  assert.equal(cleanName(`A${"😀".repeat(81)}`), `A${"😀".repeat(79)}`);
  // A name nobody could see is no name.
  for (const unseen of ["\u2060", "\u00ad", "\u061c", "\u3164", "\u115f\u1160", "\uffa0", "\u200b\u200d", "\u2060\u00ad\u061c\u3164"]) {
    assert.equal(cleanName(unseen), "", JSON.stringify(unseen));
    assert.equal(cleanName(`Ana${unseen}Reyes`), "Ana Reyes", JSON.stringify(unseen));
  }
  for (const not of [undefined, null, 7, {}, ["Ana"], "", "   ", "...", "— —", "😀"]) assert.equal(cleanName(not), "", JSON.stringify(not));
});

test("a name this app sends is one the tracker takes as it is", () => {
  // The tracker's own rule (CleanName in tracker/internal/domain/types.go):
  // runs of white space become one space, the ends are trimmed, and what is
  // left is 1 to 80 characters, counted as Unicode code points. A name
  // that the tracker would change or refuse must not leave this app.
  const goSpace = /[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+/gu;
  const trackerTakes = (name: string) => {
    const tidy = name.replace(goSpace, " ").replace(/^ | $/g, "");
    return tidy === name && [...tidy].length >= 1 && [...tidy].length <= 80;
  };
  const names = [
    "Ana Reyes",
    "  Ana\u00a0\u00a0Reyes\u3000",
    "Ana\u0085Reyes\u2028(admin)\u2029",
    "Ana\u202eseyeR\u200b\u0000\ufeff",
    "é".repeat(200),
    "e\u0301".repeat(200), // an accent as its own character: counted as two, by both
    `A${"😀".repeat(200)}`,
    `${"a".repeat(79)} \u00a0 b`, // a cut that would leave a space at the end
    `${"a".repeat(79)}\ud83d\ude00`,
    "\ud83dAna", // half a character, as bad data might hold
    "李雷".repeat(60),
    "ana@example.com",
  ];
  for (const raw of names) {
    const name = cleanName(raw);
    assert.ok(name, JSON.stringify(raw).slice(0, 30));
    assert.ok(trackerTakes(name), `the tracker would change or refuse ${JSON.stringify(name).slice(0, 40)}`);
  }
  // And what is no name here never reaches the tracker at all.
  for (const raw of ["", " ", "\u00a0\u3000", "\u202e\u200b\u2060", "\u3164\u115f", "…", "--", 7, null, undefined, {}, ["Ana"]]) {
    assert.equal(cleanName(raw), "", JSON.stringify(raw));
  }
});

test("the provider is asked for a name with the person's own token", async () => {
  const { fetcher, calls } = answering({ sub: "idp|1", name: " Ana  Reyes ", nickname: "ana" });
  assert.equal(await nameOf(E, TOKEN, fetcher), "Ana Reyes");
  assert.equal(calls[0]!.url, E.userinfo);
  assert.equal(new Headers(calls[0]!.init.headers).get("authorization"), `Bearer ${TOKEN}`);
  assert.equal(calls[0]!.init.redirect, "error");
  assert.equal(await nameOf(E, TOKEN, answering({ nickname: "ana" }).fetcher), "ana");
  assert.equal(await nameOf(E, TOKEN, answering({ name: 7, preferred_username: "ana.r" }).fetcher), "ana.r");
  assert.equal(await nameOf(E, TOKEN, answering({ name: "\u2060", nickname: "ana" }).fetcher), "ana");
  // An answer of 200 with no usable name in it is no name.
  for (const body of [{}, { name: "" }, { name: "   " }, { name: "\u202e\u200f" }, { name: null, nickname: "" }, { name: ["Ana"] }, { sub: "idp|1" }, [], "null"]) {
    assert.equal(await nameOf(E, TOKEN, answering(body).fetcher), "", JSON.stringify(body));
  }
  assert.equal(await nameOf(E, TOKEN, answering({ name: "Ana" }, 401).fetcher), "");
  assert.equal(await nameOf(E, TOKEN, answering({ name: "Ana" }, 429).fetcher), "");
  assert.equal(await nameOf(E, TOKEN, answering("<html>").fetcher), "");
  assert.equal(await nameOf(E, TOKEN, down), "");
  const none = answering({ name: "Ana" });
  assert.equal(await nameOf({ ...E, userinfo: null }, TOKEN, none.fetcher), "");
  assert.equal(none.calls.length, 0);
});

test("signing out sends the person to the provider's own sign-out", () => {
  const url = new URL(signOutURL(S, E.endSession, ID_TOKEN));
  assert.equal(`${url.origin}${url.pathname}`, E.endSession);
  assert.deepEqual(Object.fromEntries(url.searchParams), {
    id_token_hint: ID_TOKEN,
    client_id: "client-abc",
    post_logout_redirect_uri: "https://zentik.example.com/sign-in",
  });
  assert.equal(afterSignOut(S), "https://zentik.example.com/sign-in");
});

test("the sign-out address is kept with the session, and only this app's own note of it is believed", () => {
  const kept = keepSignOut(S, E.endSession);
  assert.match(kept, /^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]{43}$/);
  assert.equal(keptSignOut(S, kept), E.endSession);
  const [address, mark] = kept.split(".") as [string, string];
  const elsewhere = Buffer.from("https://elsewhere.example.com/out").toString("base64url");
  const refused = [
    undefined,
    null,
    "",
    address, // no mark
    `${address}.`,
    `${elsewhere}.${mark}`, // another address under this one's mark
    `${address}.${"A".repeat(43)}`,
    `${address}.${mark}x`,
    `${address}x.${mark}`,
    keepSignOut({ ...S, clientSecret: `${SECRET}x` }, E.endSession), // marked by another server
    `${"A".repeat(1401)}.${mark}`,
  ];
  for (const cookie of refused) assert.equal(keptSignOut(S, cookie), null, String(cookie).slice(0, 30));
  // The mark of a sign-in in progress is not the mark of a sign-out address.
  const { cookie } = begin(S, E);
  const [state, verifier, signInMark] = cookie.split(".") as [string, string, string];
  assert.equal(keptSignOut(S, `${Buffer.from(`${state}.${verifier}`).toString("base64url")}.${signInMark}`), null);
});

test("signing out does not depend on reaching the provider's description", async () => {
  const kept = keepSignOut(S, E.endSession);
  // With the address kept, the description is not asked for, readable or not.
  const unread = known({ ok: false, problem: "provider", why: "down" });
  assert.equal(await signOutAddress(S, kept, unread.endpoints), E.endSession);
  assert.equal(unread.asked.times, 0);
  // The kept address wins over what the provider says today.
  const moved = known({ ok: true, endpoints: { ...E, endSession: `${ISSUER}v2/logout` } });
  assert.equal(await signOutAddress(S, kept, moved.endpoints), E.endSession);
  assert.equal(moved.asked.times, 0);
  // A session with no note, or one this app did not write, asks.
  for (const cookie of [undefined, "", "junk", `${kept}x`]) {
    assert.equal(await signOutAddress(S, cookie, known().endpoints), E.endSession, String(cookie));
    assert.equal(await signOutAddress(S, cookie, unread.endpoints), null, String(cookie));
  }
});

test("what goes to the provider at sign-out", () => {
  // A cookie that is not an ID token is not passed on.
  for (const junk of ["", null, undefined, "not a token", "a.b.c&client_id=other", `a.b.${"c".repeat(MAX_TOKEN)}`]) {
    const out = new URL(signOutURL(S, E.endSession, junk));
    assert.equal(out.searchParams.has("id_token_hint"), false, String(junk).slice(0, 20));
    assert.equal(out.searchParams.get("client_id"), "client-abc");
  }
});

test("a sign-in is begun from this app's own page, whatever a proxy writes", () => {
  const from = (h: Record<string, string>) => ownPage((name) => h[name] ?? null, S);
  assert.equal(from({ "sec-fetch-site": "same-origin" }), true);
  assert.equal(from({ origin: "https://zentik.example.com" }), true);
  assert.equal(from({}), true, "not a browser");
  const elsewhere: Record<string, string>[] = [
    { "sec-fetch-site": "cross-site" },
    { "sec-fetch-site": "same-site" },
    { "sec-fetch-site": "none" },
    { "sec-fetch-site": "cross-site", origin: "https://zentik.example.com" },
    { origin: "https://elsewhere.example.com" },
    { origin: "http://zentik.example.com" },
    { origin: "https://zentik.example.com:8443" },
    { origin: "https://zentik.example.com.elsewhere.example" },
    { origin: "null" },
    // What a proxy says about the host is not asked.
    { origin: "https://elsewhere.example.com", host: "elsewhere.example.com", "x-forwarded-host": "elsewhere.example.com" },
  ];
  for (const h of elsewhere) assert.equal(from(h), false, JSON.stringify(h));
});

test("a session begins only when the tracker itself takes the token", async () => {
  const base = "https://api.zentik.example.com";
  const { fetcher, calls } = answering({ name: "", workspaces: [] });
  assert.equal(await trackerTakes(base, TOKEN, fetcher), "yes");
  assert.equal(calls[0]!.url, `${base}/v1/me`);
  assert.equal(new Headers(calls[0]!.init.headers).get("authorization"), `Bearer ${TOKEN}`);
  assert.equal(calls[0]!.init.redirect, "error");
  // The tracker's own refusal of a login it knows: an agent's. The front
  // page then says so.
  assert.equal(await trackerTakes(base, TOKEN, answering({ error: { code: "forbidden", message: "x" } }, 403).fetcher), "yes");
  assert.equal(await trackerTakes(base, TOKEN, answering({ error: { code: "unauthenticated", message: "x" } }, 401).fetcher), "no");
  const other: [string, unknown, number][] = [
    // A 403 from whatever else answers at that address is not the tracker's.
    ["a proxy's 403", { message: "Forbidden" }, 403],
    ["a 403 with another code", { error: { code: "blocked" } }, 403],
    ["a 403 with text for an error", { error: "forbidden" }, 403],
    ["a 403 that is not JSON", "<html>403</html>", 403],
    ["a 500", { error: { code: "internal" } }, 500],
    ["a 503", { error: { code: "busy" } }, 503],
    ["a 404", { error: { code: "not_found" } }, 404],
    ["a 200 that is not JSON", "<html>", 200],
  ];
  for (const [name, body, status] of other) assert.equal(await trackerTakes(base, TOKEN, answering(body, status).fetcher), "unreachable", name);
  assert.equal(await trackerTakes(base, TOKEN, down), "unreachable");
});
