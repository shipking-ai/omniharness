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
- `npm test` — 328 tests. Three runs in a row passed 328 / 0. Later runs on
  the same machine failed 1 to 8 tests each, while a video transcode kept the
  CPU busy: child processes that did not start (`0xC0000142`), a stub server
  that reset a connection mid-test, and frames that arrived after the time a
  test allows. Green three times in a row is not yet re-confirmed after the
  last two test-only commits.

## Not verified

- No live gateway here, so no real task ran end to end: the approval card, the
  summary and the resumed session were exercised against recorded events, not a
  real model.
- The desktop window was never opened on this machine.
- `doctor --fix` writing a combo was tested against a dead endpoint; the live
  catalog branch was not exercised.
- Two tests still use a wall-clock wait and fail on a slow machine, though not
  on an idle one. `tui.test.ts` waits 450ms for a 300ms key-detection timeout.
  `swarm-integration.test.ts` gives three worker lanes a fixed time to finish.
  Both need a wait for the condition, as the other timing tests in this branch
  now do.
- Node here is v26.8.2. CI pins Node 24.
