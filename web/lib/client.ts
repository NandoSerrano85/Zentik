// Calls from the browser, through this app's own proxy at /api/t.

export class ApiError extends Error {
  status: number;
  code: string;
  field: string;
  constructor(status: number, code: string, message: string, field = "") {
    super(message);
    this.status = status;
    this.code = code;
    this.field = field;
  }
}

const OFFLINE = "You seem to be offline. Nothing was saved. Try again when you are connected.";
const BROKEN = "Something went wrong on our side. Nothing was changed. Try again in a moment.";

export function api<T>(method: string, path: string, body?: unknown, contentType = "application/json"): Promise<T> {
  return call<T>(method, `/api/t${path}`, body, contentType);
}

// call asks one of this app's own doors: /api/t for the tracker, /api/a for
// the approval inbox.
export async function call<T>(method: string, url: string, body?: unknown, contentType = "application/json"): Promise<T> {
  let res: Response;
  const text = body === undefined ? undefined : typeof body === "string" ? body : JSON.stringify(body);
  try {
    res = await fetch(url, {
      method,
      headers: text === undefined ? undefined : { "content-type": contentType },
      body: text,
      cache: "no-store",
      // A change that has been sent is still saved if the person leaves or
      // reloads the page straight after. Browsers allow this only for small
      // bodies, which leaves out an import file.
      keepalive: method !== "GET" && (text?.length ?? 0) < 15_000,
    });
  } catch {
    throw new ApiError(0, "offline", OFFLINE);
  }
  const data = await res.json().catch(() => null);
  if (!res.ok) {
    const e = data?.error;
    throw new ApiError(res.status, e?.code ?? "internal", e?.message ?? BROKEN, e?.field ?? "");
  }
  return data as T;
}

export function messageOf(err: unknown): string {
  return err instanceof ApiError ? err.message : BROKEN;
}
