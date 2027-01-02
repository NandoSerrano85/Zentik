// Sign-in through an OpenID Connect provider: the authorization code flow
// with PKCE, for a server that keeps a client secret.
//
// What this file decides, and all it decides, is how a person gets a token
// from the provider. Whether that token is any good is the tracker's call:
// it checks the signature, the issuer, the audience and the expiry of every
// request. So nothing here parses or trusts a token. The token is carried
// from the provider to a cookie scripts cannot read, and from there to the
// tracker.
//
// Everything the provider and the browser send back is untrusted: lengths
// are capped, addresses must be https (or http on this machine, for a
// provider that is itself on this machine), and no text of theirs is ever
// shown.

import { createHash, createHmac, randomBytes, timingSafeEqual } from "node:crypto";

import { tokenSafeURL } from "./local.ts";

export interface Settings {
  issuer: string; // exactly as the provider writes it, final slash included
  clientId: string;
  clientSecret: string;
  audience: string; // the API the token is for: the tracker checks this
  publicURL: string; // this app's own origin, as people reach it
}

export type Read = { mode: "off" } | { mode: "on"; settings: Settings } | { mode: "fault"; fault: string };

export const MIN_SECRET = 32;
const MAX_SETTING = 300;
const OIDC_NAMES = ["ZENTIK_OIDC_ISSUER", "ZENTIK_OIDC_CLIENT_ID", "ZENTIK_OIDC_CLIENT_SECRET", "ZENTIK_OIDC_AUDIENCE"];

// readSettings reads the five settings. They come together or not at all:
// a half-configured sign-in is a fault, and signs nobody in. So is asking
// for the development sign-in at the same time. Any setting whose name
// starts with ZENTIK_OIDC_ counts as asking for a provider, a mistyped one
// included, so a slip of the hand cannot leave the development sign-in on.
export function readSettings(env: Record<string, string | undefined>): Read {
  const get = (name: string) => (env[name] ?? "").trim();
  const asked = Object.keys(env).filter((name) => name.startsWith("ZENTIK_OIDC_") && get(name));
  if (asked.length === 0) return { mode: "off" };
  const fault = (text: string): Read => ({ mode: "fault", fault: text });
  const unknown = asked.filter((name) => !OIDC_NAMES.includes(name));
  if (unknown.length > 0) return fault(`${unknown.join(", ")} is not a setting Zentik has. The four are ${OIDC_NAMES.join(", ")}.`);
  const missing = [...OIDC_NAMES, "ZENTIK_PUBLIC_URL"].filter((name) => !get(name));
  if (missing.length > 0) return fault(`Sign-in through a provider needs ${missing.join(", ")} as well.`);
  if (env.ZENTIK_DEV_SIGNIN === "1") {
    return fault("ZENTIK_DEV_SIGNIN and a sign-in provider are both set. Choose one: the development sign-in asks for no proof.");
  }
  if (get("ZENTIK_INSECURE_COOKIE")) {
    return fault("ZENTIK_INSECURE_COOKIE is for the development sign-in. Remove it: with a provider, cookies are never sent over plain http.");
  }
  for (const name of [...OIDC_NAMES, "ZENTIK_PUBLIC_URL"]) {
    if (get(name).length > MAX_SETTING || /[\u0000-\u0020\u007f]/.test(get(name))) return fault(`${name} is not a value a provider would give.`);
  }
  const issuer = get("ZENTIK_OIDC_ISSUER");
  if (!endpointOK(issuer, true)) return fault("ZENTIK_OIDC_ISSUER must be an https address, or http on this machine.");
  const publicURL = tokenSafeURL(get("ZENTIK_PUBLIC_URL"));
  if (!publicURL || new URL(publicURL).pathname !== "/") {
    return fault("ZENTIK_PUBLIC_URL must be this app's own address with nothing after it: https, or http on this machine.");
  }
  if (get("ZENTIK_OIDC_CLIENT_SECRET").length < MIN_SECRET) {
    return fault(`ZENTIK_OIDC_CLIENT_SECRET must be at least ${MIN_SECRET} characters.`);
  }
  // A tracker told the client ID as its audience would take the ID token,
  // which says who signed in, as a pass to the API. The two settings are
  // shared with the tracker, so the mistake is caught here as well.
  if (get("ZENTIK_OIDC_AUDIENCE") === get("ZENTIK_OIDC_CLIENT_ID")) {
    return fault("ZENTIK_OIDC_AUDIENCE is this app's client ID. It must be the identifier of Zentik's API at the provider, which is another thing.");
  }
  // The tracker is sent every person's token.
  if (get("ZENTIK_TRACKER_URL") && tokenSafeURL(get("ZENTIK_TRACKER_URL")) === null) {
    return fault("ZENTIK_TRACKER_URL must be an https address, or http on this machine: it is sent people's sign-in tokens.");
  }
  return {
    mode: "on",
    settings: {
      issuer,
      clientId: get("ZENTIK_OIDC_CLIENT_ID"),
      clientSecret: get("ZENTIK_OIDC_CLIENT_SECRET"),
      audience: get("ZENTIK_OIDC_AUDIENCE"),
      publicURL: new URL(publicURL).origin,
    },
  };
}

