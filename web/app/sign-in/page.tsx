import { PROBLEMS, type Problem } from "@/lib/oidc";
import { devSignIn, devSignInHere, providerSignIn } from "@/lib/server";

import { SignInForm } from "./form";

export const dynamic = "force-dynamic";
export const metadata = { title: "Sign in · Zentik" };

// Why a sign-in did not finish. Fixed sentences: nothing the provider or
// the address bar said is repeated here.
const WHY: Record<Problem, string> = {
  stopped: "Sign-in was stopped before it finished, so you are not signed in. Sign in again when you are ready.",
  restart: "That sign-in did not start in this browser, or took longer than 10 minutes, so it was not used. Sign in again.",
  provider: "The sign-in provider did not answer as Zentik expects, so you are not signed in. Try again in a moment.",
  refused: "The sign-in provider signed you in, but Zentik's server did not accept it. Their settings do not match. Tell whoever runs this server.",
  server: "Zentik's server is not answering, so you are not signed in. Try again in a moment.",
};

export default async function SignIn({ searchParams }: { searchParams: Promise<{ refused?: string; problem?: string }> }) {
  const { refused, problem } = await searchParams;
  const provider = providerSignIn();
  const why = provider.mode === "on" && PROBLEMS.includes(problem as Problem) ? WHY[problem as Problem] : "";
  return (
    <main className="page">
      <p className="brand">Zentik</p>
      <h1 className="head">Sign in</h1>
      {refused === "agent" && (
        <p className="err" role="alert">
          That login belongs to an agent. Agents reach Zentik through its MCP server; this screen is for people.
        </p>
      )}
      {why && (
        <p className="err" role="alert">
          {why}
        </p>
      )}
      {provider.mode === "on" ? (
        <form method="post" action="/sign-in/start">
          <p className="sub">Zentik uses your team&apos;s sign-in provider. You sign in there and come straight back.</p>
          <div className="actions">
            <button className="go" type="submit">
              Sign in
            </button>
          </div>
        </form>
      ) : provider.mode === "fault" ? (
        <p className="sub">Sign-in is set up wrongly on this server, so nobody can sign in. {provider.fault}</p>
      ) : (await devSignInHere()) ? (
        <SignInForm />
      ) : devSignIn() ? (
        <p className="sub">
          This server uses the development sign-in, which asks for a name and no proof. It answers only the machine Zentik runs on:
          open it there, at localhost.
        </p>
      ) : (
        <p className="sub">
          Sign-in is not set up on this server. Give it a sign-in provider, or run Zentik on your own machine with the development
          sign-in. The README describes both.
        </p>
      )}
    </main>
  );
}
