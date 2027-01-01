"use server";

import { redirect } from "next/navigation";

import { nameOf, signOutAddress, signOutURL } from "@/lib/oidc";
import { devSignIn, devSignInHere, endAtTracker, endSession, passkeySignIn, providerFound, providerSignIn, sessionToken, signDevToken, startSession, tracker } from "@/lib/server";

export interface FormState {
  error: string;
  field: string;
}

// Dev sign-in: a name is the whole login. It exists so the app can be run
// on a laptop without a sign-in provider, and is off unless the server was
// started with ZENTIK_DEV_SIGNIN=1 and no provider. Sign-in through a
// provider does not pass through here; see app/sign-in/start.
export async function signIn(_: FormState, form: FormData): Promise<FormState> {
  if (!devSignIn()) return { error: "Sign-in is not set up on this server.", field: "" };
  if (!(await devSignInHere())) {
    return { error: "The development sign-in answers only the machine Zentik runs on. Open it there, at localhost.", field: "" };
  }
  const name = String(form.get("name") ?? "").replace(/\s+/g, " ").trim();
  if (!name) return { error: "Type your name to sign in.", field: "name" };
  if (name.length > 40) return { error: "Use 40 characters or fewer.", field: "name" };
  const slug = name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
  if (!slug) return { error: "Use letters or digits in your name.", field: "name" };
  await startSession(signDevToken(`dev:${slug}`, name));
  redirect("/");
}

// Signing out ends this app's session first, whatever the provider then
// does, and then asks the provider to end its own, so that the next person
// at this browser is asked who they are. A provider with no sign-out of its
// own is not used for sign-in at all; see discover in lib/oidc.ts.
export async function signOut(): Promise<void> {
  const token = await sessionToken();
  const { idToken, out } = await endSession();
  await endAtTracker(token ?? undefined);
  const p = providerSignIn();
  if (p.mode === "on") {
    // The address kept with the session, so that this does not depend on
    // reaching the provider now.
    const address = await signOutAddress(p.settings, out, () => providerFound(p.settings));
    if (address) redirect(signOutURL(p.settings, address, idToken));
  }
  redirect("/sign-in");
}

const NO_NAME =
  "The sign-in provider did not say what to call you, so the workspace was not made. Try again in a moment. If it keeps happening, tell whoever runs this server.";

// What the provider calls the signed-in person, for their first workspace.
// A token from a provider often carries no name; without one the tracker
// would have to call them by their login's identifier, which nobody in the
// workspace should be shown. So with no name, no workspace is made.
//
// The tracker is asked first. The provider is sent nothing on the strength
// of a cookie the tracker would not take.
async function nameFromProvider(): Promise<{ name: string } | { error: string }> {
  const p = providerSignIn();
  if (p.mode !== "on") return { name: "" };
  const me = await tracker<unknown>("/me");
  if (me.status === 401) redirect("/sign-in");
  if (!me.data) return { error: me.error?.message ?? "" };
  const token = await sessionToken();
  const found = await providerFound(p.settings);
  const name = found.ok && token ? await nameOf(found.endpoints, token) : "";
  return name ? { name } : { error: NO_NAME };
}
// First run: a workspace, then its first project. When the workspace was
// made on an earlier try, only the project is made.
export async function setUp(_: FormState, form: FormData): Promise<FormState> {
  const text = (name: string) => String(form.get(name) ?? "").trim();
  let slug = text("workspace");
  const key = text("key").toUpperCase();
  if (!text("project")) return { error: "Give the project a name.", field: "project" };
  if (!/^[A-Z][A-Z0-9]{1,9}$/.test(key)) {
    return { error: "Use 2 to 10 letters or digits for the key, starting with a letter, such as CHK.", field: "key" };
  }
  if (!slug && passkeySignIn().mode !== "off") return { error: "Whoever runs this server makes its workspaces. Ask them for another.", field: "" };
  if (!slug) {
    const called = await nameFromProvider();
    if ("error" in called) return { error: called.error, field: "" };
    const member_name = called.name;
    const made = await tracker<{ workspace: { slug: string } }>("/workspaces", {
      method: "POST",
      json: member_name ? { name: text("team"), member_name } : { name: text("team") },
    });
    if (made.status === 401) redirect("/sign-in");
    if (!made.data) {
      // The address is made from the name, so a taken address means the name.
      const taken = made.error?.code === "conflict";
      return { error: taken ? "Another team already uses that name here. Choose a different one." : made.error?.message ?? "", field: made.error?.field === "slug" || taken ? "team" : made.error?.field === "name" ? "team" : "" };
    }
    slug = made.data.workspace.slug;
  }
  const project = await tracker<{ key: string }>(`/workspaces/${encodeURIComponent(slug)}/projects`, { method: "POST", json: { key, name: text("project") } });
  if (project.status === 401) redirect("/sign-in");
  if (!project.data) {
    // The workspace exists now; come back to finish with the project alone.
    if (!text("workspace")) redirect(`/start?workspace=${encodeURIComponent(slug)}&problem=project`);
    return { error: project.error?.message ?? "", field: project.error?.field === "key" ? "key" : "project" };
  }
  redirect(`/w/${slug}/${project.data.key}`);
}
