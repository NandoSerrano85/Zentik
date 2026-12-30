import { redirect } from "next/navigation";

import { Front } from "@/components/Front";
import { Landing } from "@/components/Landing";
import { sessionToken, tracker } from "@/lib/server";
import type { Boot } from "@/lib/types";

export const dynamic = "force-dynamic";

interface Me {
  workspaces: { workspace: { slug: string } }[];
}

// The front door. Someone who is not signed in is shown what Zentik is;
// that page reads nothing from the tracker. Everyone else is sent to their
// project, or to the step that gets them one.
export default async function Home() {
  if (!(await sessionToken())) return <Landing />;
  const me = await tracker<Me>("/me");
  // A session that has ended is no session: the same page, not a way round
  // to sign-in that the link "What Zentik is" would run into.
  if (me.status === 401) return <Landing />;
  if (me.status === 403) redirect("/sign-in?refused=agent");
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
  const first = me.data.workspaces[0];
  if (!first) redirect("/start");
  const slug = first.workspace.slug;
  const boot = await tracker<Boot>(`/workspaces/${slug}`);
  const project = boot.data?.projects[0];
  if (!project) redirect(`/start?workspace=${encodeURIComponent(slug)}`);
  redirect(`/w/${slug}/${project.key}`);
}
