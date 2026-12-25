# Web app

What people use: the list of work beside the open issue. Next.js, in the
Review design from [DESIGN.md](../DESIGN.md).

Built so far: the list with find, the issue page, write an issue, import from
Jira, first run and sign in. The approval inbox comes with phase 2; until
then the top of the list says "Nothing needs you", which is true.

## Layout

```
app/                  pages and the stylesheet (design tokens at the top of globals.css)
app/api/t/            the proxy to the tracker API. It adds the session's token on the server
components/           Workbench (both panes and all state), IssueList, IssuePane, NewIssuePane, ImportPane
lib/format.ts         wording: statuses, button names, times
lib/history.ts        turns a stored change into the sentence and lines shown
lib/list.ts           where a changed issue sits in the list before the server answers
test/                 unit tests for lib/
e2e/                  keyboard and accessibility checks in a real browser
```

The session token is kept in a cookie that scripts cannot read. The browser
never talks to the tracker itself; it calls `/api/t/...` on this app, which
refuses requests from other origins.

A change shows at once and is saved after. If the tracker refuses it, the
screen goes back to what is stored and says why.

## Run

Easiest from the repository root, which starts the tracker as well:

```bash
make dev
```

By itself:

```bash
npm ci
```

```bash
ZENTIK_TRACKER_URL=http://127.0.0.1:8080 npm run dev
```

| Setting | Meaning |
| --- | --- |
| `ZENTIK_TRACKER_URL` | Where the tracker API is. Default `http://127.0.0.1:8080` |
| `ZENTIK_DEV_SIGNIN=1` | Turns on the development sign-in: a name, no proof. Needs `ZENTIK_DEV_AUTH_SECRET`, the same value the tracker has |
| `ZENTIK_INSECURE_COOKIE=1` | Lets the session cookie travel over plain HTTP, for a production build on localhost |

The development sign-in answers only requests that reached this app from
the machine it runs on: the address is `localhost` or `127.0.0.1` and no
proxy header names another caller. Anyone else is told to open it locally.

Without `ZENTIK_DEV_SIGNIN` the sign-in page says that sign-in is not set
up. Sign-in through an OpenID Connect provider is not built, because the
provider is not chosen.

`next dev` can write an `AGENTS.md` here with rules for coding agents. Both
generated blocks are switched off in `next.config.ts`, so the only
instructions for agents in this repository are ones its owner wrote.

## Test

```bash
npm run typecheck
```

```bash
npm test
```

The browser checks need both services running, so run them from the root:

```bash
make e2e
```

- `e2e/keyboard.spec.mjs`: sign in, create, move, block and finish an issue
  with key presses alone; a change paints within 100 ms; on a phone, one pane
  at a time.
- `e2e/a11y.spec.mjs`: axe-core finds no WCAG 2.2 AA violations on any
  screen or state, at desktop, tablet and phone widths.
