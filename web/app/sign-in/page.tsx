import { devSignIn, devSignInHere } from "@/lib/server";

import { SignInForm } from "./form";

export const dynamic = "force-dynamic";
export const metadata = { title: "Sign in · Zentik" };

export default async function SignIn({ searchParams }: { searchParams: Promise<{ refused?: string }> }) {
  const { refused } = await searchParams;
  return (
    <main className="page">
      <p className="brand">Zentik</p>
      <h1 className="head">Sign in</h1>
      {refused === "agent" && (
        <p className="err" role="alert">
          That login belongs to an agent. Agents reach Zentik through its MCP server; this screen is for people.
        </p>
      )}
      {(await devSignInHere()) ? (
        <SignInForm />
      ) : devSignIn() ? (
        <p className="sub">
          This server uses the development sign-in, which asks for a name and no proof. It answers only the machine Zentik runs on:
          open it there, at localhost.
        </p>
      ) : (
        <p className="sub">
          Sign-in is not set up on this server. The sign-in provider has not been chosen yet; until it is, run Zentik on your own
          machine with the development sign-in described in the README.
        </p>
      )}
    </main>
  );
}
