import type { ReactNode } from "react";

// The pages outside a project: what Zentik is, sign in, get an account,
// first run, not found. They are the same two sheets as a project, ground
// at the left and paper at the right, under the same one-line header.

// The header. The name is plain text: no logo is chosen. It links to the
// front page except on the front page itself and on sign-in, where the
// first stop of the keyboard is the way in.
export function FrontHeader({ home, children }: { home: boolean; children?: ReactNode }) {
  return (
    <header className="hd fhd">
      {home ? (
        <a className="wordmark" href="/">
          Zentik
        </a>
      ) : (
        <p className="wordmark">Zentik</p>
      )}
      {children && (
        <nav className="tools" aria-label="Zentik">
          {children}
        </nav>
      )}
    </header>
  );
}

// One thing to do, on paper, with a few words about Zentik on the ground
// beside it. The words come after the task for a screen reader and on a
// phone, and hold nothing to press.
export function Front({ home = true, side, children }: { home?: boolean; side?: ReactNode; children: ReactNode }) {
  return (
    <div className="front">
      <FrontHeader home={home} />
      <div className="fpanes">
        <main className="detail fmain">{children}</main>
        {side && <aside className="fside">{side}</aside>}
      </div>
    </div>
  );
}

// What sits beside sign-in and beside "get an account".
export function AboutZentik() {
  return (
    <>
      <p className="ftitle">One queue for a team and its agents.</p>
      <p className="fsay">
        Agents do the routine work. Anything that changes what the team is building waits for a person, who sees the old value beside
        the new one.
      </p>
    </>
  );
}

// Said wherever somebody arrives with an agent's login.
export function AgentLogin() {
  return (
    <p className="err" role="alert">
      That login belongs to an agent. Agents reach Zentik through its MCP server; this screen is for people.
    </p>
  );
}
