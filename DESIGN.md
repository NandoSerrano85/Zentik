---
name: Zentik
description: A list of work and the open item beside it, where every change, proposed or applied, reads as a removed line and an added line.
colors:
  ground: "#e8ebe2"
  paper: "#fcfdfb"
  band: "#f2f4ed"
  rule: "#d2d7ca"
  rule-strong: "#98a08f"
  rule-control: "#79836f"
  ink: "#172015"
  ink-2: "#4a5546"
  action-hover: "#2e3c2a"
  amber: "#ffb000"
  amber-wash: "#ffe6a1"
  blocked: "#a3211a"
  pass: "#0c5f33"
  focus: "#0b57d0"
typography:
  headline: { fontFamily: "Fira Sans, Segoe UI, Helvetica, Arial, sans-serif", fontSize: "24px", fontWeight: 600, lineHeight: 1.2, letterSpacing: "-0.01em" }
  title: { fontFamily: "Fira Sans, Segoe UI, Helvetica, Arial, sans-serif", fontSize: "17px", fontWeight: 600, lineHeight: 1.45 }
  body-lg: { fontFamily: "Fira Sans, Segoe UI, Helvetica, Arial, sans-serif", fontSize: "15px", fontWeight: 400, lineHeight: 1.45 }
  body: { fontFamily: "Fira Sans, Segoe UI, Helvetica, Arial, sans-serif", fontSize: "14px", fontWeight: 400, lineHeight: 1.45, fontFeature: "tnum, lnum" }
  label: { fontFamily: "Fira Sans, Segoe UI, Helvetica, Arial, sans-serif", fontSize: "13px", fontWeight: 400, lineHeight: 1.45 }
  key: { fontFamily: "Fira Code, monospace", fontSize: "12.5px", fontWeight: 400 }
  mark: { fontFamily: "Fira Sans, Segoe UI, Helvetica, Arial, sans-serif", fontSize: "10.5px", fontWeight: 600 }
  display: { fontFamily: "Fira Sans, Segoe UI, Helvetica, Arial, sans-serif", fontSize: "40px", fontWeight: 600, lineHeight: 1.1, letterSpacing: "-0.02em" }
  lede: { fontFamily: "Fira Sans, Segoe UI, Helvetica, Arial, sans-serif", fontSize: "17px", fontWeight: 400, lineHeight: 1.45 }
rounded:
  xs: "2px"
  sm: "3px"
  full: "50%"
spacing:
  2xs: "4px"
  xs: "6px"
  sm: "8px"
  md: "12px"
  lg: "16px"
  xl: "20px"
  2xl: "28px"
  3xl: "40px"
components:
  button-primary: { backgroundColor: "{colors.ink}", textColor: "{colors.paper}", rounded: "{rounded.sm}", padding: "0 20px", height: "44px" }
  button-primary-hover: { backgroundColor: "{colors.action-hover}" }
  button-secondary: { backgroundColor: "{colors.paper}", textColor: "{colors.ink}", rounded: "{rounded.sm}", padding: "0 18px", height: "44px" }
  button-link: { textColor: "{colors.ink}", height: "44px" }
  input-field: { backgroundColor: "{colors.paper}", textColor: "{colors.ink}", rounded: "{rounded.sm}", padding: "0 11px", height: "44px" }
  row: { textColor: "{colors.ink}", padding: "6px 16px", height: "40px" }
  row-hover: { backgroundColor: "{colors.band}" }
  row-selected: { backgroundColor: "{colors.paper}" }
  line-proposed: { backgroundColor: "{colors.amber-wash}", textColor: "{colors.ink}" }
  gutter: { backgroundColor: "{colors.ground}", width: "30px" }
  gutter-proposed: { backgroundColor: "{colors.amber}" }
  mark-agent: { backgroundColor: "{colors.ink}", textColor: "{colors.paper}", rounded: "{rounded.xs}", size: "22px" }
  mark-person: { textColor: "{colors.ink}", rounded: "{rounded.full}", size: "22px" }
  count-chip: { backgroundColor: "{colors.amber}", textColor: "{colors.ink}", rounded: "{rounded.xs}", padding: "0 7px" }
