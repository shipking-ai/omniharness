# Handoff

Live state of OmniHarness. Read this top to bottom and you have everything; nothing here depends on a
previous session's memory.

| | |
|---|---|
| **Branch** | `main` — this follow-up was merged via PR [#137](https://github.com/shipking-ai/omniharness/pull/137) from `fix/restore-go-tui-modes` (base `773b730`) |
| **Base before this follow-up** | `main` @ `773b730fed6baa26f63a38eee06a948cbe13a94e` |
| **Head** | see `git log -1`; this file is committed with every change |
| **Unmerged commits** | 0 |
| **Open PR** | none |
| **Published** | this follow-up's merge published GitHub release `v2.0.7` (all six Go binaries + `SHA256SUMS`) and `omniharness-cli@2.0.7` from [Publish run 49624765294](https://github.com/shipking-ai/omniharness/actions/runs/49624765294) (job succeeded; npm registry propagation can lag a few minutes). Previous release was `v2.0.6` / npm `2.0.6`. |
| **Installed binary** | `C:\Users\wegot\bin\omniharness.exe` rebuilt from final `main` and reinstalled after merge (`go build -o /c/Users/wegot/bin/omniharness.exe ./cmd/omniharness`); reports `omniharness 2.0.0 (dev)` (version `2.0.0` source line; `dev` is the untagged local build label). |
| **Gate** | green: `gofmt`, `go vet`, `go test ./...`, `scripts/check-versions.sh`, `npm run typecheck`, `npm test`; required CI checks `go`, `npm`, `platforms (macos-latest)`, `platforms (windows-latest)` must pass before merge (no bypass). |
| **Tests** | 842 top-level Go test functions across 35 packages (32 with tests) · 488 npm tests |
| **Open issues** | #107 landing domain/social preview URL (only open issue) |

---

## Read these first

- **`AGENTS.md`** (repo root) — authoritative rules. Two are load-bearing:
  *a test not watched to fail on the broken version is a guess, not a test*, and *the gate is not
  finished because it compiles — look at the actual output*. Also: do not lower or bypass
  `policy.RiskAction`, budget ceilings or the `serve.go` loopback guard in an unrelated change.
- **`docs/ux-states.md`** — shared vocabulary for both terminal UIs and the web/desktop surfaces.
- **`docs/architecture.md`** — topology, package layout, design decisions.

Two programs on one version line (2.0.0 source):

1. **Go binary** (`cmd/omniharness`, release archives; installed at `C:\Users\wegot\bin\omniharness.exe`):
   runtime core + scriptable CLI + **Go terminal UI** (`internal/tui`, opened by bare `omniharness` in a
   terminal, or `start` / `tui`) + loopback HTTP API and browser view (`serve`) + desktop window
   (`desktop`). The Go TUI, web view and desktop share the Go runtime, event bus and HTTP API.
2. **npm terminal UI** (`npm/`, published as `omniharness-cli`): standalone TypeScript/Ink program with
   its own engine (`npm/src/agent/mastraEngine.ts`), talking directly to OmniRoute. It does not run on the
   Go runtime or Go HTTP API. It has its own modes, permission axis (`Shift+Tab`), and crazy-mode fan-out.

## Modes: what happened and where the switch lives

**What happened.** The installed Go binary opens the Go TUI, and the Go TUI never had working modes. The
2.0 merge did not delete them: modes existed only in the npm TUI, and the README described the npm TUI's
keys as if they were generic. In the Go TUI, `Ctrl+E` edited the endpoint URL and `task.Spec` had no mode
field. So MOTI's Go TUI had no mode state, no mode dial, and no mode behaviour.

**Fix (this follow-up, commit `4bab224`).**

- `internal/task/mode.go`: `ModePlan`, `ModeBuild` (default), `ModeResearch`, `ModeCrazy`;
  `Modes` cycle order, `ParseMode`, `NormalizeMode`, `IsReadOnly` (plan/research). `task.Spec.Mode` and
  `runtime.RunOptions.Mode` carry it into a run.
- `internal/agent/mode.go`: mode-specific system-frame prompt; `modeAllowsTool` limits plan/research to
  tools declaring `EffectReadOnly`. `agent.callModel` prepends the prompt, filters `toolSpecs`, and
  `planTurn` refuses non-read-only tools with `error: tool %q is not available in %s mode (read-only)`.
- `internal/orchestrator`: clears `Profile.ModifiesFiles` for read-only modes and skips evaluation/repair
  in `verifyAndRepair` (they change nothing, so build/test verification does not apply).
- `internal/tui`: `Ctrl+E` cycles `plan → build → research → crazy`; `/mode <name>` sets one;
  `/mode` reports the current mode. Home mode dial under the banner (`mode  plan  ▸ build  research  crazy
  Ctrl+E` + description), bottom hint row `mode build · Ctrl+E`, composer prompt colour by mode, help
  overlay entry, `/mode` slash menu. Endpoint input moved to `/endpoint` only.
- Go TUI crazy mode does **not** auto-approve or fan out; approvals always follow the policy gate.
  `--yes` is the explicit global auto-approve flag. npm TUI crazy mode keeps auto-approve + fan-out.
- `internal/cli/root.go`: `start` / `tui` help text no longer calls the Go TUI "legacy" or claims npm is
  the only terminal UI.

**Where the switch lives now (Go TUI).**

- Key: `Ctrl+E` cycles `plan → build → research → crazy`; `/mode plan|build|research|crazy` sets one.
- On screen: home mode dial under the banner, bottom hint row, composer prompt colour, and `?` help.
- npm TUI (separate program): `Ctrl+E` cycles the same modes, `Shift+Tab` cycles permissions, `Ctrl+K`
  palette, `Ctrl+L` lenses.

## Docs and demo (this follow-up)

- Docs updated (commit `67b878f`): `README.md`, `npm/README.md`, `docs/architecture.md`,
  `docs/ux-states.md`, `docs/landing-brief.md`, `landing/index.html`. All distinguish the npm TUI from
  the Go binary; no claims for features that do not exist; accurate Go CLI commands (`setup`,
  `doctor --fix`, `usage`, `run --model`, `resume --model`, `stack`, `start`/`tui`, `serve`, `desktop`,
  `models`, `sessions`, `stats`, `diagnose`), `Ctrl+O` picker, tests and 2.0.0 version.
- Demo SVG (commit `24eb854`): `.github/assets/omniharness-demo.svg` and `landing/assets/demo.svg`
  (identical), rendered from real Go TUI frames by `internal/tui/demo_test.go` at 100×30 truecolor.
  Four SMIL frames: home build, home research after real `Ctrl+E`, working spinner +
  `Read(internal/gateway/fallback.go)` row, completed answer with
  `✻ Pondered for 12s · auto/best-coding · 18.4k in · 742 out`. `TestDemoSVGMatchesTUI` parses the SVG
  text rows and asserts exact equality with plain `Model.View()` per frame. This is verified in
  `go test ./...`; a visual check was done in headless Chrome at 800×605.
  Regenerate with `python3 scripts/record-tui-demo.py` or
  `UPDATE_TUI_DEMO=1 go test ./internal/tui -run TestWriteDemoSVG -count=1`; verify with
  `go test ./internal/tui -run TestDemoSVGMatchesTUI -count=1`.

## Design decisions you should not quietly undo

- **Hooks can refuse and nothing else.** There is deliberately no permissive verdict; policy runs
  regardless of hooks. Adding an allow verdict would end this design.
- **Batching is presentation, never semantics.** Every call keeps its own verdict; denying one does not
  deny the rest; a short or failing answer denies everything.
- **Absent ≠ zero.** A cost/token figure that nobody reported is absent, never `0` or `$0`.
- **Hooks and validation run exactly once per call** (`planTurn` / `executeToolCall` split).
- **Evaluators never run model-written scripts when `shell_allowed = false`.**
- **`edit_file` refuses a non-unique `old_text`** instead of editing the first match.
- **File tools stay in the workspace and out of `.git`.**
- **Never weaken policy, envguard, budget ceilings or the loopback guard** as a side effect.
- **Go TUI modes narrow reach only** — read-only modes never widen approval; crazy does not bypass.
- **Demo SVG must come from real `Model.View()` output and pass `TestDemoSVGMatchesTUI`** — do not
  hand-draw or mock it.

## Verification tools

- **Go end to end:** `go test ./internal/cli/` drives the real runtime against a fake gateway;
  `internal/cli/diagnose_test.go` is the full run → inspect trajectory pattern. Mode tests:
  `internal/tui/mode_test.go`, `internal/agent/mode_test.go`, `internal/orchestrator/mode_test.go`.
- **Go TUI demo:** `internal/tui/demo_test.go` (`TestWriteDemoSVG`, `TestDemoSVGMatchesTUI`).
- **npm TUI:** `npm/test/harness/tui.tsx` mounts the real interface against a fake terminal and stub
  engine; `mount({ columns })` gives screen, keyboard and emitter. `npm/test/modes.test.ts` and
  `tui-redesign.test.ts` cover mode/permission/layout behaviour. Any `npm/src/tui/` change must be
  rendered at several widths (`AGENTS.md`).
- **Local env on this machine:** Go cache via `export GOCACHE="$(cygpath -m /tmp)/oh-gocache"
  GOPATH="$(cygpath -m /tmp)/oh-gopath"`. npm tests need Node 24 and `unset NODE_OPTIONS`
  (Node 26 + Freebuff preload breaks loopback tests). Git push works with
  `git -c credential.helper= -c credential.helper='!gh auth git-credential' push`; the default Windows
  credential manager can hang in this shell.

## Backlog / open questions

- **Landing domain (#107):** still the only open issue. `og:image` / `twitter:image` stay relative until
  the domain is set.
- **Social preview:** `.github/assets/social-preview.png` is ready; upload in repo Settings → General →
  Social preview (no API).
- **Cache directives:** prompt is shaped for caching and hit rate is recorded, but no `cache_control`
  is emitted; whether OmniRoute passes Anthropic-style breakpoints through is unverified without a live
  gateway.
- **OS confinement:** no sandbox; trusted workspace assumption is documented in `SECURITY.md`.
- **Grant expiry / structured evidence** and **learned router** remain higher-risk backlog items.
- **Commit authorship:** older merged history includes earlier author identities; merged commits must not
  be rewritten.
