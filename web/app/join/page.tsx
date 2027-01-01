import { notFound } from "next/navigation";

import { AboutZentik, Front } from "@/components/Front";
import { passkeySignIn } from "@/lib/server";

import { Join } from "./join";

export const dynamic = "force-dynamic";
export const metadata = { title: "Join · Zentik" };

// Where a link leads. What makes the link work is after the "#", which a
// browser sends to nobody: this page reads it, and the server is asked about
// it only then.
export default function JoinPage() {
  if (passkeySignIn().mode !== "on") notFound();
  return (
    <Front home={false} side={<AboutZentik />}>
      <Join />
    </Front>
  );
}
