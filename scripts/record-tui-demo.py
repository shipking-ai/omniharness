#!/usr/bin/env python3
"""Regenerate the README and landing demo SVG from the real Go terminal UI.

The demo is not a drawing or a mock. `internal/tui/demo_test.go` builds a real
TUI model at a fixed 100x30 terminal, drives it through the real key and event
handlers (Ctrl+E switches the home mode dial from build to research, then a task
runs with the spinner and model footer and finishes with an answer), captures
Model.View() with its real ANSI truecolor output, and emits the animated SVG.
The same test verifies every SVG text row against the rendered frame.

    python3 scripts/record-tui-demo.py

This wrapper runs the Go generator through `go test` and writes both
`.github/assets/omniharness-demo.svg` and `landing/assets/demo.svg`. It only
needs the Go toolchain, not Node or a TUI capture package.

To verify the committed SVG still matches the current TUI text:

    go test ./internal/tui -run TestDemoSVGMatchesTUI -count=1
"""
from __future__ import annotations

import os
import subprocess
import sys
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent


def main() -> int:
    env = dict(os.environ, UPDATE_TUI_DEMO="1")
    command = [
        "go", "test", "./internal/tui",
        "-run", "TestWriteDemoSVG", "-count=1", "-v",
    ]
    result = subprocess.run(command, cwd=REPO, env=env)
    return result.returncode


if __name__ == "__main__":
    raise SystemExit(main())
