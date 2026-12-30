// A stand-in for a hosted OpenID Connect provider, for the sign-in checks.
// It follows the parts of the protocol Zentik relies on and refuses what a
// real provider would refuse: a wrong client secret, a code used twice, a
// PKCE verifier that does not match, an address it was not told about.
//
// It shapes its tokens the way Auth0 does: an issuer that ends in a slash,
// a subject with a bar in it, an access token whose audience is a list, and
// no name inside the access token. Whether Auth0 itself behaves as this
// stand-in does is not something these checks can show.
//
// It signs with a key made when it starts, and nothing here is a real login.

import { createHash, createSign, generateKeyPairSync, randomBytes } from "node:crypto";
import { createServer } from "node:http";

const need = (name) => {
  const v = process.env[name];
  if (!v) throw new Error(`${name} is not set`);
  return v;
};
const PORT = Number(need("PROVIDER_PORT"));
const CLIENT_ID = need("ZENTIK_OIDC_CLIENT_ID");
const CLIENT_SECRET = need("ZENTIK_OIDC_CLIENT_SECRET");
const AUDIENCE = need("ZENTIK_OIDC_AUDIENCE");
const WEB = need("ZENTIK_PUBLIC_URL");
const ISSUER = `http://127.0.0.1:${PORT}/`;

