# Maestro

**tmux for coding agents.** Run Codex, agy, OpenCode, Claude Code, Qoder, Kimi Code, Cursor Agent, Crush, Kilo, Gemini CLI, GitHub Copilot CLI, Aider, Cline, Qwen Code, Pi, Mistral Vibe, Goose, Kiro, Factory Droid and Auggie side by side in tabs. Each tab is a task with its own git worktree that becomes a PR, and Maestro keeps the history so you can switch agents without losing context.

## Install (from source)

```bash
go install github.com/mmoehabb/maestro/cmd/maestro@latest
```

## Development

### Application

Requires Go 1.26+ (see `go.mod`). Optional: [golangci-lint](https://golangci-lint.run) v2.9.0+ built with a compatible Go version, [goreleaser](https://goreleaser.com) v2.

```bash
make build      # bin/maestro and bin/maestrod
make desktop    # optional desktop application
make test       # go test -race ./...
make lint       # run the pinned Go-compatible golangci-lint
make snapshot   # local cross-platform release build into dist/
```

`make lint` and `make fmt` fetch the pinned linter through Go without replacing an installed binary. Set `GOLANGCI_LINT=golangci-lint` to use your own compatible installation.

## Available now

Run inside a Git checkout with at least one commit:

```bash
maestro new "Fix login" -a codex -b main -p "Repair the login flow"
maestro               # start/connect to the daemon and attach to task agents
maestro attach        # reconnect to existing agent processes
maestro daemon status
maestro stop fix-login # stop one agent and save its history
maestro daemon stop   # stop all project agents and shut down the daemon
maestro rename fix-login "Repair login" # edit the display title
maestro open fix-login # restore tabs, focused on this task
maestro ls
maestro ls --all --json
maestro tabs --archived # list archived tabs (tabs is an alias for ls)
maestro archive fix-login
maestro reopen fix-login
maestro rm fix-login    # delete an archived task and its saved history
maestro switch fix-login -a agy # open the TUI and hand off this task
maestro history fix-login
maestro history fix-login --json
maestro config         # print effective configuration
maestro config path   # print global config file location
maestro doctor        # executable paths, versions, keyboard probe and prefix
```

`new` provisions a task without opening the TUI, so it also works in scripts. `maestro` and `maestro open` launch all unarchived task tabs. Creating a task inside the TUI immediately launches its agent. A failed agent launch stays visible with retry instructions. Closing the TUI or pressing `prefix q` detaches while agents continue running. `maestro daemon stop` stops agents, saves their final history, and shuts down the project daemon.

## Desktop app

Maestro Desktop opens the web app in a native window. Build from the repository
root with Go 1.26+ and Make.

- Linux needs Qt 6 WebEngine with **Chromium 108 or newer** for WebRTC
  and responsive pane layouts. Ubuntu 24.04's stock Qt 6.4 packages can
  build the app, but running it requires a newer Qt WebEngine runtime.
  The app checks the Chromium version at startup. To build, install a
  C++17 compiler, pkg-config and Qt development packages (`qt6-base-dev` and
  `qt6-webengine-dev` on Ubuntu, `qt6-qtbase-devel` and `qt6-qtwebengine-devel`
  on Fedora). Prebuilt binaries need the Qt 6 WebEngine Widgets runtime
  (`libqt6webenginewidgets6` on Ubuntu or `qt6-qtwebengine` on Fedora).
  The launcher listens on a private, random loopback port while the app runs.
- macOS and Windows use [Wails v3](https://github.com/wailsapp/wails).
  Install Xcode Command Line Tools on macOS or the WebView2 Runtime on Windows.

```bash
make desktop
./bin/maestro-desktop    # bin/maestro-desktop.exe on Windows
```

- **Connect** opens a trusted Maestro server by its base URL, such as
  `https://maestro.example.com` or `http://127.0.0.1:3484`. Sign in when
  prompted. Projects, agents and shells run on that server.
- **Host** runs the server inside the app using your usual Maestro data and
  configuration. It starts on this computer only at `127.0.0.1:3484` by default.
  Choose a network address to share with other clients, then give them the
  displayed URL. Choose another port if one is already in use.
- Remote access, Terminal and X11 desktop sharing require sign-in, including
  on the host. Copy the generated password before opening the workspace.
  If `MAESTRO_WEB_PASSWORD` is set, use that password instead. The server
  uses plain HTTP. Use a trusted VPN, a TLS proxy or an SSH tunnel to a
  loopback server. See [Web app](#web-app) for host access and WebRTC requirements.
- **Ctrl+Shift+L** (**Cmd+Shift+L** on macOS) returns to the launcher.
  Returning or quitting stops a server started by this window, with confirmation for shared hosts.
  Connected servers keep running. For background hosting, use `maestro service start`.

The launcher remembers the last mode, server URL, listening address and port
in `desktop.json` in the Maestro data directory. The launcher never saves passwords.

### Auto-host over Tailscale

Under **Host**, check **Auto-host on startup**, choose a port and optional
access settings, then select **Start server**. After a successful start, Maestro
remembers these choices. Terminal and desktop sharing default to off. Desktop
sharing is skipped outside Linux X11.

Install the Tailscale CLI on the app's PATH and complete sign-in first.
On Linux, Maestro checks `tailscale status --json` and reuses a running
connection. Otherwise it runs `tailscale up`. If Linux denies permission,
Maestro requests desktop authorization through Polkit for
`/usr/bin/tailscale up` only. Maestro continues running as your user.
If the prompt is unavailable, run `sudo tailscale up` in a terminal and
retry with **Start server**.

For unattended reconnection on Linux, an administrator can optionally
designate your account as the [Tailscale operator](https://tailscale.com/docs/reference/tailscale-cli).
Run `sudo tailscale set --operator="$(id -un)"` from your regular account.
This grants that account ongoing control of the local Tailscale daemon
and replaces any existing operator. Disabling auto-host leaves this grant
in place.

On macOS and Windows, Maestro runs `tailscale up` on each auto-host launch.
On all platforms it binds to the IPv4 address from `tailscale ip -4` and
displays the server URL and sign-in details. If startup fails, retry with
**Start server** or uncheck the option to host manually.

Use **Connection → Return to launcher** to change settings. Unchecking
**Auto-host on startup** disables it immediately. Quitting Maestro leaves
Tailscale connected. This option does not launch the app at OS sign-in.

## Web app

The same binary can serve a browser interface with the full task workflow:
pick any project directory, create agent sessions, follow their live output,
send prompts, and push, create, review, merge and archive PRs.

```bash
maestro serve                          # http://127.0.0.1:3484, no sign-in
maestro serve --host 0.0.0.0 --port 3484
maestro service start                  # same flags as serve; runs in background
maestro service status
maestro service stop                   # agents save their history first
```

- **Maestro**, **Terminal**, and **Desktop** are workspace tabs. To enable both optional views, run
  `maestro serve --enable-terminal --enable-desktop`. The same flags work with
  `maestro service start`. Sign in with the web password, even on loopback.
- Select a tab to focus its pane or replace the focused view. On wider screens,
  use the arrow beside a tab to **Open Left** or **Open Right**, or drag the tab
  onto either half of a pane. Drag a divider to resize, use its arrow keys, or
  double-click to equalize the two widths. **Maximize** and **Restore** keep the
  arrangement. **Hide** removes a pane and keeps its session running. Narrow
  screens show one view at a time and restore the split when space permits.
- **Terminal** starts a shell in the home directory of the account running
  Maestro, with that account’s permissions. Select **Open in terminal** in a
  task’s header to start a new shell in its worktree or existing project
  directory. Use the terminal icon beside a project in the sidebar to open a
  shell at the project root. Restarting either tab opens a shell in the same
  directory.
  Use **+** for another shell in the home directory,
  double-click its name to rename it, drag to reorder, or use **×** to close it.
  Background shells keep running. Reloading or closing the web page, losing the
  connection, or signing out ends the shells. For remote access, use the web
  sign-in over a TLS proxy or use an SSH tunnel to a loopback-bound server.
- **Desktop** shares the logged-in Linux X11 session, including visible windows
  and the pointer. Anyone with the web password can take full control while
  enabled, without local confirmation. Only one client can connect at a time.
  The old `--enable-browser` flag is retired. Enable desktop access explicitly.
  Start Maestro from the graphical session with `DISPLAY` and X authorization
  available. Install FFmpeg with x11grab and libvpx and enable XTEST.
  Wayland, macOS and Windows hosts do not support sharing.
- For Tailscale, run `maestro serve --host "$(tailscale ip -4)" --enable-desktop`.
  Allow trusted clients to reach the same port (default 3484) over both TCP
  and UDP. Connect directly to the host address. WebRTC video has no relay
  fallback, so forwarding only HTTP or using an SSH tunnel alone will fail.
- Open **Desktop** and choose **Connect**. Select a monitor or all displays.
  Auto adjusts resolution and bitrate with network conditions. Quality uses
  native resolution and Performance caps width at 960 pixels. Try 30 fps if
  60 fps overloads the host. RTT measures network round trips, not display lag.
  Use Fit or zoom and Shift+wheel to pan. On touchscreens tap to click, hold
  for right-click, scroll with two fingers and drag to pan when zoomed.
  Click the video to give it keyboard focus. Switching monitors or resuming a
  hidden pane waits for fresh video before accepting input. The mobile keyboard
  supports printable ASCII on a US host keyboard layout.
  **Send keys** forwards common i3 shortcuts intercepted by the client.
  Hiding the pane pauses capture and retains control. **Disconnect**, sign-out
  or closing the connection frees the slot and leaves host applications open.
- In Add Project, select **Use existing directory (no worktree)** to run sessions
  directly in the selected folder, including folders without Git. Maestro
  saves this mode with the project.
- **Remove project** hides a project and keeps its sessions, history, and
  worktrees. If its directory is missing, select the project to remove it from
  the **Project unavailable** screen.
- Choose **Create PR** to review the branch and edit the title and description.
  The draft includes the session goal, notes, latest handoff, and commits.
  Remove any private details before selecting **Push and create PR**.
  Cancel closes the draft without pushing.
- The web app runs each project inside the server process, like a project
  daemon: the desktop TUI can attach to the same project while the web app is
  serving. If a daemon already owns the project, the web app attaches while
  browser terminals are open (the TUI can re-attach afterwards) and shows a
  read-only terminal while a desktop TUI holds the lease.
- Sessions are live xterm.js terminals: keystrokes, model pickers and other
  interactive agent UIs work in the browser. The terminal assets are embedded
  in the binary (vendored under `internal/web/static/vendor`).
- On phones, interactive terminals use Maestro's on-screen keyboard. Tap
  **Symbols** for punctuation or tap **Ctrl** or **Alt** to modify the next
  key. Select **Use device keyboard** for multilingual input alongside the
  terminal shortcuts. **Use Maestro keyboard** restores the custom layout.
- Use **List** to scan session titles, projects, agents, activity, Git
  progress and last update times. Search across projects or select a project
  to narrow the results. **Needs input** filters List and Board to agents
  waiting for a response. **Unavailable** means the server has no live view
  of that project. Checking activity does not start agents or claim a daemon
  lease. Open a session to connect, then use **Return to sessions** or
  **Return to board** to go back to the filtered view.
- The session switcher, List, and Board show CI as pending, passed, failed,
  or no checks when the provider reports a result. Closed and merged pull
  requests show their PR state in place of the CI result.
- Select **New session** and choose a project in the dialog. The current
  project filter sets the default. Choose a local or
  remote-tracking branch for the worktree, or select **Custom ref…** to
  enter a tag, commit, or other Git ref. Expand Completed to find merged,
  closed and archived sessions.
- Select **Board** to see sessions grouped by lifecycle. Search and project
  filters apply to the board, and cards move automatically as sessions are
  updated. Select a column heading to collapse or expand it. All columns,
  including **Archived**, start expanded. Use **Jump to…** to reach a column
  directly. Open a card for its terminal and
  actions, then use the board icon to return. Maestro remembers your **List**
  or **Board** preference in the browser.
- Select **Diff** to compare the worktree with its base branch. Drag the
  divider on wide screens, collapse individual files, toggle line wrapping
  or expand the panel. Use Refresh to load the latest changes.
- The **⋯ Actions** menu includes agent switching, restart, timeline, notes,
  rename, checkpoints, stop and cleanup. On phones it also includes push
  and pull request actions. Use the arrow keys to move between actions
  and Escape to return to the menu button.
- Binding anything other than the loopback interface (for example
  `--host 0.0.0.0`) requires a password. A random password is generated at
  startup and printed exactly once in the CLI output; store it immediately,
  because it is never written to disk or logs. The interface is not served
  over TLS, so prefer an SSH tunnel or a TLS-terminating proxy in front of it
  for remote access.
- The UI ships inside the binary (no external assets) and is responsive, so
  sessions are usable from a phone.

### Web keyboard shortcuts

Press **Ctrl+Esc** inside an agent, terminal or remote desktop to return to
Maestro. Windows uses **Ctrl+Backtick** by default. Press Enter on the session
title, terminal tab or selected Desktop tab to go back in. Other keys go to
the embedded application. Text fields and dialogs keep their editing keys.

Press **?** for shortcuts in the current view, or use the keyboard button.
Open **Keyboard preferences** there to change the return key or turn off
single-character shortcuts. Preferences are local to this browser.

| Keys | Web action |
|---|---|
| `Ctrl+K` / `Cmd+K` or `:` | Search commands, projects, sessions and terminals. Use arrows and Enter to choose. |
| `1`, `2`, `3` | Maestro, Terminal, Desktop (when enabled) |
| `[`, `]` | Previous or next workspace, or shell in Terminal |
| `w`, `/`, `i` | Switch session, search, jump to next session needing input |
| `j`, `k`, arrows, Enter | Browse sessions and open the focused row or card |
| `b`, `l`, `s` | Board, list, toggle sidebar |
| `c` | Create session or new host terminal |
| `d` | Confirm archive of the open session or close a host terminal |
| `o`, `f`, `t` | Actions, fullscreen, worktree terminal |
| `,`, `n`, `h` | Rename, notes, timeline |
| `a`, `x`, `Shift+R`, `u` | Switch agent, stop, restart fresh, reopen |
| `Shift+D`, `Shift+C` | Diff, save checkpoint |
| `p`, `Shift+P`, `m` | Push, create PR, merge PR |
| `F2`, `Shift+Left/Right` | Rename or move a host terminal |

Session actions apply to the open session. When browsing rows, open one first.
Archive stops the agent and keeps history and the worktree. Cleanup is separate.

## Terminal UI keyboard shortcuts

The prefix is `ctrl+m` after the terminal confirms keyboard disambiguation, otherwise `ctrl+b`. Enter always reaches the agent. Use `prefix ?` for help:

| Keys | Action |
|---|---|
| `alt+1…9`, `alt+h` / `alt+l` | Select, previous / next tab |
| `prefix :` | Search actions and tasks |
| `prefix D` | View diff against the task base |
| `prefix s` | Toggle tabs / sidebar |
| `prefix f` | Toggle full-screen agent view |
| `prefix T` | Preview and save a color theme |
| `prefix a` | Switch agents with context handoff |
| `prefix h` | Task timeline and expandable conversation history |
| `prefix H` | Copy the handoff instruction for manual-prompt agents |
| `prefix n` | Edit task notes (Ctrl+S saves, Esc cancels) |
| `prefix ,` | Rename the task title (Ctrl+S saves, Esc cancels) |
| `prefix C` | Stop the agent and save a portable task checkpoint |
| `prefix c` | New task: title, base branch, agent and prompt. Press `F2` in the base branch field to browse branches. |
| `prefix d` | Hide the current tab and stop its agent |
| `prefix g` | Sign in to the repository’s GitHub/GitLab host |
| `prefix p`, `prefix P`, `prefix m` | Push, create/open PR, merge PR |
| `prefix &`, `prefix u` | Archive/clean up, reopen an archived task |
| `prefix x`, `prefix r` | Stop, restart/resume the agent |
| `prefix R` | Explicitly start a fresh session |
| `prefix t` | Open shell in task worktree |
| `prefix z` | Suspend the maestro app |
| `prefix [` | Scroll history with j/k, arrows and page keys; y copies history |
| `prefix e` | Open default/configured editor in current worktree |
| `prefix prefix` | Send the prefix itself to the agent |
| `prefix q` | Detach; agents keep running |

Click tabs to switch or drag to reorder. Mouse input within the terminal is forwarded; the wheel enters Maestro's scrollback. Background panes keep processing output. Runtime icons show Starting, Working, Done, NeedsInput, Exited and Crashed. Done uses native turn signals when available. A recognized native turn stays Working through silent tool execution; terminal notifications and the configurable quiet timer serve as fallbacks when native monitoring is unavailable. These fallbacks are heuristics, not proof that a long-running tool has finished. Codex approval and question dialogs show NeedsInput using the current terminal screen and recognized approval notifications. Navigation, typing and paste keep a recognized dialog pending until it closes or the native turn ends. Other agents use configurable output hints; these are heuristics. `icons = "nerd"` conservatively uses Unicode glyphs because terminal glyph width does not reliably identify installed fonts; `ascii` uses ASCII runtime icons.

### Background agents and task titles

Maestro automatically starts a per-project daemon using its own executable;
release archives also include `maestrod` for foreground supervision. No service
installation is required. Unix uses an owner-only socket; Windows uses a named
pipe restricted to the current user. Linked worktrees share the same daemon.

Detach with `prefix q`, then run `maestro attach` or `maestro open <task>` to
restore terminal screens, scrollback, and status without restarting agents.
Input accepted before detach is drained. Stop individual agents with `prefix x`
or `maestro stop <task>`. `maestro daemon stop` shuts down all agents in this project.
The daemon stays running until explicitly stopped; restarting it reloads configuration
and resumes saved native sessions when the TUI opens. Environment changes also
require a daemon restart. A daemon or machine crash can lose the last unsaved
terminal output; saved native history and session identity remain available.

Notifications continue while detached. Cleanup requiring confirmation waits until
attachment; background work never answers agent approvals or Git credential prompts.
On connection loss, detach and attach again. Protocol mismatches require stopping
the old daemon before starting the new version. Startup logs are stored under
`<data>/maestro/locks/<repository-key>.daemon.log`.

Use `maestro rename <slug> "New title"`, `prefix ,`, or “Rename task title” in the
palette. Titles accept up to 512 UTF-8 bytes without control characters. The slug
used by commands, branch, and worktree stay unchanged. See the
[Phase 5 acceptance checklist](docs/P5_UX.md) for platform and GitLab checks.

### Palette, diff, layouts, and themes

Use `prefix :` to search actions and tasks with fuzzy matching. Arrow keys select,
Enter runs the selection, and Escape returns to the agent. Actions retain their
usual confirmations. `prefix ?` opens scrollable help.
Clipboard paste and terminal bracketed paste both work in the palette. Agent
switching keeps the selected item visible in long lists; use PgUp/PgDn or the
mouse wheel to read long diagnostics and confirmation text.

`prefix D` opens a read-only diff of the task base against the current tracked
working tree, including committed, staged, and unstaged changes. Untracked paths
are listed separately and binary changes are identified. Use arrows/j/k to
scroll, left/right to pan, `r` to refresh, and Escape to close. Output is capped
at 2 MiB with an explicit truncation notice. External diff tools and textconv
filters are disabled in this view. `prefix d` still hides the current tab.
Horizontal scrolling reaches the end of every retained line, including long
minified files, and stops at the last useful column.

`prefix s` toggles a sidebar; below 72 columns it falls back to top tabs.
Drag a task onto another task to reorder in either layout. The order is saved
in SQLite and restored on the next launch. Your active agent stays selected.
Reopening an archived task appends it to that saved order.

Choose from four built-in themes:

| Theme | Command name | Colors |
|---|---|---|
| Forest | `dark` | Forest green, peach, and sage |
| Paper | `light` | Warm cream, ink, and terracotta |
| Catppuccin | `catppuccin` | Charcoal with pastel blue and lavender |
| Tokyo Night | `tokyo-night` | Deep navy, blue, and violet |

```sh
maestro theme                     # list themes and the current selection
maestro theme tokyo-night         # save globally
maestro theme light --local       # save for this repository
maestro theme auto                # follow the terminal background
```

Inside the TUI, use `prefix T` or search “Choose color theme” in the command
palette. ↑/↓ previews each theme immediately; Enter saves and Escape restores
the previous choice. The picker saves globally unless the repository already
sets its own `theme`, in which case it updates that override. CLI changes apply
on the next TUI launch. `--local` resolves linked worktrees to the main checkout.
Existing configuration comments and unrelated settings are preserved.

`auto` is the default selection mode rather than an additional palette.
Set `theme` to `auto`, `dark`, `light`, `catppuccin`, or `tokyo-night`. Auto asks
the terminal for its background color and defaults to dark if it gets no reply.
The default dark palette matches the website preview: a forest-green surface,
peach accent, and sage status colors. Light mode uses the site's cream and ink
palette. The shell has spaced tabs, an agent/status heading, inset panes, and
separate Git status and shortcut bars; short terminals use compact spacing.
Explicit Catppuccin and Tokyo Night palettes remain available.
Themes style Maestro's interface; agent programs retain their own ANSI colors.
Custom palettes require all eight colors:

```toml
theme = "my-theme"

[themes.my-theme]
background = "#20242c"
foreground = "#e5e9f0"
muted = "#adb8c9"
accent = "#8fbcff"
success = "#a3d9a5"
warning = "#f0ca80"
error = "#f49b9b"
merged = "#c9adf0"
```

Background Done/NeedsInput transitions show local alerts and briefly highlight
the task. Desktop delivery honors `[activity] notify_on = ["done", "needs_input"]`;
use `notify_on = []` to disable it. An unfocused terminal also receives alerts for
its selected task when focus reporting is supported. Linux uses `notify-send`,
macOS uses `osascript`, and Windows uses PowerShell and a temporary notification-area icon.
OS permissions, desktop services, and notification settings determine delivery.
Missing helpers leave the in-app alerts available and report availability once.

See [custom agent configuration](docs/CUSTOM_AGENTS.md) for complete template,
session identity, manual prompt, handoff, and troubleshooting guidance, and
[the P4 UX checklist](docs/P4_UX.md) for manual acceptance checks.

### GitHub and GitLab authentication

Run `maestro auth login`, or press `prefix g` inside Maestro, to start the
appropriate CLI's interactive login. Install `gh` for GitHub or `glab` for GitLab. `maestro auth status`
checks the credentials used by PR, CI, review, and merge commands.

Credential precedence is `GH_TOKEN`, `GITHUB_TOKEN`, `gh auth token`, then
`github.token` in configuration. Unset token environment variables before
interactive login; they override credentials stored by `gh`. After login,
retry `prefix P` to create or open a PR. Uppercase shortcuts require Shift;
`prefix p` pushes the branch.

For GitLab, token precedence is `GITLAB_TOKEN`, `GITLAB_ACCESS_TOKEN`, `OAUTH_TOKEN`,
`glab config get token --host <host>`, then `gitlab.token`. GitLab.com is detected
automatically. For a self-hosted instance, set:

```toml
[gitlab]
host = "gitlab.example.com"
# token = "..."  # Prefer glab's credential storage or environment variables.
```

`maestro auth login --host gitlab.example.com` also works outside a repository.
GitLab merge requests use the existing `pr`/merge workflow, including pipeline
and approval badges and expected-head protection. Squash and merge are supported;
GitLab project settings control the underlying merge strategy. `rebase` is rejected
rather than silently changing strategy. Unavailable approval data stays unknown.

Git pushes use Git's credentials separately. For HTTPS remotes, use
`gh auth setup-git` if Git still prompts for credentials; SSH remotes require
a working SSH key.

In the desktop or web app, open **Git authentication** from the project's
key icon or a session's actions menu. For SSH remotes, choose an existing
private key from the host's `~/.ssh` directory or use the default SSH
configuration and agent. **Test connection** checks read access to
`origin`. **Save** remembers the filename for this project's web and
desktop pushes and pull requests.

Git prompts appear in the initiating tab over localhost or HTTPS (including
a TLS proxy on the host). Remote HTTP clients can use credentials already
available on the host. When sharing over Tailscale, the hosting desktop
window connects locally. Maestro does not save passphrases or copy keys.
Canceling a prompt stops the operation and keeps the PR draft available.

In the TUI, Git and SSH credential requests appear in a masked input.
Press Enter to submit or Esc (also Ctrl+C) to cancel the operation and close
the prompt. Passphrases retain spaces and symbols. Background cleanup never
opens a credential prompt; retry it manually if authentication is required.

### Archive and delete tabs

`maestro archive <task>` hides a task from the tab bar and default listings.
Inside the TUI, `prefix d` stops the current agent, saves its final history, and
archives the tab. Worktrees, branches, session identity, and saved history are
preserved. `maestro reopen <task>` makes the tab available in the attached TUI or on the next attachment. Stop a running agent with `maestro stop <task>` before CLI archive/cleanup.

Reopening a task with a retained PR restores its PR lifecycle so polling can
detect changes made while it was archived. After cleanup of a completed task,
reopening creates a fresh branch for the next cycle. This allows normal pushes
after a squash merge even when the Git host retains the previous source branch.

Recreated worktrees receive the configured `worktree.copy` files and
`worktree.setup` commands before the task becomes active. Failed provisioning
keeps the task archived; retrying reopen resumes at the unfinished step.
Cleanup preserves commit snapshots under `refs/maestro/recovery/<task-id>/<commit>`
across successive task cycles, including local commits saved during force cleanup.

`maestro tabs` (also `ls` or `list`) lists unarchived tasks. Use `--all` to include
archived tasks, `--archived` to show only archived tasks, and `--json` for scripts.
These listings remain available while the TUI is running.

`maestro rm <task>` (also `delete`) permanently deletes an archived task and all
its saved Maestro history. It refuses unarchived tasks. The Git worktree and
branch remain on disk; this command does not clean them up or delete the agent's
own logs. Retained branches/worktrees must be dealt with before reusing the same
task slug. Quit the TUI before using CLI archive, reopen, or delete commands,
since the TUI holds the project lock.

### Session resume

Maestro includes these presets by default in the new-task picker and through `maestro new -a <agent>`:

| Agent key | Executable | Session identity |
|---|---|---|
| `codex` | `codex` | Discovered from rollout metadata |
| `agy` | `agy` | Discovered from the workspace-to-conversation cache |
| `opencode` | `opencode` | Discovered from its JSON session listing |
| `claude` | `claude` | Maestro supplies a UUID using `--session-id` |
| `qoder` | `qoder` | Maestro supplies a UUID using `--session-id` |
| `kimi` | `kimi` | Discovered from Kimi Code's `~/.kimi-code/sessions` metadata |
| `cursor-agent` | `cursor-agent` | Allocated by `cursor-agent create-chat` before launch |
| `crush` | `crush` | Discovered from project session listing; manual prompts |
| `kilo` | `kilo` | Discovered from project session listing; manual prompts |
| `gemini` | `gemini` | Discovered from saved project session metadata |
| `copilot` | `copilot` | Maestro supplies a UUID using `--session-id` |
| `aider` | `aider` | Per-session chat history file; manual prompts |
| `cline` | `cline` | Discovered from `~/.cline/data/db/sessions.db` or session manifests; manual prompts (`--tui`) |
| `qwen` | `qwen` | Discovered from `~/.qwen/projects/*/chats/*.jsonl` |
| `pi` | `pi` | Discovered from `~/.pi/agent/sessions/**/*.jsonl` |
| `vibe` | `vibe` | Discovered from `~/.vibe/logs/session/*/meta.json`; manual prompts |
| `goose` | `goose` | Discovered from `goose session list --format json` or `sessions.db`; manual prompts |
| `kiro` | `kiro-cli` | Discovered from `~/.kiro/sessions/cli` or `data.sqlite3`; manual prompts |
| `droid` | `droid` | Discovered from `~/.factory/sessions/**/*.jsonl`; manual prompts |
| `auggie` | `auggie` | Discovered from `auggie session list --json`; manual prompts |

Install and authenticate the chosen CLI separately; `maestro doctor` checks executable availability. Override the preset's `cmd` if your installation uses another executable name, such as `agent` for Cursor or `qodercli` for older Qoder installations. The argument flags must also be supported by that version.

Claude, Cursor and Pi accept an initial prompt while remaining interactive. Qoder, Gemini and Qwen Code use `--prompt-interactive` ([Qoder CLI reference](https://docs.qoder.com/cli/cli-reference)). Copilot uses `--interactive` and requires a version supporting `--session-id`. Kimi's [`--prompt`](https://github.com/MoonshotAI/kimi-code/blob/main/docs/en/reference/kimi-command.md) runs non-interactively with automatic approvals, and Cline runs positional prompts in one-shot auto-approve mode (`--tui` keeps it interactive). Crush (including Hyper configurations), Kilo, Aider, Cline, Mistral Vibe, Goose, Kiro, Factory Droid and Auggie use manual prompt entry: start without `-p` (leave the dialog's first prompt blank) and type in the agent pane, using `prefix H` to copy handoffs. Maestro rejects launch-time prompts for `manual_prompt = true` presets before creating a worktree. The Kimi preset targets the current Kimi Code CLI and its `.kimi-code` session layout, not the older Python CLI's `.kimi` storage. Cursor session allocation uses its documented [`create-chat`](https://cursor.com/docs/cli/reference/parameters) command. Aider restores history from `.maestro/local/aider-<session-id>.history.md`. All generic presets without native adapters use terminal history and heuristic activity detection.

Maestro saves native session IDs and resumes by ID without replaying the first prompt. Codex, agy and OpenCode also import native messages and tool activity. Private formats can change; parser failures retain existing history and fall back to terminal capture. If an existing resumable task has no discoverable ID, Maestro shows an error and offers `prefix R` for an explicit fresh start.

Custom agents can write their ID to a worktree-relative `session_file`, or opt into a generated UUID if they support client-supplied IDs:

```toml
[agents.custom]
cmd = ["my-agent", "--profile", "work"]
generate_session_id = true
new = ["--session-id", "{{.SessionID}}", "{{.Prompt}}"]
resume = ["--resume", "{{.SessionID}}", "{{.Prompt}}"]
input_hints = ["Approve?"]
# Alternative to generate_session_id: session_file = ".maestro/session-id"
```

Use a string for the executable alone, or an array with the executable followed by fixed arguments. Maestro passes the fixed arguments before the `new` or `resume` arguments on interactive launches. Argument templates render directly into argv; empty arguments are dropped and prompts are never interpreted by a shell. `MAESTRO_TASK` and `MAESTRO_SESSION_ID` are also available to the child process. Stateless custom agents with no resume arguments restart as new processes.

Agents that allocate IDs through a separate command can instead use `session_create = ["create-chat"]`. Maestro runs those literal arguments with the configured executable in the task worktree before the first launch, captures the single ID from stdout, and supplies it as `{{.SessionID}}`. It does not run that command when resuming. This setting requires resume arguments and cannot be combined with `generate_session_id` or `session_file`.

Set `manual_prompt = true` when an agent cannot accept an initial prompt in interactive mode. This rejects launch-time prompts with instructions to enter them in the pane.

Use global `agents.toml` to replace the shipped agent list. Find the file with
`maestro config path --agents` and print a starting catalog with
`maestro config agents --defaults`. An entry such as
`[agents.work-codex]` with `preset = "codex"` inherits the shipped command,
arguments, and native integration under a new name.

Maestro starts with the shipped catalog when `agents.toml` is absent. The
global `config.toml` and then the main checkout's `.maestro.toml` can add
agents and override individual fields. The `new` flags override task choices.
See the [custom agent guide](docs/CUSTOM_AGENTS.md) for examples and
[the default config](internal/config/defaults.toml) for other settings.

Data lives in the platform's XDG data directory under `maestro`: `maestro.db`, `locks/`, and `worktrees/<repository-key>/<task-slug>/`. The repository key hashes the Git common directory, keeping checkouts with identical names separate. Commands run from a linked worktree resolve to the same project as the main checkout. The daemon holds the project lock for its lifetime and allows one attached TUI. CLI mutations route through the daemon; listing and history remain available while detached. A second attached TUI reports that the project is busy.

`worktree.copy` copies regular files only, skips missing files, and rejects symlinks, traversal, Git metadata and existing destinations. Copied files have owner-only permissions. `worktree.setup` runs trusted shell commands from your config in each new worktree (`sh` on Unix, `cmd` on Windows). Review repository config before using it. If initial copying, setup or database persistence fails after worktree creation, Maestro retains the checkout and reports its path and branch. Inspect and recover it manually before retrying creation; failed initial provisioning is not listed as a saved task. Reopen provisioning retains the archived task and saves progress for retry.

### Continue a task on another machine

Publish a checkpoint with the task branch to carry its goal, notes, preferred
agent, archive status, and bounded conversation context through Git:

```sh
maestro checkpoint fix-login
# In the task checkout, review the checkpoint and code before publishing:
git add .maestro/.gitignore .maestro/tasks
git commit -m "chore: checkpoint task context"
git push -u origin HEAD
```

Commit your code changes as well. In the TUI, `prefix C` (or “Stop agent and save
portable checkpoint” in the palette) stops the agent, saves its final history,
and writes the checkpoint. Use `prefix r` to resume locally. The CLI checkpoint
command requires the TUI to be closed. Checkpointing never stages, commits, or
pushes files automatically. Once a task has a checkpoint, Maestro's push/PR
commands reject stale or uncommitted context; checkpoint and commit again after
changing notes or running another session.

On another machine, install Maestro and your preferred agent, authenticate the
agent, then clone the repository or run `git fetch origin` in an existing clone.
Run `maestro ls` to discover tasks and `maestro open fix-login` to continue.
Fetched task branches are sufficient: Maestro imports their committed metadata
and creates local worktrees when launching them. If the task branch is already
checked out, that checkout is reused, including the main checkout. Existing
checkouts are never reset or silently pulled; update a checkout with Git when
its checkpoint differs from the selected one. Discovery does not run worktree
setup scripts or copy private files; prepare dependencies and local
configuration as needed.

Checkpoints live in `.maestro/tasks/<uuid>/task.json` and `handoff.md` at the
root of the task branch's checkout. Only branches that carry their own task
manifest are discovered; merged copies on unrelated branches are ignored.
Fetching one task branch recovers that task; fetch all relevant branches to
recover all published tasks. Remote branches must remain available for recovery.

SQLite, locks, native agent sessions, credentials, and full raw transcripts stay
local. Continuation on a new machine uses a **fresh agent session with the saved
handoff**, not the old agent's native session. Uncommitted/unpushed work and
history after the last published checkpoint are not transferred. Review the
handoff before committing: conversation and terminal excerpts can contain
private information. The handoff uses the configured token budget and can omit
older context; goal and notes are also retained separately in the manifest.

Repeated discovery is idempotent. Local edits or conflicting checkpoints produce
an actionable error instead of overwriting context. Use
`maestro restore origin/fix-login --replace` to explicitly choose a fetched
branch's checkpoint. Maestro remembers that choice when branches diverge and
preserves local history and Git files. A local checkout with the same committed
checkpoint can continue on its own code; a different checkpoint requires Git
reconciliation before launch. `maestro checkpoint` remains available during
discovery conflicts so you can preserve local context first. After renaming a
task's branch with Git in its existing checkout, run
`maestro checkpoint fix-login --branch new-name` to
adopt the name and update its manifest. Maestro does not guess ownership of
inherited manifests.

Archive/reopen status travels only after a new checkpoint is committed and
pushed. To clean up a portable task, archive it, checkpoint the archived status,
commit and push using Git, then run `maestro archive fix-login --cleanup`.
Maestro refuses cleanup of unpublished context. The main checkout cannot be
removed by task cleanup. `maestro rm` suppresses automatic rediscovery of that
task in the current local database; explicit `maestro restore <ref>` can recover
it again. Removing a remote branch never deletes local task records.

Existing tasks become portable on their first checkpoint. Maestro migrates its
own legacy Git exclusion while retaining unrelated ignore rules. Files such as
legacy `.maestro/session-id` remain local. If your own `.gitignore` excludes all
of `.maestro/`, adjust that rule to permit `.maestro/tasks/` and `.maestro/.gitignore`.

### Context handoff and history

Use `prefix a` to choose an installed agent; the picker marks agents that previously
worked on the task. Switching away from an active or approval-waiting agent asks
before interruption. Maestro stops the old process, saves its final transcript,
and writes `.maestro/local/handoff.md` in the same worktree before launching the new
agent. Returning to an agent resumes that agent's own native session ID.

`maestro switch <task> -a <agent>` opens the focused TUI, restores other task tabs,
and performs the same handoff. It needs an interactive terminal. Only one TUI can attach to the daemon at a time, so use its switch dialog when a
TUI is already attached.

Handoffs include the goal, notes, agent timeline, explicit TODO mentions, recent
conversation and Git state. Set `[handoff] token_budget = 6000` to adjust the
budget. The deterministic estimator conservatively counts each UTF-8 byte as a
token; actual model token usage is usually lower. Older dialogue and tool output
are trimmed, with omission markers. Terminal snapshots retain their newest lines
and remain in the handoff when native history could not be fully imported.
When switching an existing conversation, Maestro waits for the current turn and asks
the outgoing agent to write a fresh handoff before stopping it. Approval prompts
remain interactive; press Ctrl+G to cancel the switch (which offers a force switch
if needed). If the outgoing agent cannot write a handoff (e.g. out of credits or
rate-limited), press `f` in the switch dialog or run `maestro switch <task> -a <agent> --force`
to stop it immediately and hand off using Maestro's saved history instead. Tasks with
no outgoing conversation use their saved task context. Failed launches retain the
handoff for retry, including when selecting another target agent.

Use `prefix n` to edit multiline task notes. Ctrl+S saves them and Escape cancels;
notes are kept in SQLite and included in subsequent handoffs. Outside the TUI,
`maestro notes <task>` prints them, `maestro notes <task> --set "text"` replaces
them, and `--file notes.md` or `--file -` reads replacement notes from a file or
stdin. `--set ""` clears notes. Notes accept up to 64 KiB of UTF-8 text. Reading
works while the TUI is open; updates use the project lock.

Switching validates that the selected new/resume template includes the full
handoff instruction in its rendered arguments before stopping the current agent.
If an agent cannot accept prompts on launch, configure `manual_prompt = true`.
Manual-prompt agents start without injected input; use `prefix H` to copy the
instruction, then paste it into their pane.

A pending handoff is stored in SQLite before launch. If writing the file or
starting the new process fails, retry with `prefix r`; the saved handoff is reused.
An early startup crash also retains it. Delivery is acknowledged by a new native
turn signal, a clean process exit, or an active pane surviving a two-second startup
window (only for generic agents without native turn adapters). Native adapters
retain pending context until a new turn signal or clean exit. If startup never
created the recorded native session, use `prefix R` to retry fresh with the saved
handoff. Merely creating a process no longer consumes pending context.
If the selected target has no discoverable resume identity, the switch dialog
asks before stopping the current agent and starting the target fresh with a
handoff. This also applies to `maestro switch`. Use `prefix R` to start the
current agent fresh. Use `prefix &` for worktree and branch cleanup.

`prefix h` opens history: Tab selects a session, Enter expands it, `t` reveals tool
details, arrows/j/k and page keys scroll, `r` refreshes, and Escape returns to the
pane. Terminal fallback snapshots are labeled `terminal`. `maestro history <task>
--json` returns `task`, `sessions`, `turns`, `events` and `handoffs`. Native records
are deduplicated across resumed launches. Persisted history remains available
from the main repository even after the worktree or agent's source logs disappear.
Terminal fallback capture preserves the alternate screen before teardown and
keeps older scrollback lines at their original width after a terminal resize.

Native parser coverage:

| Agent | History | Completion evidence |
|---|---|---|
| Codex | Rollout messages and tool records | Task start/complete and interruption events |
| agy | Transcript user/planner/tool steps | Completed textual planner response without tool calls; individual step `DONE` is insufficient |
| OpenCode | Exported messages and parts; read-only SQLite fallback | Completed final assistant response, excluding tool-call continuation steps |
| Other configured agents | Terminal fallback | Notifications and quiet timer |

Internal reasoning and system/developer instructions are not imported. JSONL
files are watched with periodic reconciliation; OpenCode exports are polled once
per second. If its CLI produces no usable JSON, Maestro reads the known native
SQLite schema in read-only mode, scoped to the task workspace and session. This
also supports session discovery when the local CLI listing fails. An unknown
schema still falls back to terminal history. The parsers are versioned with synthetic fixtures because native
formats are not stable public APIs.

### Verification

The test suite includes teatest/v2 screen coverage for every P4 view and existing dialog, persisted drag ordering, bounded diff loading, notification filtering, and real PTY processes, three-task restoration, a controlled Codex → agy → Codex handoff, pending-switch recovery, P1 database migration, duplicate-free transcript imports, native activity precedence, retained history after worktree deletion, and UI snapshots at 80×24 and 160×48. Regenerate snapshots with `go test ./internal/tui -update` and review the diff. A fake agent is available with `go build -o /tmp/maestro-fakeagent ./internal/testutil/fakeagent`; configure `new = ["new", "{{.SessionID}}"]`, `resume = ["resume", "{{.SessionID}}"]` and `generate_session_id = true` to try it without API credentials.

Linux terminal smoke tests and Windows/macOS cross-builds have been performed. Read-only parser checks also exercise existing local Codex/agy transcripts and OpenCode native history. Native Windows/macOS behavior and authenticated live cross-agent conversations remain manual checks. GitHub PR, CI, review, merge, cleanup, and reopen behavior is covered by fake-server and integration tests; a real authenticated GitHub run remains a manual acceptance check.

### Layout

| Path | Purpose |
|---|---|
| `cmd/maestro` | Binary entry point |
| `internal/cli` | Cobra command tree |
| `internal/version` | Build metadata (set via `-ldflags`) |
| `internal/{app,config,store,core,git,agent,term,tui}` | P1: MVP |
| `internal/handoff` | P2: context handoff between agents |
| `internal/forge` | GitHub PRs / GitLab MRs, CI, merges |
| `cmd/maestrod`, `internal/daemon` | Background runtime, local IPC, detach/attach |

## License

[MIT](LICENSE)

### Working in the current directory

Run `maestro -no-worktree` (or `maestro --no-worktree`) to open Maestro
in the current directory. Use the same flag on subsequent commands, for example
`maestro -no-worktree new "Review documentation"` or `maestro -no-worktree ls`.

Tasks can run concurrently and share the directory's files. Each task keeps
its own history and handoffs under `.maestro/local/`. Maestro can resume agents
with a known session ID. For agents whose session IDs are only discovered by
directory, Maestro starts a new session with saved handoff context on restart.

This mode works without a Git repository. Git and forge actions, portable
checkpoints, and worktree cleanup are unavailable. Archiving, reopening, and
deleting task records leave the directory's files in place.
