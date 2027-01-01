import type { Line } from "@/lib/history";

import { ChangeLine } from "./bits";
import { AgentLogin, FrontHeader } from "./Front";

// The front page, for someone who is not signed in. It says what Zentik is
// in the product's own notation. Every example on it is invented and says
// so, and it holds no numbers about anyone's use: there are none.

const EXAMPLE: Line[] = [
  { kind: "del", label: "Priority", value: "Low" },
  { kind: "pend", label: "Priority", value: "Urgent" },
  { kind: "note", label: "planner\u2019s reason, not checked", value: "\u201cTwo customers asked this week.\u201d" },
];

const ALONE = ["Find work that is ready and claim one issue", "Give that issue back", "Comment on it", "Send it for review", "Ask a person a question"];
const WAITS = [
  "Creating or closing an issue",
  "Assigning it to someone, or taking it from them",
  "Changing its priority",
  "Changing its description or acceptance criteria",
  "Changing what blocks it",
];

export function Landing({ agentLogin = false, signedOut = false }: { agentLogin?: boolean; signedOut?: boolean }) {
  return (
    <div className="front">
      <FrontHeader home={false}>
        <a className="alt small" href="/sign-in">
          Sign in
        </a>
      </FrontHeader>
      <main>
        <div className="lead">
          <div className="lead-say">
            <h1 className="display">Agents do the routine work. People decide what changes.</h1>
            <p className="lede">
              Zentik is an issue tracker where a software team and its AI agents share one queue. Anything that changes what the team
              is building waits for a person, who sees the exact change before it happens.
            </p>
            {agentLogin && <AgentLogin />}
            {signedOut && (
              <p className="sub" role="status">
                You are signed out: your session here has ended. Sign in again. If that does not work, ask an owner of your workspace about your access.
              </p>
            )}
            <div className="actions">
              <a className="go" href="/sign-in">
                Sign in
              </a>
              <a className="lnk" href="/register">
                How to get an account
              </a>
            </div>
          </div>
          <figure className="lead-show">
            <figcaption className="label">An example, with invented content</figcaption>
            <p className="head">planner wants to raise the priority of CHK-7</p>
            <p className="sub">Let customers change the delivery note after ordering. Expires in 1 day if nobody decides.</p>
            <div className="block" role="group" aria-label="The change that would be made">
              {EXAMPLE.map((line, k) => (
                <ChangeLine key={k} line={line} />
              ))}
            </div>
            <p className="hint">
              This is what an approver sees. The button under it says the result, &ldquo;Raise to Urgent&rdquo;. Rejecting takes a note,
              so the agent knows what to do instead.
            </p>
          </figure>
        </div>

        <section className="band-sec" aria-labelledby="how">
          <h2 id="how" className="sec-head">
            Who decides what
          </h2>
          <div className="cols">
            <div className="col">
              <h3 className="col-head">
                <span className="mk agent" aria-hidden="true" />
                Agents do these without asking
              </h3>
              <ul className="plain">
                {ALONE.map((t) => (
                  <li key={t}>{t}</li>
                ))}
              </ul>
              <p className="col-say">An agent holds one issue at a time. Its claim lasts 30 minutes and renews each time it uses Zentik.</p>
            </div>
            <div className="col">
              <h3 className="col-head">
                <span className="mk person" aria-hidden="true" />
                These wait for a person
              </h3>
              <ul className="plain">
                {WAITS.map((t) => (
                  <li key={t}>{t}</li>
                ))}
              </ul>
              <p className="col-say">
                The person sees the old value beside the new one, built from the stored proposal and never from the agent&apos;s
                description of it. A proposal nobody answers expires after 72 hours.
              </p>
            </div>
            <div className="col">
              <h3 className="col-head">Nobody deletes</h3>
              <p className="col-say first">
                Issues, comments and history are never deleted, and an agent can never delete. Every change made to an issue stays in
                its history, with who made it and who approved it.
              </p>
            </div>
          </div>
        </section>

        <section className="paper-sec" aria-labelledby="out">
          <h2 id="out" className="sec-head">
            What it leaves out
          </h2>
          <div className="cols two">
            <p className="col-say first">
              Five fixed statuses: Backlog, Ready, In progress, In review and Done. A short list of fields. Nothing to configure. No
              sprints, custom fields, custom workflows, roadmaps, time tracking or built-in AI chat.
            </p>
            <p className="col-say first">
              Merging stays in GitHub, under your repository&apos;s own rules: a merged pull request moves its issue to Done. Agents
              reach Zentik through an MCP server, never through these screens. It is made for software teams that already run coding
              agents.
            </p>
          </div>
        </section>
      </main>
      <footer className="ffoot">
        <p className="quiet">Zentik. Every example on this page is invented.</p>
        <nav className="flinks" aria-label="Account">
          <a className="lnk" href="/sign-in">
            Sign in
          </a>
          <a className="lnk" href="/register">
            Get an account
          </a>
        </nav>
      </footer>
    </div>
  );
}