---

# Design System: Zentik

## Overview

**Creative North Star: "Review"**

Everything that changes is shown the way software teams already read change: a removed
line and an added line. A proposal from an agent, an approval by a person and the history
of an issue are the same notation at three moments. A proposed line is washed amber until
someone decides; then the amber drains and the line is simply part of the record.

The screen is two sheets. A grey-green ground holds the list of work. Paper holds the one
item that is open. The selected row turns to paper and joins the open item, so the eye
reads them as one object. There are no cards and no shadows.

Light is the designed default. The scene is an approver on a phone in daylight between
other things, and an engineer at a desk beside an editor all day.

**Key Characteristics:**
- A gutter column carries minus and plus signs wherever a change is shown.
- Amber marks only what waits on a person: the count, the proposed lines, the question.
- One family, Fira Sans, with Fira Code for issue keys and gutter signs only.
- Dense rows on a desk, stacked rows wherever the list is narrow.
- People are round outlines; agents are filled squares.

## Colors

Two neutrals, one ink, and three colours that each mean one thing.

### Primary
- **Ink** (`ink`): text, the primary button, agent marks, the claim meter, checkboxes.

### Status
- **Amber** (`amber`) and **Amber Wash** (`amber-wash`): the "Needs you" count, the
  gutter and band of a proposed line, a waiting question, and the chip on a row with a
  proposal or question pending. Nothing else, except the same proposed line in the front
  page's example.
- **Blocked Red** (`blocked`): blocked work and field errors, with an icon or a sentence.
- **Pass Green** (`pass`): passing checks, with a check icon and words.

### Neutral
- **Ground** (`ground`): the list sheet, the header and gutters.
- **Paper** (`paper`): the open item, the selected row, fields.
- **Band** (`band`): row hover and an agent's attached reason.
- **Rule** (`rule`) and **Strong Rule** (`rule-strong`): section rules; block
  borders and the divider between the sheets.
- **Control Rule** (`rule-control`): the border of a field. 3.9:1 on paper, 3.3:1 on
  ground. Strong Rule is 2.65:1 on paper, under the 3:1 that WCAG 2.2 asks of a
  control's edge, so it is not used for one.
- **Secondary Ink** (`ink-2`): labels, old values, times. 6.4:1 on ground, 7.5:1 on paper.

### Named Rules
**The Amber Rule.** If nothing needs a person, nothing on the screen is amber. Amber is
never a brand colour, a hover or a decoration. The front page's labelled example is the
one exception.

**The Status Speaks Rule.** Red and green always come with words or an icon.

## Typography

**Body Font:** Fira Sans (400, 500, 600). **Key Font:** Fira Code.

**Character:** a workhorse humanist sans from the engineers' own shelf, set small and
plain. The monospace is for identifiers and notation, never for flavour.

### Hierarchy
- **Headline** (600, 24px, 1.2; 22px under 760px): the open item's heading, balanced,
  at most 28ch. On the pages before sign-in, also each page's own heading and the front
  page's section headings.
- **Title** (600, 17px): the project name. On the pages before sign-in, also the line
  about Zentik beside the task and the front page's column headings.
- **Body large** (400, 15px; 17px under 760px): change lines, descriptions, results.
- **Body** (400, 14px; 16px under 760px): rows, section heads at 600.
- **Label** (400, 13px; 14px under 760px, Secondary Ink): states, times, hints.
- **Key** (Fira Code, 12.5px): issue keys. Gutter signs use the same face.
- **Display** (600, 40px, 1.1; 30px under 760px): the one line at the top of the front
  page, balanced, at most 17ch. Nowhere else.
