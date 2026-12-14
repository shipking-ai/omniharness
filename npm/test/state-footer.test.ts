import assert from 'node:assert/strict';
import { test } from 'node:test';
import { PassThrough, Writable } from 'node:stream';
import React from 'react';
import { render } from 'ink';

import { TerminalInterface } from '../src/ui/terminalInterface.js';
import type { ApprovalAction, ApprovalResolution, HarnessEvent, MastraEngine } from '../src/agent/agentLoop.js';
import { asStdin, asStdout } from './streams.js';

/**
 * The footer, the approval panel and the folded tool card, rendered for real.
 *
 * Every assertion here is about the frame on screen — a state word, a line that
 * fits, a fact that appears once — because the failures these cover (`working`
 * for a failed run, a cost printed twice, a diff that never appeared, a last
 * output line thrown away) all typecheck cleanly.
 */

class FakeStdin extends PassThrough {
  isTTY = true;
  setRawMode(): void {}
  ref(): void {}
  unref(): void {}
}

class FakeStdout extends Writable {
  columns = 100;
  rows = 30;
  output = '';
  _write(chunk: Buffer | string, _e: BufferEncoding, cb: (e?: Error | null) => void): void {
    this.output += chunk.toString();
    cb();
  }
}

const sleep = (ms: number): Promise<void> => new Promise((resolve) => setTimeout(resolve, ms));
const ESC = String.fromCharCode(27);

/** The last frame Ink drew, with escape sequences removed. */
function lastFrame(output: string): string {
  const parts = output.split(`${ESC}[G`);
  const frame = parts[parts.length - 1] ?? output;
  return frame.replace(new RegExp(`${ESC}\\[[0-9;?]*[A-Za-z]`, 'g'), '');
}

type FakeUsage = { contextTokens: number; tokensIn: number; tokensOut: number; costUsd: number };

function fakeEngine(usage?: FakeUsage): MastraEngine {
  return {
    client: {
      endpoint: 'http://localhost:20128',
      snapshotMetrics: () => ({
        compression: { inputTokens: 0, compressedTokens: 0, ratio: 1, strategy: 'none' },
        fallback: { attempts: 0 },
        ...(usage ? { usage } : {}),
        requestCount: 2,
      }),
    },
    state: {
      taskStatus: 'idle',
      activeModel: 'auto/best-coding',
      workspace: { root: '/tmp/work' },
      messages: [],
      taskQueue: [],
      mode: 'build',
      permissionMode: 'ask',
    },
    skills: [],
    mcpTools: [],
    subscribe: () => () => {},
    setApprovalHandler: () => {},
    selectModel: async () => {},
    attach: async () => [],
    run: async () => ({ content: '', model: '' }),
    runSwarm: async () => {},
    cancel: () => {},
    clearHistory: async () => {},
    stop: () => {},
    tools: {},
  } as unknown as MastraEngine;
}

interface Screen {
  emit: (event: HarnessEvent) => void;
  ask: (action: ApprovalAction) => Promise<ApprovalResolution>;
  status: (status: MastraEngine['state']['taskStatus']) => Promise<void>;
  press: (key: string) => Promise<void>;
  text: () => string;
  stop: () => void;
}

/**
 * Wait for a condition instead of guessing at a delay. A loaded machine can
 * take far longer than any fixed sleep to reach the first render; every
 * assertion here needs the subscribed interface, not the clock.
 */
async function waitFor(check: () => boolean, what: string, deadlineMs = 10_000): Promise<void> {
  const deadline = Date.now() + deadlineMs;
  while (!check()) {
    if (Date.now() > deadline) throw new Error(`timed out after ${deadlineMs}ms waiting for ${what}`);
    await sleep(10);
  }
}

