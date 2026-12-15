# omniharness: UX/UI overhaul — easy, OmniRoute-native harness

Branch: `improve/ux-ui` → `main`

> **Merged `main` on 2026-12-15.** `main` moved to 2.0.0 (PR #133 and the 2.0
> TUI/desktop work). The merge keeps main's 2.0 npm TUI, web UI, doctor and
> release scripts, and adds this branch's Go setup/usage/doctor --fix, model
> picker, Go TUI polish and version checks. Conflicts in `npm/` and the web UI
> were resolved in favour of main's newer 2.0 implementation. The Go version is
> aligned to **2.0.0**, not 0.1.4, so `internal/version`, `npm/package.json` and
> the docs agree.

## What was wrong

Three states were said in three places at once and disagreed. An approval was a
question you could not answer well: no command, no diff. A run ended without
saying what it cost or changed. The version lived in two places that already
disagreed (Go 0.1.0, npm 0.1.4). Each of those is a promise the product made and
did not keep.

The live test also found four gaps in the message area: assistant markdown was
printed raw, a long answer was cut at a 300-byte completion summary, the reply
bubble was capped at 70 columns, and a second rail sat outside the bubble. Setup
could write a bare account-combo name such as `free-stack` that its own loader
rejected, and the picker showed plain labels with descriptions cut mid-word.

## What this changes

The terminal UI and the browser page now share one vocabulary, and both describe
a run honestly. The work is in six steps, one commit group each.

1. **Progress, not silence.** A run prints what it is doing to stderr, so stdout
   keeps the result. `--quiet` turns it off. A cost appears only when the
   gateway priced the call.
2. **Check before the cockpit.** `omniharness start` checks the endpoint and the
   key before it opens, and every failure names the one command that fixes it.
3. **The terminal UI.** One footer owns the state word, the elapsed time, the
   cost and the tokens. A tool card and its output fold into one block. An
   approval card shows the command or the path, the reason and the diff. The
   transcript uses rounded bubbles, rendered markdown, a single clean frame, a
   `✻` spinner with random work words and a turn footer below the answer. Keys:
   `Ctrl+A` for sessions, `Ctrl+O` for the model picker or to expand tools, `?`
   for help on an empty prompt.
4. **The browser page** (`omniharness serve`). The same nine state words in one
   status line, grouped tool blocks with a fold, an approval card with once /
   this session / deny, live cost and elapsed time, a session list that resumes,
   phone and desktop widths, visible focus, and a WebGL scene that switches off
   without WebGL or with reduced motion.
5. **Version, docs, rename.** `internal/version.Version` is the one source of
   the version; a script checks the Go tree, the npm files and the docs agree.
   `mastraEngine.ts` became `agentLoop.ts`. The README describes the two
   programs that exist.
6. **Polish and setup.** `doctor` stopped writing while it reported; `doctor
   --fix` prints the plan, asks, and writes only on a yes. Every command has an
   `Example:` and a Short line in plain words. A run ends with elapsed time,
   cost when measured, each file changed once, every check with its verdict,
   and the command to resume. `setup` proves the chosen model before writing the
   config once; the picker shows the real selectable id, shortens descriptions
   at word boundaries, and accepts bare account-combo names such as
   `free-stack`.

`docs/ux-states.md` is the shared vocabulary: state names, colour roles, keys,
approval answers, error wording, the summary lines and the doctor rule. When a
front end disagrees with it, the front end changes.

### Live-test fixes

- `97532f9` `fix(setup): accept account combos and show real ids in the picker`
- `24c9f3c` `fix(tui): render markdown and stop cutting off answers`
- `5c10230` `feat(tui): refine chat messages with rails and code blocks`
- `90071df` `feat(tui): chat bubbles and an emoji-safe spinner`
- `76c282a` `feat(tui): match Claude Code's visual shape`
- `16b58bb` `fix(tui): show one plain answer per turn`
- `c8d4c01` `feat(tui): rebuild the home screen layout`

The branch has over 60 commits in total; the earlier commits are grouped in the
six steps above.

## Why