- **Lede** (400, 17px): the sentence under the display line. Nowhere else.

### Named Rules
**The Tabular Rule.** Tabular lining figures everywhere.

**The Sentence Rule.** Sentence case, no uppercase labels, no label above a heading.
Meta is written as a sentence, not joined with dots.

## Layout

Two panes under a one-line header. The list takes about 53% of the width, up to 760px;
the open item takes the rest. Each pane scrolls on its own. Under 760px wide there is one
pane at a time: the list, then the open item with a back button.

List rows are a five-column grid (key 66px, title, priority 58px, holder 112px, state
150px). When the list pane is under 620px wide the row stacks to three lines: key,
priority and state; title; holder. This is a container rule, so it holds on a phone and
in a split tablet view alike.

When nothing is open, the open pane answers the product's question. If something waits
on this person it says how many items need them, what becomes of them, and its one
button opens the first. It says so in an empty project too, and how many are about other
projects in the workspace, since the queue is the whole workspace's. It says when the
changes could not be checked. Otherwise it says that no issue is open. It is never
amber: the list beside it already is. On a phone the list is shown alone.

The list reads top to bottom: Needs you, Waiting for an approver, In review, In
progress, Ready, then Backlog and Done folded. Any section but the first two folds. The
open item's text is capped at 64ch and its blocks at 640px.

"Needs you" holds only what this person can act on: questions for anyone who may edit,
and changes for an approver. Nothing is ever said to need a viewer. Someone who is not an
approver finds the changes under "Waiting for an
approver", with a plain count; an approver never sees that section. A proposed value and
a row's chip stay amber there, because the change does wait on a person.

### People

The same two sheets: a list of who is here, and the open person beside it. Rows are mark,
name, role, projects, in three groups: People, Agents, Access ended. The open person is a
field block like an issue's, their history of access is the change block, and changing
their role or projects is one form of plain radio buttons and checkboxes. Nothing is
chosen in advance when somebody is added. Ending access asks once more and says what it
does. It is never red: red means blocked. A change of access shows only when the server
has made it, so nobody reads that somebody is out while they are still in. Where people
sign in with passkeys, the open person shows how they sign in: with a passkey, by a
link and until when it works, or in no way that works here, and then that they need a link. Adding somebody, and "New sign-in link", end in a box that
holds the link, a button that copies it, and one line saying that it is shown once and is
for that person alone. Making a new link asks once more, because it signs the person out.
Where a sign-in provider is used instead, the sign-in identifier is a field in the same
form until the person first opens the workspace. When
somebody else changed the person meanwhile, the form shows what is there now and nothing is
saved. History comes 50 changes at a time. Escape goes back to the list, but not out of a
form that holds something, and somebody being added is still there after a look at
somebody else.

A person who can no longer work on an issue they hold is named as its holder with those
words, in the quiet tone: nothing is wrong yet, and somebody has to hand it on.

When an owner takes away the role, the project or the access that somebody is writing
with, their form stays. A box over it, with the stop sign, says what changed and that the
text cannot be saved, and the keyboard goes to it. "Go on without it" then shows what is
left to them. With nothing typed, that happens by itself.

What a role may not do is not drawn, rather than drawn and disabled. A viewer's own line
at the foot of the list says that they can read the project and not change it.

### Pages before sign-in

Every page outside a project sits under the same one-line header, which holds the name as
plain text. The front page, sign in and the page about accounts are the same two sheets as
a project, so a person meets the product's shape before they are in it.

- **First run, "nothing is here" and "not answering":** one sheet of paper, full width,
  with the task at the left.
- **Sign in and accounts:** the one thing to do is on paper at the
  right, where the open item sits. A few words about Zentik are on the ground at the
  left, where the list sits. In the page, and on a phone, the task comes first and the
  words after it. The words hold nothing to press, so on sign-in the first stop of the
  Tab key is the way in.
