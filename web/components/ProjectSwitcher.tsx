"use client";

import { useEffect, useRef, useState } from "react";

import type { Project } from "@/lib/types";

import { Chevron } from "./bits";

// The project's name, and the way to the others this person can open. With
// nowhere else to go it is a plain name. It lists what the tracker sent for
// this person and says nothing of any other project.
export function ProjectSwitcher(p: { slug: string; current: Project; projects: Project[]; mayAdd: boolean }) {
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const box = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const away = (e: Event) => {
      if (!box.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", away);
    document.addEventListener("focusin", away);
    return () => {
      document.removeEventListener("pointerdown", away);
      document.removeEventListener("focusin", away);
    };
  }, [open]);

  if (p.projects.length < 2 && !p.mayAdd) return <h1>{p.current.name}</h1>;
  return (
    <div
      ref={box}
      className="switch"
      onKeyDown={(e) => {
        if (e.key !== "Escape" || !open) return;
        e.stopPropagation();
        setOpen(false);
        button.current?.focus();
      }}
    >
      <h1>
        <button ref={button} type="button" aria-expanded={open} aria-controls="projects" onClick={() => setOpen(!open)}>
          <span className="nm">{p.current.name}</span>
          <span className="sr">, change project</span>
          <Chevron />
        </button>
      </h1>
      <nav id="projects" aria-label="Projects" hidden={!open}>
        <ul>
          {p.projects.map((x) => (
            <li key={x.key}>
              <a href={`/w/${p.slug}/${x.key}`} aria-current={x.key === p.current.key ? "page" : undefined}>
                <span className="nm">{x.name}</span>
                <span className="key">{x.key}</span>
              </a>
            </li>
          ))}
          {p.mayAdd && (
            <li className="add">
              <a href={`/start?workspace=${encodeURIComponent(p.slug)}`}>Add a project</a>
            </li>
          )}
        </ul>
      </nav>
    </div>
  );
}
