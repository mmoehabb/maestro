# Maestro web app UX plan

**Redesign the session overview and navigation.** Keep the dark terracotta identity, embedded HTML/CSS/JS, xterm.js, diff viewer and PR workflow. The main test is whether someone can find a waiting agent in another project, respond, and return without losing their place.

## Priority 1 — Keep status and controls reliable

- At 520px or less, the session header hides the entire badge group, including “Needs input” and read-only notices. Give critical states a persistent text line above the terminal. Move branch and lifecycle details into the secondary area first.
- The 2.5-second task refresh rebuilds Actions and drops keyboard focus. Update changed controls in place, support arrow navigation and return focus to the trigger on Escape. Group agent, review and session commands. Separate Stop and Cleanup and describe what each removes.

## Priority 2 — Make the overview useful across projects

- List currently leaves the main pane empty until a session opens. Use that space for a compact session table with title, project, agent, live state, PR status and age. Put search, project scope and a **Needs input** filter above both views. Keep a compact switcher beside an open terminal.
- The task list returns stored lifecycle data. Add a lightweight batch summary of runtime states without attaching to terminals or fetching screens. Distinguish unavailable data from a stopped agent. Show the same state on board cards without moving cards between Git stages.
- Keep the selected view, filters, scroll and originating row or card on return. On phones, add a lane selector with counts so users can reach any of the five columns directly.

## Priority 3 — Shorten setup

Put **Add project** directly on the first-run screen and explain repository and existing-folder modes. Offer **New session** when a project is empty. Keep the current project preselection when filtered.

## Validation

Reviewed the embedded app in Chromium with sample data at 1366×768 and 390×844, plus the Go task API and browser code. Live agent and forge operations remain untested.

Before release, test two projects with 20 sessions, one waiting agent and a disconnected runtime. Verify keyboard focus through multiple refreshes, visible notices with both phone keyboards, and return from a filtered board. Check first run with Git and ordinary folders, then diff, PR draft cancellation and archive recovery. Include AA contrast and reduced-motion checks.

## Keyboard-only acceptance

- Sign in with Tab and Enter. Add a project using folder buttons, then press
  c to create a session. Type command letters in the prompt and the agent.
  Verify they reach the focused editor and Escape reaches the agent in fullscreen.
- Return with Ctrl+Esc (Ctrl+Backtick on Windows). Press ? to inspect the
  bindings. Change the return key and disable single-character shortcuts.
  Reload, verify both preferences, then restore defaults.
- Use Ctrl/Cmd+K to search for a session. Navigate filtered rows and board
  lanes across several refreshes. Verify focus stays on the right task.
- Open a session, review the diff and resize it with the arrow keys. Cancel
  a PR draft, cancel Archive, then confirm Archive and reopen the session.
- With both optional views enabled, open two terminals, switch, rename,
  reorder and close one. Split the workspace using the layout menu. Focus
  a remote page, type into it, return to Maestro and switch back to List.
- Repeat on Linux, Windows and macOS with Chromium, Firefox and Safari where available.
