import { AboutZentik, Front } from "@/components/Front";
import { PROBLEMS, type Problem } from "@/lib/oidc";
import { devSignIn, devSignInHere, providerSignIn } from "@/lib/server";

import { SignInForm } from "./form";

export const dynamic = "force-dynamic";

// Why a sign-in did not finish. Fixed sentences: nothing the provider or
// the address bar said is repeated here.
const WHY: Record<Problem, string> = {
  stopped: "Sign-in was stopped before it finished, so you are not signed in. Sign in again when you are ready.",
  restart: "That sign-in did not start in this browser, or took longer than 10 minutes, so it was not used. Sign in again.",
  provider: "The sign-in provider did not answer as Zentik expects, so you are not signed in. Try again in a moment.",
  setup: "The sign-in provider and this server are not set up to work together, so nobody can sign in. Trying again will not help. Tell whoever runs this server; the reason is in its log.",
  busy: "Too many people are signing in at once, so you are not signed in. Try again in a minute.",
  refused: "The sign-in provider signed you in, but Zentik's server did not accept it. The provider's settings and this server's do not match. Tell whoever runs this server.",
  server: "Zentik's server is not answering, so you are not signed in. Try again in a moment.",
};

type Search = Promise<{ refused?: string; problem?: string }>;

function whyOf(problem: string | undefined): string {
  return providerSignIn().mode === "on" && PROBLEMS.includes(problem as Problem) ? WHY[problem as Problem] : "";
}

// The title says it too: text that is on the page when it loads is not
// always announced, and the title is.
export async function generateMetadata({ searchParams }: { searchParams: Search }) {
  const { refused, problem } = await searchParams;
  return { title: whyOf(problem) || refused === "agent" ? "Not signed in · Zentik" : "Sign in · Zentik" };
}

export default async function SignIn({ searchParams }: { searchParams: Search }) {
  const { refused, problem } = await searchParams;
  const provider = providerSignIn();
  const why = whyOf(problem);
  return (
    <Front home={false} side={<AboutZentik />}>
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
        <p className="sub">
          Sign-in is set up wrongly on this server, so nobody can sign in. Tell whoever runs it; the reason is in the server&apos;s log.
        </p>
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
      <nav className="more" aria-label="Other pages">
        <a className="lnk" href="/register">
          Get an account
        </a>
        {/* For an agent's login "/" leads straight back here. */}
        {refused !== "agent" && (
          <a className="lnk" href="/">
            What Zentik is
          </a>
        )}
      </nav>
    </Front>
  );
}
