"use client";

import { type FormEvent, useRef, useState } from "react";

import { api, messageOf } from "@/lib/client";
import { plural } from "@/lib/format";
import type { ImportNote, ImportResult } from "@/lib/types";

import { StopIcon, begun } from "./bits";

const MAX_BYTES = 20 * 1024 * 1024;

// Import from Jira: bring a CSV over, and see which rows were skipped and
// why.
export function ImportPane(p: { apiPath: string; projectName: string; onImported: () => void; onOpen: (key: string) => void; onBack: () => void }) {
  const file = useRef<HTMLInputElement>(null);
  const [err, setErr] = useState("");
  const [chosen, setChosen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<ImportResult | null>(null);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    const csv = file.current?.files?.[0];
    if (!csv) {
      setErr("Choose the CSV file you exported from Jira.");
      file.current?.focus();
      return;
    }
    if (csv.size > MAX_BYTES) {
      setErr("That file is larger than 20 MB. Export fewer issues at a time.");
      return;
    }
    setBusy(true);
    setErr("");
    try {
      const done = await api<ImportResult>("POST", p.apiPath, await csv.text(), "text/csv");
      setResult(done);
      p.onImported();
      requestAnimationFrame(() => document.getElementById("import-result")?.focus());
    } catch (x) {
      setErr(messageOf(x));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <h2 id="pane-head" className="head" tabIndex={-1}>
        Import from Jira
      </h2>
      <p className="sub">
        In Jira, search for the issues you want, then export them as CSV with all fields. Each row becomes an issue in {p.projectName}, with a new key.
      </p>
      <p className="hint">
        Statuses and priorities are matched to Zentik&rsquo;s. Dates, labels, comments and sprints are not brought over. A file imported twice adds nothing the second time.
      </p>

      <form onSubmit={submit} noValidate data-begun={begun(chosen || result)}>
        <div className="field">
          <label htmlFor="csv">CSV file</label>
          <input
            ref={file}
            id="csv"
            type="file"
            accept=".csv,text/csv"
            className="input"
            style={{ paddingTop: 9, height: "auto", minHeight: 44 }}
            onChange={(e) => (setChosen(!!e.target.files?.length), setErr(""))}
            aria-invalid={err ? true : undefined}
            aria-describedby={err ? "csv-err" : undefined}
          />
          {err && (
            <p id="csv-err" className="err" role="alert">
              <StopIcon />
              {err}
            </p>
          )}
        </div>
        <div className="actions">
          <button type="submit" className="go" aria-disabled={busy}>
            {busy ? "Importing" : "Import the file"}
          </button>
          <button type="button" className="lnk" onClick={p.onBack}>
            Go back
          </button>
        </div>
      </form>

      {result && (
        <section aria-labelledby="import-result">
          <h3 id="import-result" className="sect" tabIndex={-1} style={{ marginTop: 30, paddingTop: 18, borderTop: "1px solid var(--rule)", maxWidth: 640 }}>
            {result.imported === 0 ? "Nothing was imported" : `Imported ${plural(result.imported, "issue", "issues")} of ${plural(result.total_rows, "row", "rows")}`}
          </h3>
          <p className="prose">
            {result.imported > 0 && result.first_key && result.last_key && (
              <>
                {result.imported > 1 ? "They are" : "It is"}{" "}
                <button type="button" className="lnk key" style={{ minHeight: 0 }} onClick={() => p.onOpen(result.first_key!)}>
                  {result.first_key}
                </button>
                {result.imported > 1 && (
                  <>
                    {" "}
                    to{" "}
                    <button type="button" className="lnk key" style={{ minHeight: 0 }} onClick={() => p.onOpen(result.last_key!)}>
                      {result.last_key}
                    </button>
                  </>
                )}
                .{" "}
              </>
            )}
            {result.skipped.length === 0 ? "No row was skipped." : `${plural(result.skipped.length, "row was", "rows were")} skipped, listed below with the reason.`}
          </p>
          <Notes title={`Skipped, ${plural(result.skipped.length, "row", "rows")}`} what="Why it was skipped" notes={result.skipped} />
          <Notes title={`Imported with something left out, ${plural(result.warnings.length, "note", "notes")}`} what="What was left out" notes={result.warnings} />
        </section>
      )}
    </>
  );
}

function Notes({ title, what, notes }: { title: string; what: string; notes: ImportNote[] }) {
  if (notes.length === 0) return null;
  return (
    <>
      <h4 className="sect" style={{ marginTop: 22 }}>
        {title}
      </h4>
      <table className="table">
        <thead>
          <tr>
            <th scope="col">Row</th>
            <th scope="col">Jira key</th>
            <th scope="col">{what}</th>
          </tr>
        </thead>
        <tbody>
          {notes.map((n, k) => (
            <tr key={k}>
              <td className="num">{n.row}</td>
              <td className="key">{n.source_key || "None"}</td>
              <td>{n.message}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </>
  );
}
