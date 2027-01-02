import type { Metadata } from "next";
import { notFound, redirect } from "next/navigation";

import { Front } from "@/components/Front";
import { PeopleDesk } from "@/components/PeopleDesk";
import { anyOf, mayOwn, owners } from "@/lib/access";
import { tracker } from "@/lib/server";
import type { Boot, Person } from "@/lib/types";

export const dynamic = "force-dynamic";
export const metadata: Metadata = { title: "People · Zentik" };

const ID = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;

// Who is here, what each may do and which projects they open. The tracker
// answers owners only; anybody else is told whom to ask.
export default async function PeoplePage({ params, searchParams }: { params: Promise<{ workspace: string; rest?: string[] }>; searchParams: Promise<{ from?: string }> }) {
  const { workspace, rest = [] } = await params;
  if (!/^[a-z0-9-]{3,40}$/.test(workspace) || rest.length > 1 || (rest[0] && rest[0] !== "new" && !ID.test(rest[0]))) notFound();
  const boot = await tracker<Boot>(`/workspaces/${workspace}`);
  if (boot.status === 401) redirect("/sign-in");
  if (boot.status === 403) redirect("/sign-in?refused=agent");
  if (boot.status === 404) notFound();
  const got = boot.data && mayOwn(boot.data.me) ? await tracker<{ people: Person[]; by_link?: boolean }>(`/workspaces/${workspace}/people`) : null;
  if (!boot.data || (got && !got.data && got.status !== 403)) {
    return (
      <Front>
        <h1 className="head">Zentik is not answering</h1>
        <p className="sub">{boot.error?.message ?? got?.error?.message}</p>
        <div className="actions">
          <a className="go" href="">
            Try again
          </a>
        </div>
      </Front>
    );
  }
  if (!got?.data) {
    return (
      <Front>
        <h1 className="head">Only an owner manages people</h1>
        <p className="sub">Ask {anyOf(owners(boot.data.members)) || "an owner"} to add somebody or to change what they can do.</p>
        <div className="actions">
          <a className="go" href="/">
            Back to your project
          </a>
        </div>
      </Front>
    );
  }
  const { from } = await searchParams;
  const back = boot.data.projects.find((p) => p.key === from) ?? boot.data.projects[0] ?? null;
  return <PeopleDesk slug={workspace} me={boot.data.me.id} projects={boot.data.projects} back={back} people={got.data.people} byLink={got.data.by_link === true} />;
}
