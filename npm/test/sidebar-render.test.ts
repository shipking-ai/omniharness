import assert from 'node:assert/strict';
import { test } from 'node:test';
import { PassThrough, Writable } from 'node:stream';
import React from 'react';
import { render } from 'ink';

import { TerminalInterface } from '../src/ui/terminalInterface.js';
import type { MastraEngine } from '../src/agent/agentLoop.js';
import { asStdin, asStdout } from './streams.js';

class FakeStdin extends PassThrough {
  isTTY = true;
  setRawMode(): void {}
  ref(): void {}
  unref(): void {}
}

class FakeStdout extends Writable {
  columns = 120;
  rows = 40;
  output = '';
  _write(chunk: Buffer | string, _e: BufferEncoding, cb: (e?: Error | null) => void): void {
    this.output += chunk.toString();
    cb();
  }
}

const sleep = (ms: number): Promise<void> => new Promise((resolve) => setTimeout(resolve, ms));
const CTRL_B = String.fromCharCode(2);

/** What the gateway has reported so far; omitted when no reply carried telemetry. */
type FakeUsage = { contextTokens: number; tokensIn: number; tokensOut: number; costUsd: number };

function fakeEngine(usage?: FakeUsage): MastraEngine {
  return {
    client: {
      endpoint: 'http://localhost:20128',
      snapshotMetrics: () => ({
        compression: { inputTokens: 12_400, compressedTokens: 9000, ratio: 0.72, strategy: 'window' },
        fallback: { attempts: 0 },
        ...(usage ? { usage } : {}),
        requestCount: 3,
      }),
    },
    state: {
      activeModel: 'auto/best-coding',
      workspace: { root: '/Users/someone/code/work/omniharness' },
      messages: [],
      taskQueue: [
        { id: 't1', title: 'read the failing test', status: 'done' },
        { id: 't2', title: 'fix the confinement check', status: 'active' },
      ],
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

/** Render, optionally toggle the panel, and return the final frame. */
async function screen(width: number, openPanel: boolean, usage?: FakeUsage): Promise<string> {
  const stdin = new FakeStdin();
  const stdout = new FakeStdout();
  stdout.columns = width;
  const app = render(React.createElement(TerminalInterface, { engine: fakeEngine(usage) }), {
    stdin: asStdin(stdin), stdout: asStdout(stdout), stderr: asStdout(new FakeStdout()), exitOnCtrlC: false,
  });
  await sleep(40);
  if (openPanel) {
    stdin.write(CTRL_B);
    await sleep(60);
  }
  app.unmount();
  const marker = `${String.fromCharCode(27)}[G`;
  const parts = stdout.output.split(marker);
  return (parts[parts.length - 1] ?? stdout.output)
    .replace(new RegExp(`${String.fromCharCode(27)}\\[[0-9;?]*[A-Za-z]`, 'g'), '');
}

const occurrences = (haystack: string, needle: string): number => haystack.split(needle).length - 1;

test('the panel is closed until it is asked for', async () => {
  const out = await screen(120, false);
  assert.ok(!out.includes('Ctrl+B hides this'), 'the panel must not open on its own');
});

// Got this wrong twice: first the queue showed in both columns in split mode,
// then again in replace mode after the gate was written for split alone. The
// same list on screen twice is the failure, whichever layout is in play.
for (const [width, layout] of [[120, 'split'], [80, 'replace']] as const) {
  test(`the task queue appears once in ${layout} layout`, async () => {
    const out = await screen(width, true);
    assert.ok(out.includes('Ctrl+B hides this'), `the panel did not open at ${width} columns`);
    assert.equal(
      occurrences(out, 'fix the confinement check'), 1,
      `the queue is rendered twice at ${width} columns:\n${out}`,
    );
  });
}

// The panel used to carry its own usage rows — tokens, cost, calls — beside a
// footer that carried none. The two answered the same question twice, so the
// footer now owns them and the panel holds only what describes the session.
// What matters is unchanged: a figure nobody measured is never shown.
test('spend and tokens are reported once, by the footer, and only when measured', async () => {
  let out = await screen(120, true);
  	// A figure, then its label — not the substring " in" anywhere in the frame.
	// The bare substring matched unrelated boot text (a path, "checking in"),
	// so this test failed on a frame that carried no token count at all.
	const TOKENS_IN = /\d[\d.,]*k?\s+in\b/;
	const TOKENS_OUT = /\d[\d.,]*k?\s+out\b/;
	assert.ok(!TOKENS_IN.test(out), 'must not claim a context size before a reply reported one');
	assert.ok(!TOKENS_OUT.test(out), 'must not claim an output token count');
  assert.ok(!/\$\d/.test(out), 'must not claim a cost');

  // Once OmniRoute's cost-telemetry has been read, all three are real — and
  // each appears on exactly one line.
  out = await screen(120, true, { contextTokens: 12_400, tokensIn: 12_400, tokensOut: 340, costUsd: 0.0034 });
  for (const fact of ['12k in', '340 out', '$0.0034']) {
    const lines = out.split('\n').filter((line) => line.includes(fact));
    assert.equal(lines.length, 1, `${fact} should be on one line, found ${lines.length}:\n${out}`);
  }
});

test('toggling twice returns to the conversation', async () => {
  const stdin = new FakeStdin();
  const stdout = new FakeStdout();
  stdout.columns = 120;
  const app = render(React.createElement(TerminalInterface, { engine: fakeEngine() }), {
    stdin: asStdin(stdin), stdout: asStdout(stdout), stderr: asStdout(new FakeStdout()), exitOnCtrlC: false,
  });
  await sleep(40);
  stdin.write(CTRL_B);
  await sleep(50);
  stdin.write(CTRL_B);
  await sleep(50);
  app.unmount();
  const marker = `${String.fromCharCode(27)}[G`;
  const parts = stdout.output.split(marker);
  const final = (parts[parts.length - 1] ?? '').replace(new RegExp(`${String.fromCharCode(27)}\\[[0-9;?]*[A-Za-z]`, 'g'), '');
  assert.ok(!final.includes('Ctrl+B hides this'), 'a second Ctrl+B must close it');
});
