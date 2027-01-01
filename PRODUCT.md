# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

Software teams of about 2 to 20 people that already run coding agents. The team size is
an assumption, not yet tested.

- **Approvers**, often the team lead, open it on a phone a few times a day, between other
  things, to decide on one change an agent proposed. They need to understand the change
  and decide in under a minute.
- **Engineers** keep it open at a desk all day, keyboard in hand, to find the next issue,
  update it and get back to code.
- **Product leads** write issues a few hours a week, clearly enough for a person or an
  agent to finish.

AI agents use the product too, through an MCP server, never through this interface.

## Product Purpose

One calm place where a software team and its AI agents share the same work, and where
people stay in charge of the decisions that matter. Agents do routine work without
asking. Anything that changes what the team is building waits for a person, who sees
exactly what will happen before it does. Success is someone who opens it, knows within
five seconds whether anything needs them, and closes it if nothing does.

## Positioning

An approval covers one exact change, shown as the old value beside the new one, never as
the agent's description of it. Five fixed statuses and a short list of fields, with
nothing to configure.

## Operating Context

- Three core screens: a board, an issue page and an approval inbox.
- Four pages before sign-in. Three were added by the owner on 30 December 2026:
  a front page that says what Zentik is, a sign-in page, and a page about
  accounts. The fourth came with passkeys: the page a sign-in link opens.
- Nobody can register. Whoever runs Zentik makes a workspace and sends its
  owner a link; the owner adds people and sends each of them one. A link works
  once. People sign in with a passkey on their own device, and there are no
  passwords, by the owner's decision of 1 January 2027. The page about
  accounts says that nobody can register and takes nothing in. Sign-up will open later
  through a paid subscription; neither sign-up nor billing is built or sketched.
- Statuses are fixed: Backlog, Ready, In progress, In review, Done.
- An agent holds one issue at a time on a 30-minute claim that renews as it works.
- A proposal that nobody answers expires after 72 hours.
- "Needs you" counts only what the person looking can act on, by the owner's
  decision of 30 December 2026. Anyone who may edit answers a question; only
  an approver decides a change, and others see it listed as waiting for one.
- A person has one role in a workspace, by the owner's decision of 30 December
  2026: a viewer reads; a member also writes, edits and comments; an approver
  also decides what agents propose; an owner also manages people, projects and
  GitHub. There are four roles and no way to make another.
- A person opens every project in the workspace or the ones an owner chose for
  them, and changes between them from the project's name. What they cannot open
  is not named anywhere: not in the list, in Find, in "Needs you", in what
  blocks an issue or in its history. An issue that waits on hidden work says
  that it does. Agents are held to projects in the same way.
- Owners manage this on a People page. Nobody is removed: access ends, what
  they wrote keeps their name, and access can be given back.
- Merging stays in GitHub; a merged pull request moves its issue to Done.

## Capabilities and Constraints

- Built in Next.js. Changes show within 100 ms; nothing waits for an animation.
- WCAG 2.2 AA; every action works from the keyboard with a visible focus.
- Touch targets at least 44 px high.
- Desktop, tablet and phone, each laid out for that size. Light and dark follow the device.
- Left out of this version: sprints, custom fields, custom workflows, roadmaps, time
  tracking, built-in AI chat, native mobile apps. No empty space or menu items for them.

## Brand Commitments

- Amber means "a person is needed" and appears nowhere else, including in the brand. The
  one exception is the front page's example of a proposed change, labelled as an example.
- Red means blocked and green means checks pass, always with words or a shape as well.
- People are round and agents are square, so they can be told apart in black and white.
- Buttons say the result ("Raise to Urgent"), not "Approve". There is no "approve all".
- No robot faces, sparkles or purple gradients to signal AI.
- It must not look like Jira, Trello or Linear.
- The owner said these would make a polished result feel wrong: another dark SaaS
  dashboard; too dense to read on a phone; themed like a costume; too sparse to work in
  all day.
- The name is Zentik. No logo is chosen; set the name as plain text.

## Evidence on Hand

- The proposal and design brief, with sample content for a project called Checkout.
- A first round of two directions (Desk, Rundown) that the owner said looked designed by
  AI. Treat them as anti-references.
- No usage data. All content in the prototype is synthetic and labelled as sample data.
  The front page shows one invented example and says it is invented. It carries no
  customer names, quotes, counts or prices: there are none.

## Product Principles

1. **Show the exact change.** Old value beside new, built from the stored proposal.
2. **Amber is scarce.** If nothing needs a person, nothing on the screen is amber.
   The front page's labelled example is the one exception.
3. **Familiar where it counts.** The tool should disappear into the task.
4. **One notation.** What is proposed, what is approved and what already happened read
   the same way.