function parse(address: unknown): URL | null {
  if (typeof address !== "string" || address.length > 2000) return null;
  try {
    return new URL(address);
  } catch {
    return null;
  }
}

// An address this app will send a person, a code or a secret to: https,
// with no login written into it. Plain http on this machine is taken only
// where localOK says so, which is for a provider that itself runs here.
function endpointOK(address: unknown, localOK: boolean): address is string {
  const url = parse(address);
  if (!url || url.username || url.password || url.hash) return false;
  if (url.protocol === "https:") return true;
  // tokenSafeURL holds the rule for what counts as this machine.
  return localOK && tokenSafeURL(`${url.origin}${url.pathname}`) !== null;
}

export const redirectURI = (s: Settings) => `${s.publicURL}/sign-in/callback`;
export const afterSignOut = (s: Settings) => `${s.publicURL}/sign-in`;

export interface Endpoints {
  authorization: string;
  token: string;
  endSession: string;
  userinfo: string | null;
}

export type Fetcher = (url: string, init?: RequestInit) => Promise<Response>;

const MAX_ANSWER = 64 * 1024;
export const WAIT_MS = 10_000;

// askJSON sends one request and reads a JSON object of bounded size, within
// ten seconds for the whole of it. It never follows a redirect: a code, a
// secret or a token is sent to the address that was checked and to no other.
export async function askJSON(fetcher: Fetcher, url: string, init: RequestInit): Promise<{ status: number; body: Record<string, unknown> } | null> {
  const stop = new AbortController();
  const timer = setTimeout(() => stop.abort(), WAIT_MS);
  try {
    const res = await fetcher(url, { ...init, cache: "no-store", redirect: "error", signal: stop.signal });
    const reader = res.body?.getReader();
    if (!reader) return null;
    // The ten seconds cover the body too, however it is being sent.
    stop.signal.addEventListener("abort", () => void reader.cancel().catch(() => undefined));
    const parts: Uint8Array[] = [];
    let size = 0;
    for (;;) {
      const { done, value } = await reader.read();
      if (stop.signal.aborted) return null;
      if (done) break;
      size += value.byteLength;
      if (size > MAX_ANSWER) {
        await reader.cancel().catch(() => undefined);
        return null;
      }
      parts.push(value);
    }
    const body: unknown = JSON.parse(Buffer.concat(parts).toString("utf8"));
    if (typeof body !== "object" || body === null || Array.isArray(body)) return null;
    return { status: res.status, body: body as Record<string, unknown> };
  } catch {
    return null;
  } finally {
    clearTimeout(timer);
  }
}

// Why a sign-in did not finish. Each is a fixed sentence on the sign-in
// page; nothing the provider or the browser sent is repeated there.
//
//   stopped   the person said no at the provider
//   restart   the answer is not to a sign-in this browser began
//   provider  the provider is not answering; trying again may work
//   setup     the provider answers, but in a way this server will never
//             take; trying again will not work, and an operator must act
//   busy      too many sign-ins are being finished at once
//   refused   the tracker did not take the token
//   server    the tracker is not answering
export type Problem = "stopped" | "restart" | "provider" | "setup" | "busy" | "refused" | "server";
export const PROBLEMS: readonly Problem[] = ["stopped", "restart", "provider", "setup", "busy", "refused", "server"];

