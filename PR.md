# fix(tui): restore Go TUI modes, update docs, render real demo SVG

Branch: `fix/restore-go-tui-modes` → `main` (base `773b730`) · PR
[shipking-ai/omniharness#137](https://github.com/shipking-ai/omniharness/pull/137)

## What happened to the modes

The installed `C:\Users\wegot\bin\omniharness.exe` is the **Go binary** and opens the Go terminal UI
(`internal/tui`). That Go TUI never had working modes. The 2.0 merge did not drop them; they only ever
existed in the standalone npm terminal UI (`npm/src/tui`, `omniharness-cli`). The README described the
npm TUI's `Ctrl+E` mode dial as if every terminal had it, so the missing modes looked like a regression.

In the Go TUI, `Ctrl+E` was bound to the endpoint URL input instead of a mode, and `task.Spec` had no
mode field, so the runtime never received a mode from the TUI at all. There is no mode code in the Go
TUI before `773b730`: this is a restoration of the feature in the Go TUI, not a revert of deleted code.

## What changed

- **Modes in the Go runtime.** New `internal/task/mode.go` defines `plan`, `build`, `research`, `crazy`
  (default `build`). `task.Spec.Mode` and `runtime.RunOptions.Mode` carry the mode into a run.
- **Mode behaviour.** `internal/agent/mode.go` supplies a mode-specific system-frame prompt. In `plan` and
  `research`, only tools that explicitly declare `EffectReadOnly` are offered, and `planTurn` refuses any
  other tool with a clear error. `internal/orchestrator` clears `Profile.ModifiesFiles` for read-only modes
  and skips build/test verification because those modes change nothing.
- **Modes in the Go TUI.** `Ctrl+E` cycles `plan → build → research → crazy`; `/mode <name>` sets one
  directly and `/mode` alone reports the current mode. The home screen has a mode dial under the banner
  (`mode  plan  ▸ build  research  crazy   Ctrl+E`) with a one-line description; the bottom hint row shows
  `mode build · Ctrl+E`; the composer `❯` prompt is coloured by mode; `?` help lists the mode key. Endpoint
  editing moved from `Ctrl+E` to `/endpoint` only, so `Ctrl+E` is the mode key in both terminal UIs.
- **Approvals stay policy-gated in the Go TUI.** No Go mode auto-approves calls (unlike the npm TUI's
  crazy mode, which keeps its existing bypass + fan-out behaviour). `--yes` remains the explicit global
  auto-approve flag. Plan/research narrow tools only; they never widen approval.
- **CLI help corrected.** `start` / `tui` no longer call the Go TUI "legacy" or tell users the npm package
  is the only terminal UI; they describe the Go TUI and its mode keys.
- **Modes in the npm TUI are unchanged** (`Ctrl+E` modes, `Shift+Tab` permissions, crazy fan-out).

## Docs updated to the final merged state

- `README.md` — separates the two programs on the 2.0.0 version line: npm terminal UI commands (including
  `update`) vs Go binary commands (`setup`, `doctor --fix`, `usage`, `run --model`, `resume --model`,
  `stack`, `start`/`tui`, `serve`, `desktop`, `models`, `sessions`, `stats`, `diagnose`). Adds mode tables
  for both terminal UIs, Go TUI keys/display locations, `Ctrl+O` model picker, `--model`, MCP config,
  tests, version 2.0.0, real-demo regeneration command and updated alt text.
- `npm/README.md` — states 2.0.0, the standalone TypeScript engine, accurate npm commands, the Go
  binary's separate CLI, npm mode/permission behaviour and test/version facts.
- `docs/architecture.md` — two terminal UIs (Go Bubble Tea + standalone npm Ink/React), package layout
  with `npm/` and mode files, mode handling in the Go runtime, accurate front-end surfaces, `Ctrl+O`
  picker (not the stale `p` picker).
- `docs/ux-states.md` — key table split npm TUI vs Go TUI, Go palette and mode colour roles, approvals
  table split by TUI, read-only modes, npm-only end-of-run block, npm doctor vs Go `doctor --fix`.
- `docs/landing-brief.md` — real 4-frame Go TUI demo and generator/verification commands; proof points
  split honestly between npm TUI (permissions, crazy fan-out) and Go TUI (read-only plan/research, policy
  approvals, mode dial).
- `landing/index.html` — new demo alt text and 800×605 dimensions (height 545 at width 720), fallback
  badge v2.0.0, modes/permission copy split by TUI, accurate architecture copy/tree (`mastraEngine.ts` is
  the npm engine, not a Go-runtime adapter; npm TUI is not a client of the Go HTTP API).
- `HANDOFF.md` — rewritten for the final merged state with the modes issue/fix, current release state,
  test counts, preserved design decisions, verification tools and open backlog.

## Demo SVG

- Paths: `.github/assets/omniharness-demo.svg` (used by README) and `landing/assets/demo.svg` (used by the
  landing hero). Byte-identical.
- How made: **not drawn and not mocked.** `internal/tui/demo_test.go` constructs a real TUI model at a
  fixed 100×30 terminal with truecolor (`lipgloss.SetColorProfile(termenv.TrueColor)`), drives real key
  and event handlers, and captures `Model.View()` for four animated frames:
  1. `home-build` — home screen with real banner, mode dial on build, status row and hint row;
  2. `home-research` — after a real `Ctrl+E`;
  3. `working` — spinner `✻ Pondering… (esc to interrupt · 0s)` and a `Read(internal/gateway/fallback.go)`
     tool row;
  4. `completed` — the answer, `✻ Pondered for 12s · auto/best-coding · 18.4k in · 742 out` summary,
     and status row.
  The renderer converts each ANSI-styled frame into terminal-window SVG text rows with inline fills and
  SMIL frame switching.
- Verification: `go test ./internal/tui -run TestDemoSVGMatchesTUI -count=1` parses the SVG text rows and
  asserts every row equals the plain-text `Model.View()` output for that frame. It passes.
- Regenerate: `python3 scripts/record-tui-demo.py` (wrapper) or
  `UPDATE_TUI_DEMO=1 go test ./internal/tui -run TestWriteDemoSVG -count=1`.
- Visual check: rendered `landing/assets/demo.svg` in headless Chrome at 800×605 and inspected the
  resulting PNG (home-build frame shows the real banner, mode dial, `❯ describe a task…` composer,
  `mode build · Ctrl+E` hint and masked key status).

## Tests and gate

Local gate on the branch, all green:

- `gofmt -l ./cmd ./internal` — no output (exit 0)
- `go vet ./...` — exit 0
- `go test ./... -count=1` — exit 0; 35 packages (32 with tests), 842 top-level Go test functions,
  including `TestDemoSVGMatchesTUI`; new tests in `internal/tui/mode_test.go`, `internal/agent/mode_test.go`
  and `internal/orchestrator/mode_test.go` cover cycling, `/mode`, dial/help, mode prompts, read-only tool
  reach, write refusal in plan mode, and skipping verification in read-only modes.
- `bash scripts/check-versions.sh` — go, npm and docs all say 2.0.0
- `cd npm && npm run typecheck` — exit 0
- `cd npm && npm test` — 488 tests, 488 pass, 0 fail (Node v24.18.0, `NODE_OPTIONS` unset)

Required CI checks on PR #137: `go`, `npm`, `platforms (macos-latest)`, `platforms (windows-latest)`.
Main is protected with strict up-to-date checks; merge only through the PR after all four pass.

## Commits

- `4bab224` `feat(tui): restore working modes in the Go terminal UI`
- `24eb854` `feat(tui): render demo SVG from real Go TUI frames`
- `67b878f` `docs: document both terminal UIs, modes and final 2.0.0 state`
- final commit on the branch: `docs: update handoff and PR record for final state`
