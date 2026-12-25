# Prototype

A working prototype of the three round 1 screens, in two rounds. It is a design
artifact, not the app: the data is invented and nothing is saved.

## What is here

| Path | What it is |
| --- | --- |
| `canvas/Review*.dc.html` | **The chosen direction.** One component shown five ways: a waiting change, an issue, a tablet, and two phone screens |
| `canvas/Main.dc.html`, `canvas/Desk-*.dc.html` | Round 1, direction "Desk". Rejected; kept as a reference for what to avoid |
| `canvas/Rundown-*.dc.html` | Round 1, direction "Rundown". Rejected, kept for the same reason |
| `canvas/canvas.json` | How the screens are laid out on the design canvas |
| `test/review.test.js` | Logic checks for the Review prototype |

The five `Review*.dc.html` files are the same component. They differ in three
places only: the `START` constant (which item is open at first), the preview
size, and the `<title>`. Change `Review.dc.html` and regenerate the others.

## Opening it

The `.dc.html` files are in the Claude design canvas format. Each one holds
plain HTML and CSS plus a small component class, but the template tags
(`<x-dc>`, `<sc-if>`, `<sc-for>`, `{{ holes }}`) need that canvas to render.
Opened directly in a browser they show nothing useful.

To see the screens without it, use the pictures in
[`docs/images`](../docs/images). To build the real thing, read the markup and
the tokens in the `<helmet>` block of `Review.dc.html` alongside
[`DESIGN.md`](../DESIGN.md).

## What you can do in the Review prototype

- Approve a waiting change. The row and the issue page both update.
- Reject one. A note is required, and an empty one is refused with a reason.
- Answer an agent's question.
- Open an issue, tick its acceptance criteria, and take it back from an agent.
- Find by words, issue number, person or agent. Fold and unfold any section.
- On a narrow screen: list first, then the open item with a back button.

## Checking the logic

```bash
node prototype/test/review.test.js
```

Needs Node 18 or newer and nothing else. It loads the component class from the
files and drives its state; it does not render, so it cannot catch a layout
fault. 16 checks pass as of 2026-12-24.

## Not built yet

- Dark theme. The brief asks for light and dark; only light exists.
- Loading, offline and error states.
- A proposal that went stale, two people opening one approval, and a long
  change to a description.
- The round 2 screens: write an issue, command menu, first run, sign in.
