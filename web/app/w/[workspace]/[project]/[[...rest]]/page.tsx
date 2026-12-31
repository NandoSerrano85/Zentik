import type { Metadata } from "next";
import { notFound, redirect } from "next/navigation";

import { Front } from "@/components/Front";
import { Workbench } from "@/components/Workbench";
import { loadInbox, tracker, trackerURL } from "@/lib/server";
import type { Boot, Issue, IssueRow, Section } from "@/lib/types";

export const dynamic = "force-dynamic";

type Params = Promise<{ workspace: string; project: string; rest?: string[] }>;

const FORMS = ["new", "import", "settings"];
const ISSUE_KEY = /^[A-Za-z][A-Za-z0-9]{1,9}-[1-9][0-9]{0,8}$/;

async function load(params: Params) {
  const { workspace, project, rest = [] } = await params;
  // One open item at a time: an issue, a waiting change, or a form.
  const isChange = rest.length === 2 && rest[0] === "change" && /^chg_[A-Za-z0-9_-]{8,40}$/.test(rest[1]!);
  if (!/^[a-z0-9-]{3,40}$/.test(workspace) || (rest.length > 1 && !isChange)) notFound();
  const boot = await tracker<Boot>(`/workspaces/${workspace}`);
  if (boot.status === 401) redirect("/sign-in");
  if (boot.status === 403) redirect("/sign-in?refused=agent");
  if (boot.status === 404) notFound();
  if (!boot.data) return { fault: boot.error?.message ?? "" } as const;
  const found = boot.data.projects.find((p) => p.key === project.toUpperCase());
  if (!found) notFound();
  // One address for each thing: the project key and issue key in capitals.
  const tail = isChange ? "" : rest[0] ?? "";
  const isIssue = ISSUE_KEY.test(tail);
  if (tail && !isIssue && !FORMS.includes(tail)) notFound();
  const canonical = `/w/${workspace}/${found.key}${isChange ? `/change/${rest[1]}` : tail ? `/${isIssue ? tail.toUpperCase() : tail}` : ""}`;
  if (project !== found.key || (isIssue && tail !== tail.toUpperCase())) redirect(canonical);

  const [list, issue, inbox] = await Promise.all([
    tracker<{ sections: Section[]; waiting?: IssueRow[] }>(`/workspaces/${workspace}/projects/${found.key}/issues`),
    isIssue ? tracker<Issue>(`/workspaces/${workspace}/issues/${tail.toUpperCase()}`) : null,
    loadInbox(workspace),
  ]);
  if (!list.data) return { fault: list.error?.message ?? "" } as const;
  return { boot: boot.data, project: found, sections: list.data.sections, asked: list.data.waiting ?? [], issue: issue?.data ?? null, missing: issue && issue.status === 404 ? tail.toUpperCase() : null, inbox } as const;
}

export async function generateMetadata({ params }: { params: Params }): Promise<Metadata> {
  const { project } = await params;
  return { title: `${project.toUpperCase()} · Zentik` };
}

export default async function ProjectPage({ params }: { params: Params }) {
  const data = await load(params);
  if ("fault" in data) {
    return (
      <Front>
        <h1 className="head">Zentik is not answering</h1>
        <p className="sub">{data.fault}</p>
        <div className="actions">
          <a className="go" href="">
            Try again
          </a>
        </div>
      </Front>
    );
  }
  return <Workbench boot={data.boot} project={data.project} sections={data.sections} asked={data.asked} issue={data.issue} missing={data.missing} inbox={data.inbox} trackerAt={data.boot.me.approver ? trackerURL() : ""} />;
}
