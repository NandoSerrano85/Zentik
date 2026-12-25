# Zentik: proposal and design brief

Dec 24, 2026 · Fernando

> Copied from the working doc on 2026-12-24. This is the brief the design work started from. It was written before the name was chosen and before the Review direction was picked; [DESIGN.md](../DESIGN.md) records the result.

## Statement of purpose

**We are building one calm place where a software team and its AI agents share the same work, and where people stay in charge of the decisions that matter.**

Agents can now write code, open pull requests and work through a queue. The tools teams plan in were made for people alone. So a team either watches its agents closely, which wastes the help, or lets them run and finds out later what changed.

This product removes that choice. Agents do routine work without asking. Anything that changes what the team is building waits for a person, who sees exactly what will happen before it does.

The interface has done its job when someone opens it, knows within five seconds whether anything needs them, and closes it if nothing does.

## Proposal

We propose a web app with three core screens: a board, an issue page and an approval inbox. We are asking design to give it a look, a layout system and the detailed behavior of those screens.

**The problem**

- Trackers have become heavy. Jira reviewers describe [a steeper learning curve and more setup](https://g2.com/products/jira/reviews?page=11) than other tools, and want faster pages and simpler navigation.
- Much of that is noise. One Jira admin’s list is [too many fields, statuses, notifications and dashboards](https://community.atlassian.com/forums/Jira-Cloud-Admins-articles/How-do-you-support-users-and-keep-Jira-usable-What-s-working/ba-p/3199003).
- AI agents add a new problem: changes that nobody asked for and nobody noticed.

**Our answer**

- Five fixed statuses and a short list of fields, with nothing to configure.
- Agents appear on the board as teammates, clearly marked as agents.
- Risky changes wait in one inbox, each shown as the old value beside the new one.

**Who it is for first:** software teams of about 2 to 20 people that already use coding agents. The team size is our assumption, not yet tested.

**Left out of this version:** sprints, custom fields, custom workflows, roadmaps, time tracking, built-in AI chat and native mobile apps. Please don’t leave empty space or menu items for them.

## Who uses it

The approver matters most. Everyone else can use an ordinary tracker; nobody else serves this person well.

| Person | Where they are | What they need | What would fail them |
| --- | --- | --- | --- |
| **Approver**, often the team lead | On a phone, between other things, a few times a day | To understand one change and decide on it in under a minute | Approving without reading, or having to open three pages to understand |
| **Engineer** | At a desk, keyboard in hand, all day | To find the next issue, update it and get back to code | Waiting on the page, or reaching for the mouse |
| **Product lead**, who writes the issues | At a desk, a few hours a week | To write an issue clearly enough for a person or an agent to finish | A form with too many fields |

AI agents use the product too, but never through this interface.

## How the screens connect

```mermaid
flowchart LR
    S["Sign in"] -- "on a computer" --> B["Board<br/>all live work"]
    S -- "on a phone" --> I["Approval inbox<br/>what needs a person"]
    B -- "amber count" --> I
    B -- "open a card" --> P["Issue page<br/>one piece of work"]
    I -- "read the whole issue" --> P
    I -- "approve or reject" --> R["Result, in place<br/>applied, rejected or void"]
```

Two ways in: the board on a computer, the inbox on a phone.

An approver can decide without leaving the inbox. The full issue is one tap away when the change alone is not enough.

## Screens to design

Round 1 sets the look and proves the idea. Round 2 follows once a direction is chosen.

### Round 1

| Screen | Its one job | Must show |
| --- | --- | --- |
| **Board** | What is happening, and does anything need me? | Backlog and Done folded to counts; Ready, In progress and In review open; how many approvals are waiting |
| Card on the board | Who has this, and is it healthy? | Issue key, title, person or agent, priority; then whichever applies: time left on an agent’s claim, blocked, question asked, pull request checks |
| **Issue page** | Everything needed to do or review this work | Title, description, acceptance criteria, activity by people and agents, status, assignee, priority, labels, pull request, blockers |
| **Approval inbox** | Decide on one change, safely | Which agent, which issue, old value beside new, the agent’s reason marked as unchecked, when it expires, approve, reject with a note |

### Round 2

| Screen | Its one job |
| --- | --- |
| List and search | Find any issue by words, person, agent, label or status |
| Write an issue | Get a clear issue down fast, with acceptance criteria as their own field |
| Command menu | Do anything from the keyboard |
| First run | Create a project, connect GitHub, import a Jira CSV and see which rows were skipped and why |
| Sign in | Get out of the way |

## Moments that are hard to get right

These decide whether people trust the product. Each needs its own designed state in round 1.

1. **Nothing needs you.** The inbox is empty most of the time. It should feel finished, not broken.
2. **A claim is running out.** An agent holds an issue for 30 minutes, renewed as it works. Show the time left without making the board feel like a countdown.
3. **An agent asks a question.** Its work pauses until a person answers. The question must be readable and answerable from the card.
4. **The change went stale.** The issue was edited while a proposal waited, so the proposal is void. Say what changed, and that nothing was written.
5. **Two people open the same approval.** One decides first. The other sees who decided and what happened, not an error.
6. **Rejecting.** The note goes back to the agent, so writing one should be easy and should not feel like a penalty.
7. **A long change.** An agent rewrites a whole description. Show the difference so it can be read on a phone.
8. **A person takes work back from an agent.** This ends the agent’s claim at once. It should be quick, and say what happens to the work so far.
9. **The usual ones:** loading, offline, an error, a very long title, and 100 cards in one column.

## Look and feel

**Direction: a quiet control room.** Mostly still and neutral, so that the one thing needing attention stands out without shouting. It should feel precise and unhurried, made by someone who cares about type and spacing.

### Fixed

| Rule | Detail |
| --- | --- |
| Amber means “a person is needed” | It appears nowhere else, including in the brand |
| Red means blocked, green means checks pass | Always with words or a shape as well |
| People are round, agents are square | They must be told apart in black and white |
| Buttons say the result | “Raise to Urgent”, not “Approve” |
| No “approve all” | Approving in bulk means not reading |
| Accessibility | WCAG 2.2 AA; every action works from the keyboard with a visible focus |
| Touch | Targets at least 44 px high |
| Speed | Changes show within 100 ms; nothing waits for an animation |
| Themes | Light and dark, following the device, designed together |
| Screen sizes | Desktop, tablet and phone, each laid out for that size |

### Yours to decide

Typefaces, the neutral palette, density, corner and line style, icons, motion, and how the time left on a claim is drawn. The name and logo are not chosen, so use a plain text placeholder.

### Avoid

- Robot faces, sparkles, or purple gradients to signal “AI”
- Dashboards of numbers nobody acts on
- Boxes inside boxes; use space and type before borders
- Hiding an approval’s details behind a hover or an extra click
- Looking like Jira, Trello or Linear

## Sample content

Use this instead of placeholder text. It is invented, and it is consistent across the three screens. The project is called Checkout, with 14 issues in Backlog and 37 in Done.

| Issue | Title | Status | Held by | Situation |
| --- | --- | --- | --- | --- |
| CHK-151 | Retry failed webhooks with backoff | Ready | Nobody, open to agents | High priority |
| CHK-149 | Show tax before the final step | Ready | Ana R., person | Medium priority |
| CHK-146 | Split the payment form into steps | In progress | builder-2, agent | High priority, 18 minutes left on its claim |
| CHK-144 | Upgrade the payments SDK | In progress | Marcus T., person | Blocked by CHK-139 |
| CHK-142 | Reject expired discount codes | In review | builder-1, agent | Pull request 88, checks pass |
| CHK-140 | Log the reason for each refund | In review | builder-3, agent | Asks: “Can customers see this reason?” |

**Waiting for approval**

1. The agent **planner** wants to change the priority of CHK-151 from High to Urgent. Reason given: “Three open issues are blocked by this one.”
2. **builder-1** wants to create an issue in Backlog, “Delete the unused discount table”. Reason given: “Nothing has read this table since the new codes shipped.”

**CHK-146 in full**

- **Description:** Customers abandon the form on phones. Show address, delivery and payment one at a time, and keep what they typed when they go back.
- **Acceptance criteria:** each step works with a keyboard and a screen reader; going back keeps every field; the existing payment tests still pass.

## What to deliver

1. **Two directions** for the board and the approval inbox, on desktop and phone. They should differ in layout and character, not only in color. We choose one.
2. **Round 1 screens** in the chosen direction at 1440, 834 and 390 px wide, in light and dark, with the hard moments above.
3. **Round 2 screens** at the same sizes.
4. **A handoff kit:** color, type and spacing values as named tokens, each component with all its states, and notes on keyboard order and motion. The app will be built in Next.js.

### How we will judge it

- [ ] Shown the board for five seconds, someone can say how many things need them.
- [ ] In a grayscale print, they can tell which cards belong to agents.
- [ ] After reading one approval, they can say what will change and what happens if they reject it.
- [ ] They can decide on that approval on a phone in under a minute, using one hand.
- [ ] Every text and control meets AA contrast in both themes.
- [ ] Every round 1 action has a drawn keyboard path.

## Open questions

| Question | Our suggestion | Blocks round 1? |
| --- | --- | --- |
| How does an approver learn that something is waiting when the app is closed? Nothing is planned yet, and a proposal expires after 72 hours | One email per proposal, with a link to it | No, but the inbox must open well from a link |
| Should there be a page listing every agent and what it is doing? | Not yet; let the board filter by agent | No |
| Can anyone on the team approve, or only named people? | Named people; everyone else sees the item without the buttons | Yes, it changes the inbox |
| What is the product called? | Decide after a direction is chosen | No |

## Starting prompt for an AI design tool

Paste this along with the document.

```
Read the attached brief in full before drawing anything.

Phase 1. Propose two directions for the board and the approval inbox, each at
1440 px and 390 px wide. They must differ in layout and character, not only in
color. For each, say in two sentences what it does for the approver. Use the
sample content as written. Follow every rule under "Fixed" and nothing under
"Avoid". Then stop and wait for a choice.

Phase 2. In the chosen direction, design the board, issue page and approval
inbox at 1440, 834 and 390 px, in light and dark, with all nine hard moments.
Check the result against "How we will judge it" and list anything that fails.
Then stop and wait for approval.

Phase 3. Design the round 2 screens and the handoff kit.

Do not add features, screens, metrics or a product name that the brief does not
mention. If something is unclear, ask instead of guessing.
```
