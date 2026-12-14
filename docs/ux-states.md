# The interface vocabulary

One list of words, colours and keys. The terminal UI, the browser UI that
`omniharness serve` serves, and the desktop window (which is that same page in
a window) all use it. If a front-end disagrees with this page, the front-end
changes.

## Run states

Exactly one of these describes a run at a time. A front-end shows one of them,
in one place, and nothing else describes the same run.

| state | shown when | colour role |
| --- | --- | --- |
| `ready` | no run has started, or one ended and nothing followed | muted |
| `thinking` | a run is going and the model is answering | accent |
| `tool running` | a tool is running, other than a check or a repair | accent |
| `waiting for approval` | a tool is blocked on a person | warn |
| `verifying` | `run_command` or `git_diff` is running — the checks and the read-back | accent |
| `repairing` | an edit is running because the previous tool failed | warn |
| `done` | the run finished and the engine recorded `completed` | success |
| `failed` | the run ended with an error | error |
| `cancelled` | a person stopped the run | muted |

Rules that the states carry:

- A terminal state comes from the engine (`completed`, `failed`, `cancelled`),
  never from a front-end's own "busy" flag, which lags by one frame.
- `waiting for approval` outranks a running tool: the tool is blocked, not
  working.
- `verifying` is only the two calls that prove a change. Everything else is
  `tool running`.
- `repairing` is an edit that follows a failure. A plain edit is not a repair.

## Colour

Colour repeats the state word; it never replaces it. A front-end must stay
readable in one colour and in no colour at all.

| role | meaning | terminal (truecolor) |
| --- | --- | --- |
| accent | work in progress, the harness itself | `#2dd4bf` |
| muted | secondary text, and a run that is not working | `#8b93a7` |
| success | finished well | `#8fd66f` |
| warn | needs a person, or something is not quite right | `#e6b955` |
| error | failed | `#f2637e` |
| info | links and neutral emphasis | `#56b6ff` |

Without truecolor the same roles map to the sixteen named colours (blue, gray,
green, yellow, red, cyan). Contrast is what matters: body text is at least
4.5:1 on its own background.

## Keys

A front-end shows the keys it answers in one place, on screen, and keeps the
same meanings.

| key | action |
| --- | --- |
| `enter` | send the prompt |
| `Ctrl+J` / `Shift+Enter` | newline in the prompt |
| `Ctrl+O` | pick a model |
| `Ctrl+A` | open the saved-session list |
| `Ctrl+E` | cycle the working mode (kitty terminals answer `Ctrl+M`) |
| `Shift+Tab` | cycle permissions: manual, accept edits, bypass |
| `Ctrl+B` | show or hide the session panel |
| `Ctrl+T` | expand or collapse a tool block |
| `Ctrl+Y` | copy the last reply |
| `?` | help, on an empty prompt |
| `Ctrl+C` | cancel a run; twice, or when idle, quit |

The browser UI has no terminal modes, so it shows the unmodified keys it
answers (`enter` to run, `Shift+Enter` for a newline) and keeps `Ctrl+A` for the
session list.

## Approvals

A card that asks for approval shows four things, in this order:

1. the state word `waiting for approval`, and the tool name;
2. **why** it is asking — the reason the engine gave;
3. **what** it would do — the exact command, or the path of the file;
4. for a file write, the **diff** of the change, plus how many lines change.

The answers, and the key for each:

| answer | key (TUI) | button (web) | effect |
| --- | --- | --- | --- |
| approve once | `y` | approve | this call only |
| approve for this session | `a` | approve for this session | this tool, until the process ends |
| deny | `n` or `esc` | deny | refuse the call |
| a named scope | `1`–`9` | — | the scope the engine listed |

The default is deny. A question that times out is denied, not granted.

## Error wording

A failure says what happened and names the one command that fixes it. It does
not say "something went wrong", and it never claims a result it did not check.

| situation | wording |
| --- | --- |
| gateway not reachable | `no answer from http://127.0.0.1:20128 — start OmniRoute, then run `omniharness doctor`` |
| key rejected | `the configured key was rejected — check OMNIROUTE_API_KEY, then run `omniharness doctor`` |
| model not in the catalog | `<id> is not available on this gateway — run `omniharness stack` and pick one` |
| unknown session | `session "<id>" not found — run `omniharness sessions` to list them` |
| unknown page or path | `404`, with no HTML body, so a client parsing JSON is not handed a page |

## End of a run

The last block a run prints has five lines, in this order, and no more:

| line | shown when |
| --- | --- |
| `elapsed` | always |
| `cost` | the gateway priced at least one call |
| `files` | at least one write happened — each file once |
| `checks` | a `run_command` or an evaluator ran — one line each, `ok` or `FAIL` |
| `resume` | always: `omniharness resume <session id>` |

A check that ended in a denial or a failure is `FAIL`, never `ok`.

## Doctor

`doctor` reads and reports. It writes nothing, not even a directory it finds
missing. `doctor --fix` prints the changes it would make, asks, and applies them
only on a yes; silence is a no. It never starts a run and never calls a model.

## Numbers

A number is shown only when it was measured. A cost nobody priced is absent,
never `$0`. A token count nobody reported is absent. Elapsed time is shown
only while something is running.
