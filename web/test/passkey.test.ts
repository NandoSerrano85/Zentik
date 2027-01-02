import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import { test } from "node:test";

import { fromMade, fromShown, toBytes, toCreate, toShow, toText, whyNot } from "../lib/passkey.ts";

const bytes = (n: number) => Uint8Array.from(randomBytes(n)).buffer;
const b64 = (b: ArrayBuffer) => Buffer.from(b).toString("base64url");

test("bytes go to the tracker's spelling and back, whatever they are", () => {
  for (let n = 0; n < 70; n++) {
    const b = bytes(n);
    assert.equal(toText(b), b64(b));
    assert.deepEqual(Buffer.from(toBytes(b64(b))), Buffer.from(b));
  }
});

test("what the tracker asks is what the browser is given, with bytes where it wants bytes", () => {
  const [challenge, id] = [bytes(56), bytes(16)];
  const rest = { rp: { name: "Zentik", id: "zentik.example.com" }, authenticatorSelection: { userVerification: "required", residentKey: "required" }, attestation: "none" };
  const create = toCreate({ challenge: b64(challenge), user: { id: b64(id), name: "Ana · Checkout", displayName: "Ana · Checkout" }, ...rest });
  assert.deepEqual(Buffer.from(create.challenge as Uint8Array), Buffer.from(challenge));
  assert.deepEqual(Buffer.from(create.user.id as Uint8Array), Buffer.from(id));
  assert.equal(create.user.name, "Ana · Checkout");
  assert.deepEqual({ rp: create.rp, authenticatorSelection: create.authenticatorSelection, attestation: create.attestation }, rest);
  const show = toShow({ challenge: b64(challenge), rpId: "zentik.example.com", userVerification: "required" });
  assert.deepEqual([show.rpId, show.userVerification], ["zentik.example.com", "required"]);
});

test("the device's answer is sent whole, and nothing else is", () => {
  const [rawId, clientDataJSON, attestationObject, authenticatorData, signature, userHandle] = [32, 90, 200, 37, 70, 16].map(bytes) as [ArrayBuffer, ArrayBuffer, ArrayBuffer, ArrayBuffer, ArrayBuffer, ArrayBuffer];
  const like = (response: object) => ({ id: b64(rawId), rawId, type: "public-key", authenticatorAttachment: "platform", response }) as unknown as PublicKeyCredential;
  const head = { id: b64(rawId), rawId: b64(rawId), type: "public-key", clientExtensionResults: {} };
  assert.deepEqual(fromMade(like({ clientDataJSON, attestationObject })), { ...head, response: { clientDataJSON: b64(clientDataJSON), attestationObject: b64(attestationObject) } });
  const shown = { clientDataJSON: b64(clientDataJSON), authenticatorData: b64(authenticatorData), signature: b64(signature) };
  assert.deepEqual(fromShown(like({ clientDataJSON, authenticatorData, signature, userHandle })), { ...head, response: { ...shown, userHandle: b64(userHandle) } });
  assert.deepEqual(fromShown(like({ clientDataJSON, authenticatorData, signature, userHandle: null })), { ...head, response: { ...shown, userHandle: "" } });
});

test("a device that gives no answer is explained, and its own words are not repeated", () => {
  for (const name of ["NotAllowedError", "AbortError", "SecurityError", "NotSupportedError", "Whatever"]) {
    for (const doing of ["make", "show"] as const) {
      const says = whyNot(new DOMException("the browser's own words", name), doing);
      assert.ok(says.length > 20 && !says.includes("own words"), says);
    }
  }
  assert.match(whyNot(new DOMException("", "NotAllowedError"), "make"), /the link still works/);
  assert.match(whyNot(new DOMException("", "SecurityError"), "show"), /address/);
  assert.ok(whyNot(null, "show"));
});
