import { redirect } from "next/navigation";

import { sessionToken, tracker } from "@/lib/server";
import type { Boot } from "@/lib/types";

export const dynamic = "force-dynamic";

interface Me {
  workspaces: { workspace: { slug: string } }[];
}

// The front door: send each person to their project, or to the step that
// gets them one.
export default async function Home() {
  if (!(await sessionToken())) redirect("/sign-in");
  const me = await tracker<Me>("/me");
  if (me.status === 401) redirect("/sign-in");
  if (me.status === 403) redirect("/sign-in?refused=agent");
  if (!me.data) {
    return (
      <main className="page">
        <p className="brand">Zentik</p>
        <h1 className="head">Zentik is not answering</h1>
        <p className="sub">{me.error?.message}</p>
        <div className="actions">
          <a className="go" href="/">
            Try again
          </a>
        </div>
      </main>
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