// why is for the server's log, and is always one of the sentences written
// in this file: never the provider's words.
export type Found = { ok: true; endpoints: Endpoints } | { ok: false; problem: "provider" | "setup"; why: string };

// discover reads the provider's own description of itself. The document
// must name the issuer that was configured, letter for letter, or it is
// somebody else's.
export async function discover(s: Settings, fetcher: Fetcher = fetch): Promise<Found> {
  const got = await askJSON(fetcher, `${s.issuer.replace(/\/+$/, "")}/.well-known/openid-configuration`, { method: "GET" });
  if (!got || got.status !== 200) return { ok: false, problem: "provider", why: "the provider's description of itself could not be read" };
  const unfit = (why: string): Found => ({ ok: false, problem: "setup", why });
  const doc = got.body;
  if (doc.issuer !== s.issuer) return unfit("the provider names itself differently from ZENTIK_OIDC_ISSUER; check its final slash");
  // A provider reached over https names https addresses only. One that
  // named a port on this machine would be handed the client secret there.
  const localOK = new URL(s.issuer).protocol === "http:";
  const ok = (v: unknown): v is string => endpointOK(v, localOK);
  if (!ok(doc.authorization_endpoint) || !ok(doc.token_endpoint)) return unfit("the provider names an address for sign-in or for tokens that is not https");
  const methods = doc.code_challenge_methods_supported;
  if (methods !== undefined && !(Array.isArray(methods) && methods.includes("S256"))) return unfit("the provider does not offer PKCE with S256");
  // Without the provider's own sign-out, "Sign in" after "Sign out" would
  // sign the same person straight back in, with no proof, on a shared
  // computer. So a provider without one is not used at all.
  if (doc.end_session_endpoint === undefined || doc.end_session_endpoint === null) {
    return unfit("the provider names no sign-out address (end_session_endpoint); at Auth0 it is a tenant setting");
  }
  if (!ok(doc.end_session_endpoint)) return unfit("the provider names a sign-out address that is not https");
  const userinfo = doc.userinfo_endpoint === undefined || doc.userinfo_endpoint === null ? null : doc.userinfo_endpoint;
  // An optional address that is there and bad is not skipped: the document
  // is not one to rely on.
  if (userinfo !== null && !ok(userinfo)) return unfit("the provider names a user-info address that is not https");
  return { ok: true, endpoints: { authorization: doc.authorization_endpoint, token: doc.token_endpoint, endSession: doc.end_session_endpoint, userinfo } };
}

export const KEEP_GOOD_MS = 10 * 60 * 1000;
export const KEEP_BAD_MS = 5 * 1000;

// remembering keeps what read last found: a good answer for ten minutes, a
// failure for five seconds, and one read in flight shared by everyone who
// asks meanwhile. So no number of callers makes this server ask the
// provider more than once every five seconds. When a later read fails, the
// last good answer is still given: the addresses were checked when they
// were read, and signing out must go on working while the provider is slow.
export function remembering(read: () => Promise<Found>, now: () => number = Date.now): () => Promise<Found> {
  let good: { at: number; found: Found } | null = null;
  let bad: { at: number; found: Found } | null = null;
  let flying: Promise<Found> | null = null;
  return async () => {
    const t = now();
    if (good && t - good.at < KEEP_GOOD_MS) return good.found;
    if (bad && t - bad.at < KEEP_BAD_MS) return good?.found ?? bad.found;
    flying ??= read()
      .then((found) => {
        if (found.ok) {
          good = { at: now(), found };
          bad = null;
        } else {
          bad = { at: now(), found };
        }
        return found;
      })
      .finally(() => {
        flying = null;
      });
    const found = await flying;
    return found.ok ? found : (good?.found ?? found);
  };
}

const b64 = (b: Buffer) => b.toString("base64url");

