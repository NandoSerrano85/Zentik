import type { Metadata } from "next";
import { notFound, redirect } from "next/navigation";

import { Workbench } from "@/components/Workbench";
import { tracker } from "@/lib/server";
import type { Boot, Issue, Section } from "@/lib/types";

export const dynamic = "force-dynamic";

type Params = Promise<{ workspace: string; project: string; rest?: string[] }>;

const ISSUE_KEY = /^[A-Za-z][A-Za-z0-9]{1,9}-[1-9][0-9]{0,8}$/;

async function load(params: Params) {
  const { workspace, project, rest = [] } = await params;
  if (!/^[a-z0-9-]{3,40}$/.test(workspace) || rest.length > 1) notFound();
  const boot = await tracker<Boot>(`/workspaces/${workspace}`);
  if (boot.status === 401) redirect("/sign-in");
  if (boot.status === 403) redirect("/sign-in?refused=agent");
  if (boot.status === 404) notFound();
  if (!boot.data) return { fault: boot.error?.message ?? "" } as const;
  const found = boot.data.projects.find((p) => p.key === project.toUpperCase());
  if (!found) notFound();
  // One address for each thing: the project key and issue key in capitals.
  const tail = rest[0] ?? "";
  const isIssue = ISSUE_KEY.test(tail);
  if (tail && !isIssue && tail !== "new" && tail !== "import") notFound();
  const canonical = `/w/${workspace}/${found.key}${tail ? `/${isIssue ? tail.toUpperCase() : tail}` : ""}`;
  if (project !== found.key || (isIssue && tail !== tail.toUpperCase())) redirect(canonical);

  const [list, issue] = await Promise.all([
    tracker<{ sections: Section[] }>(`/workspaces/${workspace}/projects/${found.key}/issues`),
    isIssue ? tracker<Issue>(`/workspaces/${workspace}/issues/${tail.toUpperCase()}`) : null,
  ]);
  if (!list.data) return { fault: list.error?.message ?? "" } as const;
  return { boot: boot.data, project: found, sections: list.data.sections, issue: issue?.data ?? null, missing: issue && issue.status === 404 ? tail.toUpperCase() : null } as const;
}

export async function generateMetadata({ params }: { params: Params }): Promise<Metadata> {
  const { project } = await params;
  return { title: `${project.toUpperCase()} · Zentik` };
}

export default async function ProjectPage({ params }: { params: Params }) {
  const data = await load(params);
  if ("fault" in data) {
    return (
      <main className="page">
        <p className="brand">Zentik</p>
        <h1 className="head">Zentik is not answering</h1>
        <p className="sub">{data.fault}</p>
        <div className="actions">
          <a className="go" href="">
            Try again
          </a>
        </div>
      </main>
    );
  }
  return <Workbench boot={data.boot} project={data.project} sections={data.sections} issue={data.issue} missing={data.missing} />;
}
