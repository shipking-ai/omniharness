# Product polish: one vocabulary, a page that tells the truth, and a run that ends with a summary

Branch: `improve/ux-ui`. Not pushed.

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
   approval card shows the command or the path, the reason and the diff. Keys:
   `Ctrl+A` for sessions, `?` for help on an empty prompt.
4. **The browser page** (`omniharness serve`). The same nine state words in one
   status line, grouped tool blocks with a fold, an approval card with once /
   this session / deny, live cost and elapsed time, a session list that resumes,
   phone and desktop widths, visible focus, and a WebGL scene that switches off
   without WebGL or with reduced motion.
5. **Version, docs, rename.** `internal/version.Version` is the one source of
   the version; a script checks the Go tree, the npm files and the docs agree.
   `mastraEngine.ts` became `agentLoop.ts`. The README describes the two
   programs that exist.
6. **Polish.** `doctor` stopped writing while it reported; `doctor --fix` prints
   the plan, asks, and writes only on a yes. Every command has an `Example:` and
   a Short line in plain words. A run ends with elapsed time, cost when
   measured, each file changed once, every check with its verdict, and the
   command to resume.

`docs/ux-states.md` is the shared vocabulary: state names, colour roles, keys,
approval answers, error wording, the summary lines and the doctor rule. When a
front end disagrees with it, the front end changes.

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
- No published version was changed or retagged. The release script writes the
  next one from `internal/version.Version`.

## How to try it

```bash
go build -o /tmp/oh.exe ./cmd/omniharness

/tmp/oh.exe doctor            # a table of checks; writes nothing
/tmp/oh.exe doctor --fix      # the plan, then "Apply these changes? [y/N]"
/tmp/oh.exe start             # the legacy Go cockpit (needs a gateway)
/tmp/oh.exe run "add a test for argField" --headless
/tmp/oh.exe serve             # http://127.0.0.1:20140/ — open it in a browser
/tmp/oh.exe desktop           # the same page in a window, if Chrome or Edge is installed

cd npm && npm run dev         # the npm terminal UI
```

## Gate

- `gofmt -l ./cmd ./internal` — clean
- `go vet ./...` — pass
- `go test ./...` — 28 packages pass
- `scripts/check-versions.sh` — pass
- `npm run typecheck` — pass, both configs
- `npm test` — 328 tests. Three runs in a row passed 328 / 0 while the machine
  was idle. Three more runs after the timing fixes, with a video transcode
  (`HandBrake`) using about seven cores, gave 320 / 8, 320 / 8 and 316 / 12.
  Every failure there is a load failure, not a product failure: child
  processes that did not start (`0xC0000142`), a burst stretched past its
  debounce window, and a swarm that stalled after its first tool call. Green
  three times in a row is not yet recorded after the last four test-only
  commits.

## Not verified

- No live gateway here, so no real task ran end to end: the approval card, the
  summary and the resumed session were exercised against recorded events, not a
  real model.
- The desktop window was never opened on this machine.
- `doctor --fix` writing a combo was tested against a dead endpoint; the live
  catalog branch was not exercised.
- The suite could not be run clean on this machine: a video transcode kept
  the CPU busy, and the last three runs failed 8 to 12 tests each. All of them
  were timing or process-start failures. They need a rerun on an idle machine.
- `debounce.test.ts` and `resizeDebounce.test.ts` still send their burst 5ms
  apart inside a 20–30ms window. Both failed in the loaded runs above. They
  need the same treatment as `resize-storm.test.ts`: send the burst in one
  turn and count deliveries.
- Node here is v26.8.2. CI pins Node 24.