// What must survive the trip to the provider and back, kept in a cookie
// scripts cannot read: the state, which ties the answer to this browser,
// and the PKCE verifier, which ties the code to this app. The third part is
// this server's own mark on the first two, made with the client secret, so
// a cookie this app did not write is told apart before the provider is
// asked anything.
export interface Pending {
  state: string;
  verifier: string;
}

const PENDING = /^([A-Za-z0-9_-]{43})\.([A-Za-z0-9_-]{43})\.([A-Za-z0-9_-]{43})$/;
const mark = (s: Settings, state: string, verifier: string) => b64(createHmac("sha256", s.clientSecret).update(`zentik sign-in v1\n${state}.${verifier}`).digest());

const same = (a: string, b: string) => {
  const x = Buffer.from(a);
  const y = Buffer.from(b);
  return x.length === y.length && timingSafeEqual(x, y);
};

export function begin(s: Settings, e: Endpoints, random: (n: number) => Buffer = randomBytes): { url: string; cookie: string } {
  const state = b64(random(32));
  const verifier = b64(random(32));
  const url = new URL(e.authorization);
  const q = url.searchParams;
  q.set("response_type", "code");
  q.set("client_id", s.clientId);
  q.set("redirect_uri", redirectURI(s));
  q.set("scope", "openid profile");
  q.set("audience", s.audience);
  q.set("state", state);
  q.set("code_challenge", b64(createHash("sha256").update(verifier).digest()));
  q.set("code_challenge_method", "S256");
  return { url: url.toString(), cookie: `${state}.${verifier}.${mark(s, state, verifier)}` };
}

export function readPending(s: Settings, cookie: string | undefined | null): Pending | null {
  const m = PENDING.exec(cookie ?? "");
  if (!m || !same(m[3]!, mark(s, m[1]!, m[2]!))) return null;
  return { state: m[1]!, verifier: m[2]! };
}

// One code is traded per sign-in; no more than a set number a minute for
// one caller; and no more than a larger number a minute by this server in
// all. Without the first, one sign-in begun could be replayed to spend the
// provider's patience; without the last, many begun could. The one in
// between keeps a single caller from using the whole server's share and
// so keeping everyone else out.
//
// The last can still be used to keep everyone out for a minute, by a
// caller with several addresses. That is the lesser harm: the provider's
// own limit, once spent, keeps people out for longer and is not this
// server's to reset.
export const TRADES_A_MINUTE = 60;
export const TRADES_A_CALLER = 20;
const PENDING_MS = 10 * 60 * 1000;

// Who is asking, as far as this server can tell: the address the nearest
// proxy wrote, which is the last in the list and the one a caller cannot
// write for themselves. With no proxy every caller is "direct", and behind
// more than one proxy every caller is the inner proxy; then the limit for
// one caller is in effect the limit for all.
export function callerOf(header: (name: string) => string | null): string {
  const last = (header("x-forwarded-for") ?? "").split(",").pop()!.trim().toLowerCase();
  return last.slice(0, 64) || "direct";
}

export type Gate = (state: string, caller?: string) => "yes" | "spent" | "busy";

export function gate(aMinute = TRADES_A_MINUTE, aCaller = TRADES_A_CALLER, now: () => number = Date.now): Gate {
  // state -> when and for whom. Only a trade that was let through is kept,
  // so this holds ten minutes' worth of them at most: 600 by default.
  const spent = new Map<string, { at: number; caller: string }>();
  return (state, caller = "direct") => {
    const t = now();
    let recent = 0;
    let theirs = 0;
    for (const [key, was] of spent) {
      if (t - was.at >= PENDING_MS) spent.delete(key);
      else if (t - was.at < 60_000) {
        recent++;
        if (was.caller === caller) theirs++;
      }
    }
    if (spent.has(state)) return "spent";
    if (recent >= aMinute || theirs >= aCaller) return "busy";
    spent.set(state, { at: t, caller });
    return "yes";
  };
}

// matched says whether the answer was to the sign-in in this browser's
// cookie. Only then is that sign-in over; an answer from anywhere else
// leaves it as it was.
//
// idToken is "" when the provider sent none, or one too long to keep. It is
// never read here and never sent to the tracker: its one use is to tell the
// provider, at sign-out, which session to end.
export type Finished =
  | { ok: true; matched: true; token: string; seconds: number; idToken: string; endSession: string }
  | { ok: false; matched: boolean; problem: Problem; why?: string };

