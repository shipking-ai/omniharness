<div align="center">

# OmniHarness

**The agent harness built for [OmniRoute](https://omniroute.ai).**
Route once, run anywhere — plan, build, research, or turn a swarm loose.

[![npm](https://img.shields.io/npm/v/omniharness-cli?color=2dd4bf&label=omniharness-cli&logo=npm)](https://www.npmjs.com/package/omniharness-cli)
[![Publish](https://github.com/shipking-ai/omniharness/actions/workflows/publish.yml/badge.svg)](https://github.com/shipking-ai/omniharness/actions/workflows/publish.yml)
[![node](https://img.shields.io/node/v/omniharness-cli?color=56b6ff&logo=node.js&logoColor=white)](https://nodejs.org)
[![Go](https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![license](https://img.shields.io/github/license/shipking-ai/omniharness?color=8b93a7)](LICENSE)

<br/>

<img src=".github/assets/omniharness-demo.svg" alt="OmniHarness Go terminal UI rendered from real TUI frames: the home screen mode dial cycling from build to research with Ctrl+E, a task running with the spinner and model footer, and the completed answer" width="720" style="max-width:100%"/>

</div>

---

## Why

If you use OmniRoute, generic coding agents feel slow against it — they were built for one provider and bolt routing on afterward. OmniHarness is the other way round: **OmniRoute is the execution layer, and everything above it is native to that model.** One `provider/model` intent goes out; routing, quota, failover, and provider translation stay where they belong. The harness stays fast on your gateway and still works if you point it somewhere else.

There are two programs on one version line. `omniharness-cli` on npm is a standalone TypeScript/Ink
terminal UI that talks to OmniRoute directly. The Go binary (`omniharness` from the release archives or
`go build ./cmd/omniharness`) carries the Go runtime and scriptable CLI, its own terminal UI
(`omniharness` in a terminal, `start` / `tui`), the browser view served by `omniharness serve`, and the
desktop window opened by `omniharness desktop`. The Go terminal UI, web view and desktop window share the
Go runtime, HTTP API and event stream — `internal/` has no idea a browser exists.

It reads the repository's own instructions. `AGENTS.md` goes into the prompt (or `CLAUDE.md` or
`GEMINI.md` when there is none), so a repo that documents how to build and test itself is not
rediscovered by trial.

## New in 2.0

- **A redesigned terminal.** The npm TUI has a centred home screen, a composer that carries its own
  settings, a receipt under every answer, and a framed approval dialog. The Go TUI has the 2.0 rounded
  banner, mode dial, full-width composer and status row. See [The terminal](#the-terminal).
- **Modes in both terminals.** plan · build · research · crazy cycle with `Ctrl+E` and work with
  `/mode <name>`. See [Modes](#modes) for what each mode does in each terminal.
- **One question per turn.** A turn that wants to write four files asks once, not four times. Every call
  still gets its own verdict, and denying one does not deny the rest.
- **Edits that cannot land in the wrong place.** `edit_file` refuses an `old_text` that matches more than
  once, instead of silently editing the first match and reporting success.
- **Long sessions keep what matters.** When the context fills, tool output is elided first, then whole
  turns, then the prompt, and it keeps the *newest* history (it used to drop it). The status line shows
  how full the window is.
- **`omniharness diagnose <session>`** reads a recorded run and reports repeated calls, a tool failing over
  and over, work declared done with nothing checking it, and risky calls that ran without approval.
  Deterministic, and no model is called.
- **Tighter guarantees.** With `shell_allowed = false`, evaluators no longer run scripts the model can write,
  and the file tools refuse to write inside `.git`. See [Safety](#safety).

## Install

There are two separate programs on the **2.0.0** version line: the npm terminal UI
(`omniharness-cli`) and the Go binary (runtime + scriptable CLI + Go terminal UI + web/desktop).
Install the one you want; both use the same OmniRoute gateway.

### npm terminal UI

Requires Node.js 20 or newer.

```bash
npm install -g omniharness-cli
```

```bash
omniharness            # launch the interactive npm TUI in the current directory
omniharness doctor     # check the gateway connection + auth, safely (read-only)
omniharness models     # list the routing catalog — combos · auto/* · providers
omniharness update     # self-update to the latest npm release
omniharness --version  # print the installed version (2.0.0 source line)
omniharness --help     # show all npm TUI commands
```

### Go binary

Download a release archive (linux, macOS or Windows; amd64 or arm64), or build from a checkout with
`go build ./cmd/omniharness`. The Go binary has the scriptable CLI, the Go terminal UI and the web/desktop
surfaces.

```bash
omniharness                # in a terminal: setup on first run, then open the Go TUI
omniharness setup          # first run: gateway, key, picker, one proving call, config
omniharness doctor         # check the gateway connection + auth, safely; writes nothing
omniharness doctor --fix   # show the fix plan, ask, then write only on a yes
omniharness usage          # what each OmniRoute connection has left
omniharness run "fix the failing test"   # headless, current directory
omniharness run "fix the test" --model free-stack  # one run, not saved
omniharness resume <id> --model auto/cheap         # resume with another route
omniharness stack          # list the model combos and show the one in use
omniharness start          # Go terminal UI (alias: tui)
omniharness serve          # loopback HTTP API + browser view
omniharness desktop        # the same view in its own window
omniharness arena          # race models on one prompt and vote the winner
omniharness models | sessions | stats | diagnose <session>
```

`omniharness setup` proves the chosen model with one cheap call before it
writes the config. `doctor` only reads; `doctor --fix` prints every change it
would make and asks first. `usage` reads OmniRoute's own usage endpoint and
never invents a spend figure.

`omniharness run` and `omniharness resume` take `--model <id>` to route one run
through a model or bare account combo (for example `free-stack`) without
changing the saved config. The Go TUI opens the same picker with `Ctrl+O`; it
shows the real selectable id and saves the choice.

Point either program at your gateway (defaults shown):

```bash
export OMNIROUTE_URL=http://127.0.0.1:20128
export OMNIROUTE_API_KEY=sk-…          # Authorization: Bearer, in memory only — never written to disk
export OMNIROUTE_MGMT_TOKEN=sk-…       # optional: OmniRoute MCP tools (npm TUI)
```

The Go runtime discovers local MCP servers configured under `[[mcp.servers]]` (stdio JSON-RPC). If the key is unset, the TUI asks for it on launch and holds it in memory only. It is redacted from every surface — logs, sessions, telemetry.

## Modes

Both terminal UIs have the same four working modes: **plan · build · research · crazy**. The default is
**build**. Cycle with **`Ctrl+E`**, or type `/mode <name>` (`/mode` alone reports the current mode).
The mode changes the system frame and what the runtime will let the agent touch.

### npm terminal UI

The npm TUI shows the mode in its home mode dial (under the composer), in the composer's settings row,
and in the receipt under each answer. **`Shift+Tab`** also cycles a permission mode independent of the
working mode: **manual** (ask before writes & commands), **accept edits** (auto-approve edits; commands
still ask), **bypass** (auto-approve everything).

| Mode | What it does in the npm TUI | Tools | Approvals |
|------|-----------------------------|-------|-----------|
| **plan** | Investigate, name risks, produce a concrete plan | read-only | — |
| **build** | Implement with minimal changes; read → change → verify discipline | full | prompts on writes & commands |
| **research** | Answer with evidence from the workspace | read-only | — |
| **crazy** | Fully autonomous. Auto-approves every call, keeps its own todo queue, and once a plan has ≥ 2 independent steps fans them out across parallel worker agents | full | auto |

In the npm TUI, crazy mode always runs as bypass whatever `Shift+Tab` is set to.

### Go terminal UI

In the Go TUI (the installed `omniharness` binary, also opened by `start` / `tui`), **`Ctrl+E` cycles
plan → build → research → crazy** and **`/mode <name>`** sets one directly. The mode is always visible in
three places: the **mode dial under the home banner** (`mode  plan  ▸ build  research  crazy   Ctrl+E`,
with the active mode in its colour and a one-line description), the **bottom hint row** (`mode build  ·
Ctrl+E`), and the **composer prompt colour** (plan blue, build green, research amber, crazy red). `?`
opens the shortcut list and `/help` lists the slash commands.

| Mode | What it does in the Go TUI | Tools | Approvals |
|------|----------------------------|-------|-----------|
| **plan** | Produce a concrete plan with risks and steps; the run is treated as read-only | read-only tools only (no writes, shell or git mutations) | policy gate as configured |
| **build** | Implement with minimal changes, inspect/verify/repair | full role tool set | policy gate as configured |
| **research** | Answer with evidence from the workspace; read-only | read-only tools only | policy gate as configured |
| **crazy** | Work autonomously until the task is done; verify your own work | full role tool set | policy gate as configured |

Plan and research skip build/test verification because they deliberately do not change the tree. In the Go
TUI all modes keep the policy gate and approvals: **no mode auto-approves calls**. `--yes` is the explicit
global flag for auto-approval; it is not a mode.

## The terminal

### npm terminal UI

You have a task. The interface is built around that, and around nothing else:
the default screen is the task, the answer, the work in flight, and the
composer. Everything the harness knows beyond that is one keystroke away
instead of permanently on screen.

- **One default view, four lenses.** `Ctrl+L` cycles **run → agents → plan →
  route → sessions**; `Esc` returns to the run. A lens replaces the live region
  and leaves the composer where it is, so switching never costs you your place.
- **`Ctrl+K` is the command palette** — every command, mode, permission, engine
  and view in one searchable list. Nothing here is reachable only by a shortcut
  you had to be told about; the same commands work typed as `/route`, `/save`,
  `/mode build`.
- **Native scrollback is the history.** Settled turns are written straight into
  your terminal's own buffer, so they are still there after you quit — a real
  audit trail, no parallel log to maintain.
- **Tear-free streaming** via synchronized output (DECSET 2026), probed at
  startup alongside the kitty keyboard protocol.
- **The status line is an instrument, not a sentence.** What the harness is
  doing right now leads, alone, on the left — it is the only thing on that row
  anybody reads while a turn is in flight. Against the far edge, quietly: the
  workspace, the provider that answered once one has, and how full the context
  window is. Provider, model, route profile, failover chain, measured latency,
  tokens and spend live in the **route** lens. A figure the gateway did not
  report is absent, never a zero.
- **Tool calls read as what they did** — `$ go test ./...`, `read
  gateway/fallback.go` — one row each, in the order the work happened, with the
  outcome in the marker. A failure prints its output straight away; a success
  keeps it until `Ctrl+T` asks, which prints it below rather than reflowing
  what you have already read. Diffs render as diffs.
- **Approvals are unmissable**: a framed dialog above the composer — the one
  bordered thing on the screen — naming the tool, the workspace it will run in
  and the exact call. `y` once · `n` deny · `a` always · a digit picks a trust
  scope (exact command → base command → whole tool). A window too short for the
  frame gets the same dialog without it, rather than a redraw that tears.
- **Parallel work is legible.** The run view keeps a three-row digest of the
  swarm; the **agents** lens lists every worker, its state, its latest note and
  the calls it has made.
- **Three widths, three designs.** Narrow drops secondary metadata rather than
  truncating it; wide adds a plan/agents rail rather than longer lines, set
  against the edge of a bounded frame — past the point where more columns buy
  more information, the extra width becomes margin instead of stretch.
- **A home screen that is a screen.** An untouched session opens on the
  wordmark, the composer, the mode dial and one tip, set as a single group in the
  middle of the window, the way OpenCode and Kilo open. The mode in force
  carries the composer's own mark, so the dial and the surface read as one
  device. At the first task the masthead is printed into scrollback and the
  composer drops to the floor, where it stays. A short window gives up the tip,
  then the description, then the wordmark, before it would ever overflow.
- **It talks like a tool.** No greeting, no sign-off, no capability list, no
  emoji. The voice rules lead the system frame in every mode — ahead of the work
  discipline, because buried behind it they were the first thing dropped — and
  carry a worked counter-example of the chat-product answer they exist to
  prevent. Say "hi" and you get the state of the workspace, not a welcome.
- **The plain set is actually plain.** On a terminal that cannot draw box
  characters — `OMNIHARNESS_ASCII=1`, or a non-UTF-8 locale — every glyph, meter,
  caret, ellipsis, arrow and dash falls back to ASCII. A test drives eight
  screens in that mode and fails on any byte above 127, because a fallback that
  leaks one Unicode character is not a fallback: it is `â€"` on a CP1252
  console.
- **The composer is a surface.** A filled block with a spine down its left
  edge in the mode's colour, not a box and not a rule, and it grows with a
  multi-line draft. Its last row is the settings the next task will run with —
  mode · engine on the left, `approvals manual` / `accept edits` / `bypass` on
  the right in the colour of the risk — because those belong to what you are
  about to type, not to the status line.
- **Your task owns its turn.** The prompt you typed is set on a band across the
  window, so scrolling back through a long session you look for the bands and
  not for a caret among the tool rows.
- **Every answer ends with a receipt.** `▣ build · auto/best-coding · via
  anthropic · 12s` — the mode, the engine, the provider when that is news, and
  the time when it is worth saying. Only what was measured; nothing is filled in.
- **Code wraps like an editor wraps.** A long line in a code block breaks at a
  space or after punctuation and hangs its continuation past the line's own
  indent, instead of being cut mid-token.
- **Input stays live** during a run: what you type is queued and sent the moment
  it ends.
- `Ctrl+Y` copies the last reply over OSC 52 (works through SSH); a bell + OSC 9
  notification fire when a long run finishes unfocused.

<details>
<summary><b>Keys & slash commands</b></summary>

| Key | Action |
|-----|--------|
| `Ctrl+K` | command palette — everything, searchable |
| `Ctrl+L` | cycle views (run · agents · plan · route · sessions) |
| `Ctrl+O` | engine picker (combos + `auto/*`) |
| `Ctrl+E` | cycle mode |
| `Shift+Tab` | cycle permissions |
| `Ctrl+T` | print the output of the newest call that has not shown it yet |
| `Ctrl+Y` | copy the last reply to the clipboard |
| `Ctrl+J` | newline (`Shift+Enter` on kitty terminals) |
| `Ctrl+C` | cancel the run, or quit when idle |
| `Esc` | close an overlay, or return to the run view |

`/run` · `/agents` · `/plan` · `/route` · `/sessions` · `/model` · `/mode <name>` ·
`/perms <name>` · `/clear` · `/save <name>` · `/forget <name>` · `/resume <name>` ·
`/attach <files>` · `/find <text>` · `/copy` · `/cancel` · `/skills` · `/help` ·
`/quit`

Set `OMNIHARNESS_ASCII=1` for a plain-ASCII marker set, or `NO_COLOR` /
`OMNIHARNESS_THEME=light` for the colour variants.

</details>

### Go terminal UI

The Go binary opens a single-screen Bubble Tea cockpit in the terminal (bare
`omniharness` when a config exists, or `omniharness start` / `tui`). It keeps the
2.0 look: a rounded full-width banner with the wordmark and tips, the mode dial
under it, a full-width composer between two rules, a right-aligned status row
with the model, route, measured cost, quota headroom and masked key, and a dim
hint row underneath.

- **`Ctrl+E`** cycles the working mode (plan · build · research · crazy) and
  **`/mode <name>`** sets it. The active mode shows on the home mode dial, in the
  hint row, and in the composer prompt colour.
- **`Ctrl+O`** expands collapsed tool output when there is any, otherwise opens
  the model picker (local presets, account combos, gateway catalog; saves the
  choice).
- **`Ctrl+A`** opens saved sessions; **`Ctrl+K`** sets the OmniRoute API key;
  **`Ctrl+T`** shows what this run can do (capabilities); **`?`** opens the
  keyboard shortcuts; **`c` / `Ctrl+C`** cancels a running task (or quits when
  idle).
- Slash commands: `/help` · `/model [id]` · `/mode [plan|build|research|crazy]` ·
  `/sessions` · `/usage` · `/clear` · `/settings` · `/status` · `/key` ·
  `/endpoint` · `/quit`. The endpoint moved from `Ctrl+E` to `/endpoint` so
  `Ctrl+E` is the mode key in both terminal UIs.
- A running turn shows one spinner row (`✻ Pondering… (esc to interrupt · 12s)`),
  tool calls as `● Read(path)` with output below, and when finished a summary
  row (`✻ Pondered for 12s · auto/best-coding · 18.4k in · 742 out`) under the
  answer. The status row carries the model and the route the gateway named.

Keys differ between the two terminal UIs: the npm TUI has `Ctrl+K` palette,
`Ctrl+L` lenses and `Shift+Tab` permissions; the Go TUI has the keys above and
no permission-mode axis (approvals follow the policy gate).

## Model arena

`omniharness arena` starts the local server and opens a browser page where one prompt is raced across
several models at the same time through OmniRoute. The answers stream live into columns side by side
(stacked on a narrow screen), each with the model name, first-token time, total time and speed where
measured. Markdown and code blocks are rendered in every column.

```bash
omniharness arena                      # start the arena and open it in a browser
omniharness arena --port 20141         # another loopback port
omniharness arena --no-open            # print the URL only
```

The gateway address, API key and default models come from the same configuration as every other
command (`OMNIROUTE_URL`, `OMNIROUTE_API_KEY`, and `[arena]` in `~/.omniharness.toml`). The page also
lists the live model catalog from the gateway so you can pick other models for a race.

- **Real failure handling.** A model that errors, refuses, times out or is unavailable shows its error in
  its own column and does not stop the others. `stop` cancels every in-flight answer cleanly.
- **Vote and record.** Vote one answer the winner, or call a draw. Votes and per-model records (wins,
  losses, draws, average speed and first-token time over measured answers) are saved to
  `arena.json` in the harness data directory, next to the session database.
- **History.** Past runs and their votes are listed on the page and can be reopened.
- **No invented numbers.** A figure the gateway did not measure is left out, not shown as zero.

Arena runs use `POST /v1/arena/runs`, stream from `GET /v1/arena/runs/{id}/events` (SSE, resumable with
`?since=` or `Last-Event-ID`), and are cancelled with `POST /v1/arena/runs/{id}/cancel`.

## The web view and the desktop window

`omniharness serve` starts a loopback HTTP API and serves a browser view from the same port. Everything it
needs is compiled into the binary — no bundler, no CDN, no webfont — so it draws itself on a machine with no
network, the same promise the TUI makes.

```bash
omniharness serve --port 20140     # http://127.0.0.1:20140/
omniharness desktop                # the same server, opened in its own window
```

`desktop` is not the web view with the tab strip removed. It opens `/desktop`, a surface shaped for a window:

| | |
|---|---|
| **Timeline** | the run on a time axis, built by pairing each opener event with its closer. It answers what a scrollback cannot: where the minutes went, and what ran at the same time as what. |
| **Route** | the same steps as a graph of what actually ran — models, tools and agents as nodes, calls as edges. A node glows while it works and a packet crosses an edge for as long as the call is in flight. |
| **Details** | the whole payload behind any row: the model that answered, tokens, estimated cost, latency. |
| **Sessions** | click one to replay it. Past runs are read back from the store, timeline and all. |
| **Palette** | <kbd>ctrl</kbd>+<kbd>k</kbd> over commands and sessions; `y`/`n` answers a pending approval. |

The window is backed by a Chromium-family browser already on the machine, running app mode against a profile of
its own, so it neither inherits your cookies nor disturbs a browser you already have open. There is no bundled
runtime: Electron would add roughly 150MB to a binary whose whole point is being one file.

Panes are resizable and their sizes persist. A run started anywhere — this window, the Go TUI, the CLI, a
`curl` against the API — shows up in all of them, because they all read the same Go event stream.

### The HTTP API

Every route is bound to loopback and guarded against DNS rebinding: the `Host` header must be a loopback host,
and any `Origin` must be a loopback origin.

| Endpoint | Method | Purpose |
|---|---|---|
| `/health` | GET | version, gateway reachability, auth state |
| `/v1/tasks` | POST | run a task; returns when it finishes |
| `/v1/tasks/{id}/cancel` | POST | cancel one running task by id |
| `/v1/events` | GET | the live event stream (SSE); `?session=` and `?types=` filter it |
| `/v1/event-types` | GET | every event type the runtime can publish |
| `/v1/approvals` | GET | approvals waiting on a decision |
| `/v1/approvals/{id}` | POST | answer one, with `{"granted":true\|false}` |
| `/v1/sessions` | GET | recent sessions |
| `/v1/sessions/{id}` | GET | one session, its tasks and its metrics |
| `/v1/sessions/{id}/events` | GET | that session's stored events, for replay |
| `/v1/arena/models` | GET | the gateway model catalog and configured arena defaults |
| `/v1/arena/runs` | GET, POST | list saved arena runs, or start a race `{prompt, models?}` |
| `/v1/arena/runs/{id}` | GET | one arena run snapshot |
| `/v1/arena/runs/{id}/events` | GET | that run's live SSE stream (`?since=`/`Last-Event-ID`) |
| `/v1/arena/runs/{id}/cancel` | POST | stop a running race |
| `/v1/arena/runs/{id}/vote` | POST | record the winner `{winner}` or `"draw"` |
| `/v1/arena/stats` | GET | per-model wins, losses, draws and measured averages |

`POST /v1/tasks` runs the whole task and answers once, so a client watching a five-minute run needs
`/v1/events` to see anything in between. The SSE `id` field carries the bus publish counter: a gap means the
server dropped events for a client that fell behind, and the session can be re-read to resynchronise.
Delivery is lossy on purpose — a subscriber that blocked the bus would stall the run itself.

Named SSE events only reach listeners that registered for them, which is why `/v1/event-types` exists. A
client that guesses the vocabulary silently misses whole categories of event *and* misreads their sequence
numbers as dropped data.

## Safety

The short version of [`SECURITY.md`](SECURITY.md), which is the one to read before relying on any of it.

- **The policy gate decides every tool call.** A risk class set to `ask` does not run until you answer, and
  a whole turn is decided before any of it runs, so you are asked once per turn. A short or failed answer
  denies everything.
- **`shell_allowed = false` means no shell**, including by way of another tool or an evaluator running a
  script the model could have written.
- **The file tools stay in the workspace and out of `.git`**, where a hook or config entry would be a way
  to run code later.
- **Hooks can refuse, never permit.** Code on the tool path (a Go API, `internal/hook`) can stop a call
  before policy sees it; nothing can wave one through past policy.
- **Credentials stay put.** No subprocess inherits `OMNIROUTE_API_KEY`, `OMNIROUTE_MGMT_TOKEN`,
  `OMNIHARNESS_API_KEY` or `ROUTER_API_KEY`, and a key typed into the TUI is held in memory only.

**There is no operating-system sandbox.** OmniHarness assumes a trusted workspace: what it spawns runs as
you. For a repository you do not trust, run it in a container or VM.

## Architecture

The Go binary has one core with four client surfaces: the Go terminal UI, the scriptable CLI, the web view and the desktop window. `internal/gateway` is the **only** place that talks to OmniRoute in the Go program — swap it for a direct provider or an in-process stub and the whole Go suite runs offline. The npm TUI is a separate TypeScript program on the same version line with its own engine, talking directly to the OmniRoute gateway.

```
  Go TUI (Bubble Tea)   CLI (Go, cobra)   web view   desktop window
                    \                 /
             ┌───────────────────────────────┐
             │          core runtime         │   wiring · lifecycle · typed event spine
             └───────────────┬───────────────┘
        task analyzer → strategy → orchestrator → agents
             │          │            │          │
          budget     policy      tools + MCP   evaluate → repair
                                     │
                          model selection (capability-based)
                                     │
                          gateway.Client  ──►  OmniRoute   ← the only boundary

  npm TUI (Ink/React, separate program) ─────────►  OmniRoute
```

The Go side (`internal/**`) carries the orchestration engine, the Go terminal UI (`internal/tui`) and a scriptable CLI. The commands are in [Install](#install); `stack` lists combos and the current one, and `stack set <combo>` saves a new one. `run`/`resume` accept `--model`, `doctor` accepts `--fix`, and `start`/`tui` open the Go terminal UI.

Prebuilt binaries ship with every [release](https://github.com/shipking-ai/omniharness/releases) — linux, macOS and Windows, amd64 and arm64. Download the archive for your platform, or build from a checkout with `go build ./cmd/omniharness`.

Each release carries a `SHA256SUMS` file:

```bash
sha256sum -c SHA256SUMS --ignore-missing
```

Note these are two different programs on a shared version line: `omniharness-cli` on npm is the standalone TypeScript terminal UI, and the release archives are the Go binary (runtime, Go terminal UI, scriptable CLI, web view and desktop window).

Full write-up: [`docs/architecture.md`](docs/architecture.md).

## Development

```bash
# TypeScript CLI (npm terminal UI)
cd npm && npm install && npm test && npm run build

# Go core
gofmt -l ./cmd ./internal && go vet ./... && go test ./...
bash scripts/check-versions.sh           # Go, npm and docs agree on the version

# Demo SVG: render the real Go TUI frames, then verify the SVG text matches
UPDATE_TUI_DEMO=1 go test ./internal/tui -run TestWriteDemoSVG -count=1
python3 scripts/record-tui-demo.py       # wrapper for the command above
go test ./internal/tui -run TestDemoSVGMatchesTUI -count=1
```

Every pull request runs [`ci.yml`](.github/workflows/ci.yml) — gofmt, `go vet`, the Go suite on Linux, macOS and Windows, and the TypeScript suite + build — and all four checks (`go`, `npm`, `platforms (macos-latest)`, `platforms (windows-latest)`) are required to merge. That is where the Go side is gated. A push to `main` that changes shipped code then runs [`publish.yml`](.github/workflows/publish.yml), which re-runs the TypeScript suite, publishes `omniharness-cli` via npm **trusted publishing (OIDC)** — no token is stored, provenance is attached automatically — then cross-compiles the Go CLI for all six targets and attaches them to a tagged GitHub release with notes generated from that release's commits.

A version number is something people depend on, so documentation, the landing page, tests and workflow edits do not cut one; a commit touching both docs and code still does. Each release bumps the patch from the version on npm. To start a new line — 2.0.0 was cut this way — set the version in `npm/package.json`: a version there newer than the published one is released as written. To release anyway — a corrected README inside the npm tarball, or a release that failed partway — run the workflow by hand from the Actions tab.

The Go suite is hermetic: tests pin an explicit workspace, so results never depend on whether your checkout has uncommitted changes. Point a run at a different tree with `--workspace` or `OMNIHARNESS_WORKSPACE`.

## License

[MIT](LICENSE)