- **Join** (where a link leads) is the same page as sign-in. It names the workspace and
  the person the link is for, and its one primary button makes a passkey; somebody who
  already has one here uses it with the second button. What the device asks (a
  fingerprint, a face, a PIN) is the device's own window, never ours. A device that gives
  no answer gets a plain sentence and the same button again.
- **Front page:** the first screen is the two sheets again. What Zentik is, in a display
  line and one sentence, is on the ground with the one primary button. One example of a
  proposed change is on paper beside it, drawn with the real change block and labelled
  "An example, with invented content". Below, full-width sections alternate ground and
  paper, separated by a strong rule: columns under a rule, plain lists, no cards.
- Under 900px the front page's first screen stacks; under 760px every page is one column.
- The front page's example is the only amber outside a project. It is there because it
  shows what amber means, and it is a proposed line like any other.
- No picture, logo, customer name, quote, count or price. No form anywhere before
  sign-in except sign-in's own.

## Elevation & Depth

Flat. No shadows. Depth is the two sheets and the join between them.

### Named Rules
**The Join Rule.** The selected row takes the paper colour and covers the divider, so it
is continuous with the open item. Never mark selection with a side stripe.

## Shapes

Near-square. Buttons, fields and blocks take 3px corners; chips and agent marks 2px;
person marks are circles. Rules are 1px. Icons are 16px line drawings, 1.75px stroke,
round caps.

## Components

### Buttons
- **Primary:** ink fill, paper text, 600, 44px tall, 3px corners. Names the result
  ("Raise to Urgent"). One per decision. Full width under 760px.
- **Forced colours:** the fill is taken away, so the button and the agent mark carry an
  edge that shows only there.
- **Hover / Active:** fill lightens to `action-hover`; pressed moves down 1px.
- **Secondary:** 1px ink border on paper ("Take it back").
- **Link button:** underlined ink text with a 44px target ("Reject with a note").
- **Focus:** 3px `focus` outline, 2px offset; inset on rows.

### Inputs / Fields
Paper fill, control-rule border, 3px corners, 44px tall. An error is a red sentence
beneath that says what to do ("Write a note first, so planner knows what to do instead.").

### Navigation
A header with the project name and a Find field. With more than one project open to the
person, the name is a button with a chevron that shows their projects beneath it, each
with its key; an owner also finds "Add a project" there. With one, it is plain text. Section heads are buttons with a
chevron that fold and unfold their rows.

### Change block (signature)
A bordered block of lines, each a gutter cell, a field label and a value.
- **Context line:** empty gutter, plain value.
- **Removed line:** minus sign, value struck, Secondary Ink.
- **Proposed line:** plus sign, amber gutter, amber-wash band, 600.
- **Applied line:** plus sign, 500. When an approval lands, the band fades from
  amber-wash over 900ms.
- **Attached note:** an agent's reason sits directly under the line it explains, on a
  band, labelled "reason, not checked".
The same block shows an issue's fields, a waiting proposal and each history entry.

### Marks
22px. A person is a 1.5px ink circle with initials. An agent is a filled ink square.
Unclaimed work is a dashed empty square.

### Claim meter
"18 min left" over a 2px bar, 96px wide, filled in ink by the share of 30 minutes left.

## Do's and Don'ts

### Do:
- **Do** show a pending change in the queue, on its row and in the issue's own fields.
- **Do** put the primary action directly under the change block.
- **Do** offer the next waiting item after a decision.
- **Do** require a note to reject, and say why when it is missing.
- **Do** keep amber for what waits on a person.

### Don't:
- **Don't** group with cards, shadows or pills.
- **Don't** use the monospace for anything but keys and gutter signs.
- **Don't** add fake diff furniture: no hunk headers, line numbers or terminal styling.
- **Don't** use green or red for added and removed lines; they mean pass and blocked.
- **Don't** add an "approve all".
- **Don't** draw a button that does nothing. The front page's example shows the change
  block and says in words what the button would say.