const MAX_CODE = 2048;
// A cookie holds about 4,096 bytes with its name and attributes.
export const MAX_TOKEN = 3600;
// The longest a token may live. The tracker holds the same limit: a token
// outlives the cookie it sits in, and a copy of it works until it expires.
export const MAX_SECONDS = 12 * 60 * 60;
const JWT = /^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$/;

// finish takes what came back to /sign-in/callback and, if it is the answer
// to a sign-in this browser began, trades the code for a token. Nothing is
// asked of the provider, its description included, until the cookie and
// the state have been checked.
export async function finish(
  s: Settings,
  endpoints: () => Promise<Found>,
  back: { code: string | null; state: string | null; error: string | null },
  cookie: string | undefined | null,
  fetcher: Fetcher = fetch,
  mayTrade: (state: string) => ReturnType<Gate> = () => "yes",
): Promise<Finished> {
  // No cookie this app wrote: the sign-in was begun elsewhere, or too long ago.
  const pending = readPending(s, cookie);
  if (!pending) return { ok: false, matched: false, problem: "restart" };
  // The state is checked before anything else the answer says is believed,
  // an error included.
  if (!back.state || back.state.length > 200 || !same(back.state, pending.state)) return { ok: false, matched: false, problem: "restart" };
  const fail = (problem: Problem, why?: string): Finished => ({ ok: false, matched: true, problem, why });
  if (back.error) return fail(back.error === "access_denied" ? "stopped" : "provider");
  if (!back.code || back.code.length > MAX_CODE) return fail("provider");
  const may = mayTrade(pending.state);
  if (may !== "yes") return fail(may === "spent" ? "restart" : "busy");
  const found = await endpoints();
  if (!found.ok) return fail(found.problem, found.why);

  const got = await askJSON(fetcher, found.endpoints.token, {
    method: "POST",
    headers: { "content-type": "application/x-www-form-urlencoded", accept: "application/json" },
    body: new URLSearchParams({
      grant_type: "authorization_code",
      code: back.code,
      redirect_uri: redirectURI(s),
      client_id: s.clientId,
      client_secret: s.clientSecret,
      code_verifier: pending.verifier,
    }).toString(),
  });
  if (!got || got.status !== 200) return fail("provider");
  const { access_token: token, token_type: type, expires_in: expires } = got.body;
  if (typeof token !== "string" || typeof type !== "string" || type.toLowerCase() !== "bearer") return fail("provider");
  if (typeof expires !== "number" || !Number.isFinite(expires) || expires < 60) return fail("provider");
  // A token is three base64url parts. Anything else is not a token the
  // tracker could check, such as the opaque one a provider gives when it
  // was not told which API the token is for.
  if (!JWT.test(token)) return fail("setup", "the provider's token is not a signed one; is ZENTIK_OIDC_AUDIENCE the identifier of an API at the provider?");
  if (token.length > MAX_TOKEN) return fail("setup", `the provider's token is over ${MAX_TOKEN} characters, more than a cookie holds; put fewer claims in it`);
  if (expires > MAX_SECONDS) {
    return fail("setup", `the provider's token lasts ${Math.floor(expires)} seconds; set the API's token lifetime at the provider to ${MAX_SECONDS} or less`);
  }
  const id = got.body.id_token;
  const idToken = typeof id === "string" && id.length <= MAX_TOKEN && JWT.test(id) ? id : "";
  return { ok: true, matched: true, token, seconds: Math.floor(expires), idToken, endSession: found.endpoints.endSession };
}

export const MAX_NAME = 80; // the tracker's own limit for a member's name

// cleanName makes a provider's text safe to offer as a person's name: one
// line, nothing that cannot be seen or that changes the direction of the
// text around it, no longer than the tracker takes, and with a letter or a
// digit in it.
export function cleanName(v: unknown): string {
  if (typeof v !== "string") return "";
  const one = v
    .replace(/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\u115f\u1160\u3164\uffa0]/gu, " ")
    .replace(/\s+/g, " ")
    .trim();
  const name = [...one].slice(0, MAX_NAME).join("").trim();
  return /[\p{L}\p{N}]/u.test(name) ? name : "";
}

