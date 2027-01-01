"use client";

import { usePathname } from "next/navigation";
import { type KeyboardEvent, useCallback, useEffect, useRef, useState } from "react";

import { initials } from "@/lib/format";
import type { Line } from "@/lib/history";
import type { Member } from "@/lib/types";

// People are round outlines, agents are filled squares, and work nobody
// holds is a dashed empty square. They can be told apart in black and white.
export function Mark({ member }: { member: Pick<Member, "name" | "kind"> | undefined }) {
  if (!member) return <span className="mk open" aria-hidden="true" />;
  return (
    <span className={`mk ${member.kind}`} aria-hidden="true">
      {initials(member.name, member.kind)}
    </span>
  );
}

const icon = { width: 16, height: 16, viewBox: "0 0 16 16", fill: "none", stroke: "currentColor", strokeWidth: 1.75, strokeLinecap: "round", strokeLinejoin: "round", "aria-hidden": true } as const;

export const Chevron = () => (
  <svg {...icon}>
    <path d="M6 3.5 10.5 8 6 12.5" />
  </svg>
);

export const BackIcon = () => (
  <svg {...icon}>
    <path d="M10 3.5 5.5 8l4.5 4.5" />
  </svg>
);

// Red never stands alone: this sign comes with it, and words beside it.
export const StopIcon = () => (
  <svg {...icon} width={14} height={14}>
    <circle cx="8" cy="8" r="6" />
    <path d="M5 8h6" />
  </svg>
);

const SIGN = { ctx: "", del: "\u2212", add: "+", pend: "+", note: "" } as const;
const SAY = { ctx: "", del: "Old value: ", add: "New value: ", pend: "Proposed value: ", note: "" } as const;

// One line of the change block: a gutter sign, a field label and a value.
// A note sits under the line it explains, on a band, with its label above.
export function ChangeLine({ line }: { line: Line }) {
  if (line.kind === "note") {
    return (
      <div className="ln note">
        <span className="g" aria-hidden="true" />
        <span className="val wide">
          <span className="nl">{line.label}</span>
          {line.value}
        </span>
      </div>
    );
  }
  return (
    <div className={`ln ${line.kind}`}>
      <span className="g" aria-hidden="true">
        {SIGN[line.kind]}
      </span>
      <span className="lb">{line.label}</span>
      <span className="val wide">
        <span className="sr">{SAY[line.kind]}</span>
        {line.value}
      </span>
    </div>
  );
}

// The reader's clock. It is null on the server and on the first paint, so
// dates are never written in the wrong time zone and then corrected.
export function useNow(): Date | null {
  const [now, setNow] = useState<Date | null>(null);
  useEffect(() => {
    setNow(new Date());
    const tick = setInterval(() => setNow(new Date()), 30_000);
    return () => clearInterval(tick);
  }, []);
  return now;
}

// What a form carries while it holds something somebody typed, and whether
// one on the screen does. Nothing takes such a form away by itself.
export const begun = (yes: unknown) => (yes ? "" : undefined);
export const holdsText = () => document.querySelector(".detail [data-begun]") !== null;

// Moving between panes. The address changes at once, nothing is fetched
// before the pane shows, and the keyboard follows once the pane asked for is
// the one on screen. Any other change of address leaves the request waiting.
export function useGo(): (path: string, focus: string) => void {
  const pathname = usePathname();
  const focusOn = (what: string) => (document.querySelector<HTMLElement>(what) ?? document.querySelector<HTMLElement>(".list .row"))?.focus();
  const focusAfter = useRef<{ path: string; focus: string } | null>(null);
  useEffect(() => {
    const want = focusAfter.current;
    if (!want || want.path !== pathname) return;
    focusAfter.current = null;
    focusOn(want.focus);
  }, [pathname]);
  // A page answers presses a moment before the router watches the address. An
  // address changed in between is one nothing follows: it would read right and
  // show the wrong pane. So the first change waits until the router is there,
  // which is once every effect of the first paint has run.
  const ready = useRef(false);
  const held = useRef("");
  useEffect(() => {
    const t = setTimeout(() => {
      ready.current = true;
      if (held.current) window.history.pushState(null, "", held.current);
      held.current = "";
    });
    return () => clearTimeout(t);
  }, []);
  return useCallback((path: string, focus: string) => {
    // Already there: the address will not change, and nothing would follow.
    if (!held.current && window.location.pathname === path) return focusOn(focus);
    focusAfter.current = { path, focus };
    if (ready.current) window.history.pushState(null, "", path);
    else held.current = path;
  }, []);
}

// Arrow keys walk the rows of a list; Home and End jump.
export function walkRows(e: KeyboardEvent<HTMLElement>) {
  if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key) || e.altKey || e.ctrlKey || e.metaKey) return;
  const stops = Array.from(e.currentTarget.querySelectorAll<HTMLElement>(".row"));
  const at = stops.indexOf(document.activeElement as HTMLElement);
  if (at < 0) return;
  const to = e.key === "Home" ? 0 : e.key === "End" ? stops.length - 1 : at + (e.key === "ArrowDown" ? 1 : -1);
  if (to < 0 || to >= stops.length) return;
  e.preventDefault();
  stops[to]!.focus();
}