async function mount(width: number, rows: number, usage?: FakeUsage): Promise<Screen> {
  const stdin = new FakeStdin();
  const stdout = new FakeStdout();
  stdout.columns = width;
  stdout.rows = rows;
  let listener: ((event: HarnessEvent) => void) | undefined;
  let asker: ((action: ApprovalAction) => Promise<ApprovalResolution>) | undefined;
  const engine = fakeEngine(usage);
  engine.subscribe = (handler) => { listener = handler; return () => {}; };
  engine.setApprovalHandler = (handler) => { asker = handler; };
  const app = render(React.createElement(TerminalInterface, { engine }), {
    stdin: asStdin(stdin), stdout: asStdout(stdout), stderr: asStdout(new FakeStdout()), exitOnCtrlC: false,
  });
  // `emit` and `ask` below need the component's effect to have run. A fixed
  // 60ms was enough on an idle machine and not under the full suite's load,
  // where this threw `listener is not a function`.
  await waitFor(() => listener !== undefined, 'the interface to subscribe');
  return {
    emit: (event) => listener!(event),
    ask: (action) => asker!(action),
    // The status the engine records is read at render time, so a change needs
    // a render to follow it. A route event is the cheapest one that changes
    // nothing else on screen.
    status: async (status) => {
      engine.state.taskStatus = status;
      listener!({ type: 'route', provider: undefined, fallback: false, attempts: 0 });
      await sleep(60);
    },
    press: async (key) => { stdin.write(key); await sleep(70); },
    text: () => lastFrame(stdout.output),
    stop: () => app.unmount(),
  };
}

const occurrences = (haystack: string, needle: string): number => haystack.split(needle).length - 1;

test('the footer names the running tool state once, and shows the key legend', async () => {
  for (const width of [80, 100, 140]) {
    const screen = await mount(width, 30);
    try {
      screen.emit({ type: 'tool_start', tool: 'read_file', input: { path: 'src/a.ts' } });
      await sleep(80);
      const text = screen.text();
      // The live line is the verb and the clock. It used to print the state
      // word and the raw tool id beside it, which named the same moment three
      // ways; the verb is the state now, and the id stays out of the frame.
      assert.equal(occurrences(text, 'tool running'), 0, `the state word is printed beside the verb at ${width} columns:\n${text}`);
      assert.doesNotMatch(text, /read_file/, 'the footer must name the work, not the tool id');
      assert.match(text, /reading files/, 'the live line must say what the tool is doing');
      assert.match(text, /\? help/, 'the legend must be on screen');
      assert.match(text, /Ctrl\+. mode/, 'the legend must name the mode key');
    } finally {
      screen.stop();
    }
  }
});

test('a finished run says done and a failed run says failed, from the engine status', async () => {
  const screen = await mount(100, 30);
  try {
    await screen.status('completed');
    assert.match(screen.text(), /done/);
    await screen.status('failed');
    const text = screen.text();
    assert.match(text, /failed/);
    assert.doesNotMatch(text, /\bworking\b/, 'the old two-word phase must be gone');
  } finally {
    screen.stop();
  }
});

test('measured cost and tokens show once, even with the session panel open', async () => {
  const screen = await mount(120, 40, { contextTokens: 12_400, tokensIn: 12_400, tokensOut: 340, costUsd: 0.0034 });
  try {
    await screen.press(String.fromCharCode(2)); // Ctrl+B opens the panel
    const text = screen.text();
    assert.equal(occurrences(text, '$0.0034'), 1, `the cost is shown more than once:\n${text}`);
    assert.equal(occurrences(text, '12k in'), 1, `the token count is shown more than once:\n${text}`);
    // They are on one line — the footer — together with the run's other facts.
    // A row of `cost` in the panel and another figure in the footer is the
    // duplication this replaces.
    const facts = text.split('\n').filter((line) => line.includes('$0.0034'));
    assert.equal(facts.length, 1);
    assert.match(facts[0]!, /12k in/);
    assert.match(facts[0]!, /340 out/);
  } finally {
    screen.stop();
  }
});

