import { useLayoutEffect, useRef } from "react";

import type { WaitingPrompt } from "@/lib/proposals";

// The open pane when nothing is open and something waits on a person.
export function WaitingPane({ prompt, hasIssues, onOpen }: { prompt: WaitingPrompt; hasIssues: boolean; onOpen: () => void }) {
  const button = useRef<HTMLButtonElement>(null);
  // Somebody else may decide or answer the last item, and then a refresh
  // takes this button away. A keyboard that was on it goes to the pane's
  // heading, not to the top of the page.
  useLayoutEffect(() => {
    const el = button.current;
    return () => {
      if (document.activeElement !== el) return;
      requestAnimationFrame(() => {
        if (document.activeElement === document.body) document.getElementById("pane-head")?.focus();
      });
    };
  }, []);
  return (
    <>
      <h2 id="pane-head" className="head" tabIndex={-1}>
        {prompt.head}
      </h2>
      <p className="sub">{prompt.say}</p>
      {hasIssues && <p className="sub">You can also choose any issue from the list to read it here.</p>}
      <div className="actions">
        <button ref={button} type="button" className="go" onClick={onOpen}>
          {prompt.open}
        </button>
      </div>
    </>
  );
}
