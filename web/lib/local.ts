// Whether a request reached this server from the machine it runs on.
//
// The development sign-in asks for a name and no proof, so it answers only
// requests that came from this machine by a local name. A request that a
// proxy passed on says so in its headers, or arrives under a public name,
// and is refused.
//
// This cannot see a proxy that hides itself completely: one that rewrites
// the Host header to a local name and adds no forwarding header. The rule
// that covers that case is the one in the docs: never start a server with
// the development sign-in where anyone else can reach it.

function local(host: string): boolean {
  let name = host.trim().toLowerCase();
  if (name.startsWith("[")) name = name.slice(1, name.indexOf("]"));
  else if (name.split(":").length === 2) name = name.split(":")[0]!; // host:port
  if (name.startsWith("::ffff:")) name = name.slice(7);
  return name === "localhost" || name === "::1" || /^127(\.\d{1,3}){3}$/.test(name);
}

export function fromThisMachine(header: (name: string) => string | null): boolean {
  const host = header("host");
  if (!host || !local(host)) return false;
  // Next.js fills these in from the connection when no proxy has; a proxy's
  // own values name the real caller or the public address.
  for (const name of ["x-forwarded-host", "x-forwarded-for", "x-real-ip"]) {
    const value = header(name);
    if (value && !value.split(",").every(local)) return false;
  }
  return !header("forwarded") && !header("via");
}

// The address of a service this app hands a person's sign-in token to. It
// must be https, or http on this machine: a token must never cross a network
// in the clear, or follow a mistyped address somewhere else. Returns the
// address without a trailing slash, or null when it may not be used.
export function tokenSafeURL(address: string): string | null {
  let url: URL;
  try {
    url = new URL(address.trim());
  } catch {
    return null;
  }
  if (url.username || url.password || url.search || url.hash) return null;
  if (url.protocol !== "https:" && !(url.protocol === "http:" && local(url.host))) return null;
  return `${url.origin}${url.pathname}`.replace(/\/+$/, "");
}
