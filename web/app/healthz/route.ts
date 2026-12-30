// For the hosting platform, which swaps a new deployment in only once it
// answers here. It reads nothing and says nothing about anyone: the same
// answer signed in or not. The tracker has an address of the same name.
export const dynamic = "force-dynamic";

export function GET() {
  return new Response("ok\n", {
    headers: { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "no-store" },
  });
}
