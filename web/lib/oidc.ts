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
// are capped, addresses must be https (or http on this machine), and no
// text of theirs is ever shown.

import { createHash, randomBytes, timingSafeEqual } from "node:crypto";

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
const OIDC_NAMES = ["ZENTIK_OIDC_ISSUER", "ZENTIK_OIDC_CLIENT_ID", "ZENTIK_OIDC_CLIENT_SECRET", "ZENTIK_OIDC_AUDIENCE"] as const;

// readSettings reads the five settings. They come together or not at all:
// a half-configured sign-in is a fault, said on the sign-in page, and signs
// nobody in. So is asking for the development sign-in at the same time.
export function readSettings(env: Record<string, string | undefined>): Read {
  const get = (name: string) => (env[name] ?? "").trim();
  if (OIDC_NAMES.every((name) => !get(name))) return { mode: "off" };
  const fault = (text: string): Read => ({ mode: "fault", fault: text });
  const missing = [...OIDC_NAMES, "ZENTIK_PUBLIC_URL"].filter((name) => !get(name));
  if (missing.length > 0) return fault(`Sign-in through a provider needs ${missing.join(", ")} as well.`);
  if (env.ZENTIK_DEV_SIGNIN === "1") {
    return fault("ZENTIK_DEV_SIGNIN and a sign-in provider are both set. Choose one: the development sign-in asks for no proof.");
  }
  if (get("ZENTIK_INSECURE_COOKIE")) {
    return fault("ZENTIK_INSECURE_COOKIE is for the development sign-in. Remove it: with a provider, cookies follow ZENTIK_PUBLIC_URL.");
  }
  for (const name of [...OIDC_NAMES, "ZENTIK_PUBLIC_URL"]) {
    if (get(name).length > MAX_SETTING || /[\u0000-\u0020\u007f]/.test(get(name))) return fault(`${name} is not a value a provider would give.`);
  }
  const issuer = get("ZENTIK_OIDC_ISSUER");
  if (!endpointOK(issuer)) return fault("ZENTIK_OIDC_ISSUER must be an https address, or http on this machine.");
  const publicURL = tokenSafeURL(get("ZENTIK_PUBLIC_URL"));
  if (!publicURL || new URL(publicURL).pathname !== "/") {
    return fault("ZENTIK_PUBLIC_URL must be this app's own address with nothing after it: https, or http on this machine.");
  }
  if (get("ZENTIK_OIDC_CLIENT_SECRET").length < MIN_SECRET) {
    return fault(`ZENTIK_OIDC_CLIENT_SECRET must be at least ${MIN_SECRET} characters.`);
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

// An address this app will send a person, a code or a secret to.
function endpointOK(address: unknown): address is string {
  if (typeof address !== "string" || address.length > 2000) return false;
  let url: URL;
  try {
    url = new URL(address);
  } catch {
    return false;
  }
  if (url.username || url.password || url.hash) return false;
  // tokenSafeURL holds the rule for the scheme and the host.
  return tokenSafeURL(`${url.origin}${url.pathname}`) !== null;
}

export const redirectURI = (s: Settings) => `${s.publicURL}/sign-in/callback`;
export const afterSignOut = (s: Settings) => `${s.publicURL}/sign-in`;

export interface Endpoints {
  authorization: string;
  token: string;
  userinfo: string | null;
  endSession: string | null;
}

export type Fetcher = (url: string, init?: RequestInit) => Promise<Response>;

const MAX_ANSWER = 64 * 1024;
const WAIT_MS = 10_000;

// ask sends one request to the provider and reads a JSON object of bounded
// size. It never follows a redirect: a code or a secret is sent to the
// address that was checked and to no other.
async function ask(fetcher: Fetcher, url: string, init: RequestInit): Promise<{ status: number; body: Record<string, unknown> } | null> {
  let res: Response;
  try {
    res = await fetcher(url, { ...init, cache: "no-store", redirect: "error", signal: AbortSignal.timeout(WAIT_MS) });
  } catch {
    return null;
  }
  const reader = res.body?.getReader();
  if (!reader) return null;
  const parts: Uint8Array[] = [];
  let size = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > MAX_ANSWER) {
        await reader.cancel().catch(() => undefined);
        return null;
      }
      parts.push(value);
    }
  } catch {
    return null;
  }
  let body: unknown;
  try {
    body = JSON.parse(Buffer.concat(parts).toString("utf8"));
  } catch {
    return null;
  }
  if (typeof body !== "object" || body === null || Array.isArray(body)) return null;
  return { status: res.status, body: body as Record<string, unknown> };
}

// discover reads the provider's own description of itself. The document
// must name the issuer that was configured, letter for letter, or it is
// somebody else's.
export async function discover(s: Settings, fetcher: Fetcher = fetch): Promise<Endpoints | null> {
  const got = await ask(fetcher, `${s.issuer.replace(/\/+$/, "")}/.well-known/openid-configuration`, { method: "GET" });
  if (!got || got.status !== 200) return null;
  const doc = got.body;
  if (doc.issuer !== s.issuer) return null;
  if (!endpointOK(doc.authorization_endpoint) || !endpointOK(doc.token_endpoint)) return null;
  const methods = doc.code_challenge_methods_supported;
  if (methods !== undefined && !(Array.isArray(methods) && methods.includes("S256"))) return null;
  const optional = (v: unknown) => (v === undefined || v === null ? null : endpointOK(v) ? v : undefined);
  const userinfo = optional(doc.userinfo_endpoint);
  const endSession = optional(doc.end_session_endpoint);
  // An optional address that is there and bad is not skipped: the document
  // is not one to rely on.
  if (userinfo === undefined || endSession === undefined) return null;
  return { authorization: doc.authorization_endpoint, token: doc.token_endpoint, userinfo, endSession };
}

