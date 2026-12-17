# Configure a custom agent

Maestro launches interactive CLIs configured under `[agents.<name>]`. Install
and authenticate the agent first, then run `maestro doctor` to check executable
discovery.

## Manage the global catalog

Run `maestro config path --agents` to find `agents.toml` in your global
configuration directory. Run `maestro config agents --defaults` to print an
editable copy of the shipped catalog. When present, `agents.toml` supplies the
base agent list. Set `default_agent` to a name in the resulting list if you
omit `codex`. When the file is absent, Maestro starts with the shipped list.

Global `config.toml` and then the repository's `.maestro.toml` can add agents
or override fields in the base list. For an additive change that keeps the
shipped list, add an agent table to one of those files and leave
`agents.toml` absent. Run `maestro config` to see the effective settings.
Restart Maestro, including any running daemon, after editing the catalog.

## Reuse a shipped preset

```toml
default_agent = "work-codex"

[agents.work-codex]
preset = "codex"
cmd = "/path/to/codex-wrapper"

[agents.personal-codex]
preset = "codex"
```

This catalog defines two agent names with separate Maestro session histories.
Both inherit Codex's launch arguments, session discovery, native transcript
import, and prompt detection. Explicit fields override the inherited values.
For example, `input_hints = []` disables the preset's prompt detection. A
shipped preset can be referenced even when its name is absent from the catalog.
An agent configured without a preset uses the generic integration.

## Commands and arguments

This example assumes your CLI supports the illustrated flags; replace them with
its actual interactive new/resume commands:

```toml
[agents.my-agent]
cmd = ["my-agent", "--profile", "work"]
new = ["--session-id", "{{.SessionID}}", "{{.Prompt}}"]
resume = ["--resume", "{{.SessionID}}", "{{.Prompt}}"]
generate_session_id = true
input_hints = ["Approve?", "Allow command?"]
```

Start with `maestro new "Fix login" -a my-agent`, then open `maestro`. The agent
runs in that task's worktree. The first `cmd` entry is the executable name or
path. The remaining entries are literal arguments placed before the rendered
`new` or `resume` arguments. For example, `cmd = ["opencode", "mini"]` launches
`opencode mini` when there are no additional launch arguments. A single string
such as `cmd = "my-agent"` also works for an executable name or path.

Each array entry is passed as one argument, including entries with spaces.
Empty rendered template arguments are omitted. Maestro launches the process
directly without a shell. Session creation, native session discovery, and
transcript export use the executable alone with their own arguments.

Templates receive `.Dir` (worktree), `.SessionID`, `.Prompt`, `.Env`, and
`.NewSession`. The child also receives `MAESTRO_TASK` and `MAESTRO_SESSION_ID`.
For an optional flag and value, use separate arguments:

```toml
new = ["{{if .Prompt}}--prompt{{end}}", "{{.Prompt}}"]
```

## Choose a session identity strategy

A resumable agent needs one of these mechanisms:

| Setting | Use when |
|---|---|
| `generate_session_id = true` | The CLI accepts a Maestro-generated UUID for a new session. |
| `session_file = ".maestro/session-id"` | The CLI or a wrapper writes its native session ID into a worktree-relative file. |
| `session_create = ["create-chat"]` | A separate command allocates a session and writes one ID to stdout. |
| `preset` with native session discovery | The chosen preset knows how to discover the CLI's native identity. |

`session_create` is literal argv passed to `cmd` before the first launch. It
requires `resume` and cannot be combined with either other identity setting.
Generated IDs also require `resume`. Use a safe relative `session_file` path and
ensure it belongs to the current task's launch. On resume, Maestro passes the
saved native ID and does not replay the original prompt.

For a stateless agent, omit `resume` and identity settings. Restarting starts a
new process. For a resumable agent with missing identity, Maestro asks for an
explicit fresh start (`prefix R`) rather than silently abandoning its session.

## Handoffs and manual prompts

Switching agents writes `.maestro/local/handoff.md` with the goal, notes, conversation,
and Git state. Both `new` and `resume` templates should pass `{{.Prompt}}` so
Maestro can deliver the handoff instruction. It validates the rendered arguments
before stopping the current agent.

If a CLI cannot accept a prompt while remaining interactive, set:

```toml
manual_prompt = true
```

Leave the initial prompt blank. Use `prefix H` to copy the handoff instruction
and paste it into the agent pane. Maestro never injects simulated keystrokes to
bypass this requirement. Pending handoffs survive startup failures.

## History and activity limits

Generic agents use saved terminal history and the quiet timer. Terminal
notifications can also mark a turn complete, while `input_hints` recognize approval/question text.
These signals are heuristics: a quiet tool can still be running. Codex, agy, and
OpenCode have native adapters with stronger turn signals and structured history.

Codex also recognizes approval and question dialogs from the current visible
screen, including wrapped headings, plus approval/question terminal notifications.
Its NeedsInput status persists while you navigate, type or paste into a dialog.
When only an approval notification is visible, default printable approval
shortcuts are treated as decisions; question text remains editing. Codex's
custom keybindings still rely on screen disappearance or native completion.
The status returns to Working after the dialog closes, or Done when the native
turn completes or is interrupted. This screen recognition is still a heuristic
and depends on the installed agent's UI wording. Setting `input_hints` replaces
Codex's built-in prompt recognition; `input_hints = []` disables it. Generic
output hints cannot distinguish every menu interaction from an answer.

Use `[activity] idle_after = "2s"` to configure the quiet period. Desktop alerts
for background tasks are controlled by `notify_on = ["done", "needs_input"]`;
set `notify_on = []` to disable desktop delivery.

## Troubleshooting

- **Executable not found:** run `maestro doctor`; check `cmd` and your PATH.
- **Unknown flags/noninteractive exit:** adjust templates to your installed CLI's
  interactive mode. Test the command directly in a terminal.
- **Cannot deliver the prompt:** include `{{.Prompt}}` in the selected template,
  or use `manual_prompt` when the CLI cannot accept it interactively.
- **Session cannot resume:** check the identity source and `resume` template.
  Use `prefix R` only when you intend a fresh session.
- **Premature Done:** adjust the quiet timer; generic activity is heuristic.
