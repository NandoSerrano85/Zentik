import { redirect } from "next/navigation";

import { Front } from "@/components/Front";
import { mayOwn } from "@/lib/access";
import { passkeySignIn, sessionToken, tracker } from "@/lib/server";
import type { Boot } from "@/lib/types";

import { SetUpForm } from "./form";

export const dynamic = "force-dynamic";
export const metadata = { title: "Set up · Zentik" };

export default async function Start({ searchParams }: { searchParams: Promise<{ workspace?: string; problem?: string }> }) {
  if (!(await sessionToken())) redirect("/sign-in");
  const { workspace, problem } = await searchParams;
  const slug = workspace && /^[a-z0-9-]{3,40}$/.test(workspace) ? workspace : "";
  // With passkeys a workspace is made by whoever runs the server.
  if (!slug && passkeySignIn().mode !== "off") redirect("/");
  // Only an owner makes projects. Anybody else goes to what they can open.
  const boot = slug ? await tracker<Boot>(`/workspaces/${slug}`) : null;
  if (boot?.status === 404 || (boot?.data && !mayOwn(boot.data.me))) redirect("/");
  const more = (boot?.data?.projects.length ?? 0) > 0;
  const me = slug ? null : await tracker<{ sign_in: string }>("/me");
  return (
    <Front>
      <h1 className="head">{more ? "Add a project" : slug ? "Add your first project" : "Set up your team"}</h1>
      <p className="sub">
        {more
          ? "A project holds one queue of issues. Whoever opens every project opens this one too; for anybody else, choose it on the People page."
          : slug
            ? "Your team's workspace is ready. A project holds one queue of issues."
            : "A workspace is your team's own space. A project inside it holds one queue of issues."}
      </p>
      {problem === "project" && (
        <p className="err" role="alert">
          The workspace was created, but the project was not. Check its name and key, then try again.
        </p>
      )}
      <SetUpForm workspace={slug} />
      {me?.data?.sign_in && (
        <section aria-labelledby="join">
          <h2 className="sect" id="join">
            Is your team here already?
          </h2>
          <p className="sub">Send this to an owner of its workspace, who can add you with it. Then open Zentik again.</p>
          <div className="field">
            <label htmlFor="mine">Your sign-in identifier</label>
            <input id="mine" className="input key" readOnly value={me.data.sign_in} />
          </div>
        </section>
      )}
    </Front>
  );
}