const b64 = (b: Buffer) => b.toString("base64url");

// What must survive the trip to the provider and back, kept in a cookie
// scripts cannot read: the state, which ties the answer to this browser,
// and the PKCE verifier, which ties the code to this app.
export interface Pending {
  state: string;
  verifier: string;
}

const PENDING = /^([A-Za-z0-9_-]{43})\.([A-Za-z0-9_-]{43})$/;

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
  return { url: url.toString(), cookie: `${state}.${verifier}` };
}

export function readPending(cookie: string | undefined | null): Pending | null {
  const m = PENDING.exec(cookie ?? "");
  return m ? { state: m[1]!, verifier: m[2]! } : null;
}

// Why a sign-in did not finish. Each is a fixed sentence on the sign-in
// page; nothing the provider or the browser sent is repeated there.
export type Problem = "stopped" | "restart" | "provider" | "refused" | "server";
export const PROBLEMS: readonly Problem[] = ["stopped", "restart", "provider", "refused", "server"];

// idToken is "" when the provider sent none, or one too long to keep. It is
// never read here and never sent to the tracker: its one use is to tell the
// provider, at sign-out, which session to end.
export type Finished = { ok: true; token: string; seconds: number; idToken: string } | { ok: false; problem: Problem };

const MAX_CODE = 2048;
// A cookie holds about 4,096 bytes with its name and attributes.
export const MAX_TOKEN = 3600;
const MAX_SECONDS = 12 * 60 * 60;
const JWT = /^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$/;

const same = (a: string, b: string) => {
  const x = Buffer.from(a);
  const y = Buffer.from(b);
  return x.length === y.length && timingSafeEqual(x, y);
};

// finish takes what came back to /sign-in/callback and, if it is the answer
// to a sign-in this browser began, trades the code for a token.
export async function finish(
  s: Settings,
  e: Endpoints,
  back: { code: string | null; state: string | null; error: string | null },
  cookie: string | undefined | null,
  fetcher: Fetcher = fetch,
): Promise<Finished> {
  const fail = (problem: Problem): Finished => ({ ok: false, problem });
  const pending = readPending(cookie);
  // No cookie: the sign-in was begun elsewhere, or too long ago.
  if (!pending) return fail("restart");
  // The state is checked before anything else the answer says is believed,
  // an error included.
  if (!back.state || back.state.length > 200 || !same(back.state, pending.state)) return fail("restart");
  if (back.error) return fail(back.error === "access_denied" ? "stopped" : "provider");
  if (!back.code || back.code.length > MAX_CODE) return fail("provider");

  const got = await ask(fetcher, e.token, {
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
  // A token is three base64url parts. Anything else is not a token the
  // tracker could check, such as the opaque one a provider gives when it
  // was not told which API the token is for.
  if (token.length > MAX_TOKEN || !JWT.test(token)) return fail("provider");
  if (typeof expires !== "number" || !Number.isFinite(expires) || expires < 60) return fail("provider");
  const id = got.body.id_token;
  const idToken = typeof id === "string" && id.length <= MAX_TOKEN && JWT.test(id) ? id : "";
  return { ok: true, token, seconds: Math.min(Math.floor(expires), MAX_SECONDS), idToken };
}

export const MAX_NAME = 80; // the tracker's own limit for a member's name

// cleanName makes a provider's text safe to offer as a person's name: one
// line, no control characters, no longer than the tracker takes.
export function cleanName(v: unknown): string {
  if (typeof v !== "string") return "";
  const one = v
    .replace(/[\u0000-\u001f\u007f-\u009f\u200b-\u200f\u2028-\u202f\u2066-\u2069\ufeff]/g, " ")
    .replace(/\s+/g, " ")
    .trim();
  return [...one].slice(0, MAX_NAME).join("").trim();
}

// nameOf asks the provider what to call the person, when they set up a
// team. It is a courtesy: without an answer the tracker names them itself.
export async function nameOf(e: Endpoints, token: string, fetcher: Fetcher = fetch): Promise<string> {
  if (!e.userinfo) return "";
  const got = await ask(fetcher, e.userinfo, { method: "GET", headers: { authorization: `Bearer ${token}`, accept: "application/json" } });
  if (!got || got.status !== 200) return "";
  return cleanName(got.body.name) || cleanName(got.body.nickname) || cleanName(got.body.preferred_username);
}

// Where to send a person so that the provider forgets them too. Without
// this, "Sign in" after "Sign out" would sign the same person straight back
// in on a shared computer.
export function signOutURL(s: Settings, e: Endpoints, idToken: string | undefined | null): string | null {
  if (!e.endSession) return null;
  const url = new URL(e.endSession);
  // With the ID token the provider knows whose session to end and need not
  // ask the person to confirm.
  if (idToken && idToken.length <= MAX_TOKEN && JWT.test(idToken)) url.searchParams.set("id_token_hint", idToken);
  url.searchParams.set("client_id", s.clientId);
  url.searchParams.set("post_logout_redirect_uri", afterSignOut(s));
  return url.toString();
}