Three states were said in three places at once and disagreed. An approval was a
question you could not answer well: no command, no diff. A run ended without
saying what it cost or changed. The version lived in two places that already
disagreed (Go 0.1.0, npm 0.1.4). Each of those is a promise the product made and
did not keep.

## What is not touched

- **`internal/policy`** — no rule, risk table or default changed.
- **`internal/envguard`** — no process gains a key. Nothing new spawns anything.
- **`internal/budget`** — no ceiling moved.
- **The loopback bind and `guardLoopback` in `serve.go`** — Host and Origin must
  still be loopback. The only change in that file is where the config is loaded,
  so the approval broker can read the file an edit would replace. No route was
  added or removed.
- No published version was retagged. The branch aligns with main's 2.0.0:
  `internal/version.Version` and `npm/package.json` both say `2.0.0`, and
  `scripts/check-versions.sh` enforces that. The release script writes the next
  one from `internal/version.Version`.

## How to try it

```bash
go build -o /tmp/oh.exe ./cmd/omniharness

/tmp/oh.exe doctor            # a table of checks; writes nothing
/tmp/oh.exe doctor --fix      # the plan, then "Apply these changes? [y/N]"
/tmp/oh.exe setup             # gateway, key, picker, proving call, config
/tmp/oh.exe start             # the legacy Go cockpit (needs a gateway)
/tmp/oh.exe run "add a test for argField" --headless
/tmp/oh.exe serve             # http://127.0.0.1:20140/ — open it in a browser
/tmp/oh.exe desktop           # the same page in a window, if Chrome or Edge is installed

cd npm && npm run dev         # the npm terminal UI
```

## Gate

Latest gate after merging main (2.0.0):

- `gofmt -l ./cmd ./internal` — clean
- `go vet ./...` — pass
- `go test ./...` — 32 packages pass
- `scripts/check-versions.sh` — pass (`go`, npm and docs all say `2.0.0`)
- `npm run typecheck` — pass, both configs
- `npm test` — 488 / 488 pass (Node 24.18.0)

The earlier 0.1.4 branch gate (before the main merge) was: 29 Go packages,
328 / 328 npm tests. That tree has been superseded by main's 2.0 npm suite.

The earlier runs on the same branch ran beside a video transcode with about
seven cores busy. Those runs gave 320 / 8, 320 / 8, 316 / 12 and 319 / 9.
Every failure there was load, not product: child processes that did not start
(`0xC0000142`), a burst stretched past its debounce window, a swarm that
stalled after its first tool call, and stub servers that reset the
connection (`fetch failed`). They are gone on an idle machine.

## Live test

MOTI ran build `97532f9` on InRAM and the checklist passed:

- `setup` wrote a valid config and reloaded it.
- `Ctrl+O` picker showed real ids and saved the choice.
- Chat showed bubbles, markdown and the spinner.
- `/` menu, `usage` and `doctor` passed.

## Still not verified

- The desktop window was never opened on this machine.
- `doctor --fix` writing a combo was tested against a dead endpoint; the live
  catalog branch was not exercised.
- A full live `omniharness run` task was not part of the InRAM checklist.
- The npm gate ran on Node 24.18.0, matching CI. The default Node on this
  machine is v26.8.2; Freebuff's `NODE_OPTIONS` preload must be unset for local
  engine tests, which bind loopback stub servers.

## Checklist

- [x] `gofmt -l ./cmd ./internal` prints nothing
- [x] `go vet ./...` and `go test ./...`
- [x] `cd npm && npm run typecheck && npm test`
- [x] Rendered it, if it changes the terminal UI — `tsc` cannot see a value one
      column too wide or a panel drawing the same list twice

## Anything a reviewer should push back on

- `config.Validate` now accepts a bare account-combo name such as `free-stack`
  as `models.default`. OmniRoute lets a user name a combo without a slash, and
  the picker offers those names as real choices. It still rejects empty ids,
  whitespace, leading or trailing slashes, and `//`.
- Setup now passes no config path to the picker, so the picker cannot write
  before the proving call. Setup writes the config once, after the call passes.