const { privateKey, publicKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
const KID = randomBytes(8).toString("hex");
const b64 = (v) => Buffer.from(typeof v === "string" ? v : JSON.stringify(v)).toString("base64url");
function sign(claims) {
  const head = `${b64({ alg: "RS256", typ: "JWT", kid: KID })}.${b64(claims)}`;
  return `${head}.${createSign("RSA-SHA256").update(head).sign(privateKey).toString("base64url")}`;
}

// What the next sign-in will meet. The checks set it before they begin one.
//   mode: "ok" | "deny" | "wrong-audience" | "opaque" | "no-id-token"
//         | "long-life" (a token that lasts a day, as Auth0's does unless told otherwise)
//         | "no-name" (the user-info address answers "too many requests")
//         | "other-app" (a token for the right API, issued to another application)
let next = { mode: "ok", sub: "auth0|nobody", name: "" };
const codes = new Map(); // code -> what it was issued for; used once
const tokens = new Map(); // access token -> who it names
let log = [];

const json = (res, status, body) => {
  res.writeHead(status, { "content-type": "application/json", "cache-control": "no-store" });
  res.end(JSON.stringify(body));
};
const away = (res, to) => {
  res.writeHead(302, { location: to, "cache-control": "no-store" });
  res.end();
};
async function body(req) {
  const parts = [];
  for await (const part of req) parts.push(part);
  return Buffer.concat(parts).toString("utf8");
}

createServer(async (req, res) => {
  const url = new URL(req.url, ISSUER);
  const q = Object.fromEntries(url.searchParams);
  try {
    if (url.pathname === "/.well-known/openid-configuration") {
      return json(res, 200, {
        issuer: ISSUER,
        authorization_endpoint: `${ISSUER}authorize`,
        token_endpoint: `${ISSUER}oauth/token`,
        userinfo_endpoint: `${ISSUER}userinfo`,
        end_session_endpoint: `${ISSUER}oidc/logout`,
        jwks_uri: `${ISSUER}.well-known/jwks.json`,
        response_types_supported: ["code"],
        subject_types_supported: ["public"],
        id_token_signing_alg_values_supported: ["RS256"],
        code_challenge_methods_supported: ["S256", "plain"],
      });
    }
    if (url.pathname === "/.well-known/jwks.json") {
      return json(res, 200, { keys: [{ ...publicKey.export({ format: "jwk" }), kid: KID, alg: "RS256", use: "sig" }] });
    }
    if (url.pathname === "/authorize") {
      const wrong =
        q.client_id !== CLIENT_ID ? "client_id" :
        q.redirect_uri !== `${WEB}/sign-in/callback` ? "redirect_uri" :
        q.response_type !== "code" ? "response_type" :
        q.audience !== AUDIENCE ? "audience" :
        q.code_challenge_method !== "S256" ? "code_challenge_method" :
        !/^[A-Za-z0-9_-]{43}$/.test(q.code_challenge ?? "") ? "code_challenge" :
        !(q.scope ?? "").split(" ").includes("openid") ? "scope" :
        !q.state ? "state" : "";
      log.push({ what: "authorize", wrong, state: q.state ?? "" });
      if (wrong) return json(res, 400, { error: "invalid_request", wrong });
      const back = new URL(q.redirect_uri);
      back.searchParams.set("state", q.state);
      if (next.mode === "deny") {
        back.searchParams.set("error", "access_denied");
        back.searchParams.set("error_description", "<b>The person said no.</b>");
        return away(res, back.toString());
      }
      const code = randomBytes(24).toString("base64url");
      codes.set(code, { ...next, challenge: q.code_challenge, redirect_uri: q.redirect_uri });
      back.searchParams.set("code", code);
      return away(res, back.toString());
    }
    if (url.pathname === "/oauth/token" && req.method === "POST") {
      const form = Object.fromEntries(new URLSearchParams(await body(req)));
      const issued = codes.get(form.code);
      codes.delete(form.code);
      const wrong =
        form.grant_type !== "authorization_code" ? "grant_type" :
        form.client_id !== CLIENT_ID ? "client_id" :
        form.client_secret !== CLIENT_SECRET ? "client_secret" :
        !issued ? "code" :
        form.redirect_uri !== issued.redirect_uri ? "redirect_uri" :
        createHash("sha256").update(form.code_verifier ?? "").digest("base64url") !== issued.challenge ? "code_verifier" : "";
      log.push({ what: "token", wrong });
      if (wrong) return json(res, 403, { error: "invalid_grant", wrong });
      const now = Math.floor(Date.now() / 1000);
      const life = issued.mode === "long-life" ? 86400 : 3600;
      const access =
        issued.mode === "opaque"
          ? randomBytes(24).toString("base64url")
          : sign({
              iss: ISSUER,
              sub: issued.sub,
              aud: [issued.mode === "wrong-audience" ? "https://another-api.example.com" : AUDIENCE, `${ISSUER}userinfo`],
              iat: now,
              exp: now + life,
              azp: issued.mode === "other-app" ? "another-application" : CLIENT_ID,
              scope: "openid profile",
            });
      tokens.set(access, { sub: issued.sub, name: issued.name, mode: issued.mode });
      const out = { access_token: access, token_type: "Bearer", expires_in: life, scope: "openid profile" };
      if (issued.mode !== "no-id-token") {
        out.id_token = sign({ iss: ISSUER, sub: issued.sub, aud: CLIENT_ID, iat: now, exp: now + 3600, name: issued.name });
      }
      return json(res, 200, out);
    }
    if (url.pathname === "/userinfo") {
      const who = tokens.get((req.headers.authorization ?? "").replace(/^Bearer /, ""));
      log.push({ what: "userinfo", known: Boolean(who) });
      if (!who) return json(res, 401, { error: "invalid_token" });
      if (who.mode === "no-name") return json(res, 429, { error: "too_many_requests" });
      return json(res, 200, { sub: who.sub, name: who.name, nickname: "nick" });
    }
    if (url.pathname === "/oidc/logout") {
      log.push({ what: "logout", ...q });
      if (q.client_id !== CLIENT_ID || q.post_logout_redirect_uri !== `${WEB}/sign-in`) return json(res, 400, { error: "invalid_request" });
      return away(res, q.post_logout_redirect_uri);
    }
    // For the checks only.
    if (url.pathname === "/control" && req.method === "POST") {
      next = JSON.parse(await body(req));
      log = [];
      return json(res, 200, {});
    }
    if (url.pathname === "/log") return json(res, 200, log);
    return json(res, 404, { error: "not_found" });
  } catch (e) {
    return json(res, 500, { error: String(e) });
  }
}).listen(PORT, "127.0.0.1");