// nameOf asks the provider what to call the person, when they set up a
// team. The answer is used as a name and for nothing else: who the person
// is comes from the token, which the tracker checks, and never from here.
export async function nameOf(e: Endpoints, token: string, fetcher: Fetcher = fetch): Promise<string> {
  if (!e.userinfo) return "";
  const got = await askJSON(fetcher, e.userinfo, { method: "GET", headers: { authorization: `Bearer ${token}`, accept: "application/json" } });
  if (!got || got.status !== 200) return "";
  return cleanName(got.body.name) || cleanName(got.body.nickname) || cleanName(got.body.preferred_username);
}

// The provider's sign-out address, kept in a cookie beside the session it
// belongs to, with this server's mark on it. Signing out then needs nothing
// from the provider's description, which may be out of reach on the day:
// the session here would end and the one at the provider would not.
const SIGN_OUT = /^([A-Za-z0-9_-]{1,1400})\.([A-Za-z0-9_-]{43})$/;
const outMark = (s: Settings, address: string) => b64(createHmac("sha256", s.clientSecret).update(`zentik sign-out v1\n${address}`).digest());
export const keepSignOut = (s: Settings, endSession: string): string => `${b64(Buffer.from(endSession))}.${outMark(s, endSession)}`;
export function keptSignOut(s: Settings, cookie: string | undefined | null): string | null {
  const m = SIGN_OUT.exec(cookie ?? "");
  if (!m) return null;
  const address = Buffer.from(m[1]!, "base64url").toString();
  return same(m[2]!, outMark(s, address)) ? address : null;
}

// Where this session signs out at the provider: the address kept with it,
// and only for a session with none, the provider's description as it is
// read now. Null when neither is to be had.
export async function signOutAddress(s: Settings, kept: string | undefined | null, found: () => Promise<Found>): Promise<string | null> {
  const address = keptSignOut(s, kept);
  if (address) return address;
  const now = await found();
  return now.ok ? now.endpoints.endSession : null;
}

// Where to send a person so that the provider forgets them too.
export function signOutURL(s: Settings, endSession: string, idToken: string | undefined | null): string {
  const url = new URL(endSession);
  // With the ID token the provider knows whose session to end and need not
  // ask the person to confirm.
  if (idToken && idToken.length <= MAX_TOKEN && JWT.test(idToken)) url.searchParams.set("id_token_hint", idToken);
  url.searchParams.set("client_id", s.clientId);
  url.searchParams.set("post_logout_redirect_uri", afterSignOut(s));
  return url.toString();
}

// Whether a request to begin a sign-in came from this app's own page. A
// browser says where a request came from; the answer is compared with this
// app's own address, and with nothing a proxy in between might write.
export function ownPage(header: (name: string) => string | null, s: Pick<Settings, "publicURL">): boolean {
  const site = header("sec-fetch-site");
  if (site) return site === "same-origin";
  const origin = header("origin");
  if (!origin) return true; // not a browser, so nobody's cookies are at stake
  return origin === s.publicURL;
}

// Whether the tracker takes this token. A session begins only when it
// does. "yes" is the tracker's own 200, or its own refusal of a login it
// knows but will not serve here (an agent's); 401 is "no"; anything else,
// from whatever answers at that address, is "unreachable".
export async function trackerTakes(base: string, token: string, fetcher: Fetcher = fetch): Promise<"yes" | "no" | "unreachable"> {
  const got = await askJSON(fetcher, `${base}/v1/me`, { method: "GET", headers: { authorization: `Bearer ${token}`, accept: "application/json" } });
  if (!got) return "unreachable";
  if (got.status === 200) return "yes";
  if (got.status === 401) return "no";
  const error = got.body.error;
  const code = typeof error === "object" && error !== null ? (error as Record<string, unknown>).code : undefined;
  return got.status === 403 && code === "forbidden" ? "yes" : "unreachable";
}
