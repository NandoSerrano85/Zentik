// A change must come from this site's own pages. Browsers say where a
// request came from; one that came from elsewhere is refused.

export function sameOrigin(header: (name: string) => string | null): boolean {
  const site = header("sec-fetch-site");
  if (site) return site === "same-origin";
  const origin = header("origin");
  if (!origin) return true; // not a browser
  try {
    return new URL(origin).host === (header("x-forwarded-host") ?? header("host"));
  } catch {
    return false;
  }
}
