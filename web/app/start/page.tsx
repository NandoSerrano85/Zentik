import { redirect } from "next/navigation";

import { sessionToken } from "@/lib/server";

import { SetUpForm } from "./form";

export const dynamic = "force-dynamic";
export const metadata = { title: "Set up · Zentik" };

export default async function Start({ searchParams }: { searchParams: Promise<{ workspace?: string; problem?: string }> }) {
  if (!(await sessionToken())) redirect("/sign-in");
  const { workspace, problem } = await searchParams;
  const slug = workspace && /^[a-z0-9-]{3,40}$/.test(workspace) ? workspace : "";
  return (
    <main className="page">
      <p className="brand">Zentik</p>
      <h1 className="head">{slug ? "Add your first project" : "Set up your team"}</h1>
      <p className="sub">
        {slug
          ? "Your team's workspace is ready. A project holds one queue of issues."
          : "A workspace is your team's own space. A project inside it holds one queue of issues."}
      </p>
      {problem === "project" && (
        <p className="err" role="alert">
          The workspace was created, but the project was not. Check its name and key, then try again.
        </p>
      )}
      <SetUpForm workspace={slug} />
    </main>
  );
}
