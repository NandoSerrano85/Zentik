// Passkeys, in the browser: turns what the tracker asks into what the
// browser's own calls take, and their answer into what the tracker reads.
// Browsers differ in which of their newer helpers for this they have, and
// all of them have what is used here.

export interface Asked {
  challenge: string;
  [more: string]: unknown;
}

export function toBytes(text: string): Uint8Array<ArrayBuffer> {
  const plain = atob(text.replace(/-/g, "+").replace(/_/g, "/"));
  return Uint8Array.from(plain, (c) => c.charCodeAt(0));
}

export function toText(bytes: ArrayBuffer): string {
  let plain = "";
  for (const b of new Uint8Array(bytes)) plain += String.fromCharCode(b);
  return btoa(plain).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

export function toCreate(asked: Asked): PublicKeyCredentialCreationOptions {
  const user = asked.user as { id: string; name: string; displayName: string };
  return { ...(asked as unknown as PublicKeyCredentialCreationOptions), challenge: toBytes(asked.challenge), user: { ...user, id: toBytes(user.id) } };
}

export function toShow(asked: Asked): PublicKeyCredentialRequestOptions {
  return { ...(asked as unknown as PublicKeyCredentialRequestOptions), challenge: toBytes(asked.challenge) };
}

const named = (c: PublicKeyCredential) => ({ id: c.id, rawId: toText(c.rawId), type: c.type, clientExtensionResults: {} });

export function fromMade(c: PublicKeyCredential) {
  const r = c.response as AuthenticatorAttestationResponse;
  return { ...named(c), response: { clientDataJSON: toText(r.clientDataJSON), attestationObject: toText(r.attestationObject) } };
}

export function fromShown(c: PublicKeyCredential) {
  const r = c.response as AuthenticatorAssertionResponse;
  return {
    ...named(c),
    response: { clientDataJSON: toText(r.clientDataJSON), authenticatorData: toText(r.authenticatorData), signature: toText(r.signature), userHandle: r.userHandle ? toText(r.userHandle) : "" },
  };
}

// Why the device gave no answer, in words. A browser does not say whether
// somebody pressed Cancel or had no passkey here, so neither does this.
export function whyNot(e: unknown, doing: "make" | "show"): string {
  const name = e instanceof Error || e instanceof DOMException ? e.name : "";
  if (name === "SecurityError") return "This page is not at the address this server was set up for, so no passkey works here. Tell whoever runs it.";
  if (name === "NotSupportedError" || name === "ConstraintError") return "This device cannot keep a passkey that asks who is holding it. Use another device, such as your phone.";
  if (doing === "make") return "No passkey was made, so you are not signed in, and the link still works. Try again when you are ready.";
  return "No passkey was used, so you are not signed in. If this device has none for Zentik, use the one that has.";
}

export const NO_PASSKEYS = "This browser has no passkeys. Use a current version of Safari, Chrome, Edge or Firefox.";

export function hasPasskeys(): boolean {
  return typeof window !== "undefined" && typeof window.PublicKeyCredential === "function" && typeof navigator.credentials?.create === "function";
}
