import { redirect } from "next/navigation";
import { cache } from "react";

import { signOut } from "@/app/actions";
import { Front } from "@/components/Front";
import { Landing } from "@/components/Landing";
import { anyOf, mayOwn, owners } from "@/lib/access";
import { sessionToken, tracker } from "@/lib/server";
import type { Boot } from "@/lib/types";

export const dynamic = "force-dynamic";

interface Me {
  workspaces: { workspace: { slug: string } }[];
}

// Asked once for the title and the page together, and only with a session.
const whoIs = cache(() => tracker<Me>("/me"));

// The title says that a login was refused, as it does on sign-in: text that
// is there when a page loads is not always announced, and the title is.
export async function generateMetadata() {
  const refused = (await sessionToken()) && (await whoIs()).status === 403;
  return refused ? { title: "Not signed in · Zentik" } : {};
}

// The front door. Someone who is not signed in is shown what Zentik is;
// that page reads nothing from the tracker. Everyone else is sent to their
// project, or to the step that gets them one.
export default async function Home() {
  if (!(await sessionToken())) return <Landing />;
  const me = await whoIs();
  // A session that has ended is no session: the same page, not a way round
  // to sign-in that the link "What Zentik is" would run into.
  if (me.status === 401) return <Landing signedOut />;
  // An agent's login is told so here, on the same page. Sending it to sign-in
  // would send it round: that page links back to this one.
  if (me.status === 403) return <Landing agentLogin />;
  if (!me.data) {
    return (
      <Front>
        <h1 className="head">Zentik is not answering</h1>
        <p className="sub">{me.error?.message}</p>
        <div className="actions">
          <a className="go" href="/">
            Try again
          </a>
        </div>
      </Front>
    );
  }
  // With a passkey there is always one: without any, the tracker says 401.
  if (me.data.workspaces.length === 0) redirect("/start");
  // The first project they can open, in the first workspace that has one.
  const boots: Boot[] = [];
  for (const { workspace } of me.data.workspaces) {
    const boot = await tracker<Boot>(`/workspaces/${workspace.slug}`);
    if (!boot.data) continue;
    const project = boot.data.projects[0];
    if (project) redirect(`/w/${workspace.slug}/${project.key}`);
    boots.push(boot.data);
  }
  // None anywhere. An owner makes one; anybody else has to be given one.
  const own = boots.find((b) => mayOwn(b.me));
  if (own) redirect(`/start?workspace=${encodeURIComponent(own.workspace.slug)}`);
  const team = boots[0];
  return (
    <Front>
      <h1 className="head">No project is open to you yet</h1>
      <p className="sub">
        {team
          ? `You are in ${team.workspace.name}. Ask ${anyOf(owners(team.members)) || "an owner"} to choose which projects you can open.`
          : "Your workspace could not be read. Try again in a moment."}
      </p>
      <div className="actions">
        <a className="go" href="/">
          Look again
        </a>
        <form action={signOut}>
          <button type="submit" className="lnk">
            Sign out
          </button>
        </form>
      </div>
    </Front>
  );
}