test('an unanswered cost stays off the footer', async () => {
  const screen = await mount(100, 30);
  try {
    assert.doesNotMatch(screen.text(), /\$\d/, 'no price was measured, so none may be shown');
  } finally {
    screen.stop();
  }
});

test('the approval panel shows the command, why it is asked, and the keys', async () => {
  const screen = await mount(100, 32);
  try {
    void screen.ask({
      tool: 'run_command',
      input: { command: 'go test ./internal/cli/' },
      scopes: [{ id: 'cmd:exact:go test', label: 'always run exactly: go test' }],
      reason: 'high-risk run_command call — manual approval mode',
    });
    await sleep(80);
    const text = screen.text();
    assert.match(text, /waiting for approval/);
    assert.match(text, /\$ go test \.\/internal\/cli\//, 'the exact command must be on screen');
    assert.match(text, /high-risk run_command call/, 'the reason must be on screen');
    assert.match(text, /y approve once/);
    assert.match(text, /a approve for this session/);
    assert.match(text, /n or esc deny/);
    assert.doesNotMatch(text, /"command"/, 'the raw JSON arguments are not an explanation');
  } finally {
    screen.stop();
  }
});

test('the approval panel shows the change a file write would make', async () => {
  const screen = await mount(100, 32);
  try {
    void screen.ask({
      tool: 'write_file',
      input: { path: 'src/a.ts', content: 'line one\nline two changed\n' },
      scopes: [{ id: 'tool:write_file', label: 'always allow: write_file' }],
      reason: 'high-risk write_file call — manual approval mode',
      before: 'line one\nline two\n',
    });
    await sleep(90);
    const text = screen.text();
    assert.match(text, /src\/a\.ts/);
    // The marker sits hard against the line, as it does in a real diff; the
    // old `+ ` prefix shifted every added line one column right of the code.
    assert.match(text, /\+line two changed/, 'the added line must be visible');
    assert.match(text, /-line two/, 'the removed line must be visible');
    assert.match(text, /\+1 -1|\+2 -1/, 'the panel must count the change');
  } finally {
    screen.stop();
  }
});

test('long tool output keeps its last line, folded, and expands on Ctrl+T', async () => {
  const screen = await mount(100, 34);
  try {
    screen.emit({ type: 'tool_start', tool: 'run_command', input: { command: 'go test ./...' } });
    await sleep(40);
    const detail = Array.from({ length: 60 }, (_, index) => `ok  internal/pkg${index}\t0.01s`).join('\n') + '\nFAIL exit 1';
    screen.emit({ type: 'tool_result', tool: 'run_command', summary: 'ok  internal/pkg0\t0.01s', detail });
    await sleep(90);
    let text = screen.text();
    assert.match(text, /FAIL exit 1/, 'the verdict is the last line and must not be thrown away');
    assert.match(text, /lines hidden · Ctrl\+T/, 'a folded block must say how much is hidden');
    assert.doesNotMatch(text, /pkg40/, 'the collapsed card must not print the whole trail');

    await screen.press(String.fromCharCode(20)); // Ctrl+T
    text = screen.text();
    assert.match(text, /FAIL exit 1/, 'the expanded card must still end on the verdict');
  } finally {
    screen.stop();
  }
});

test('every rendered line fits the terminal it was drawn for', async () => {
  for (const width of [80, 100, 140]) {
    const screen = await mount(width, 30);
    try {
      screen.emit({ type: 'tool_start', tool: 'read_file', input: { path: 'src/a.ts' } });
      screen.emit({ type: 'tool_result', tool: 'read_file', summary: 'read src/a.ts', detail: 'ok' });
      await sleep(80);
      const tooWide = screen.text().split('\n').filter((line) => [...line].length > width);
      assert.deepEqual(tooWide, [], `lines wider than ${width} columns:\n${tooWide.join('\n')}`);
    } finally {
      screen.stop();
    }
  }
});
