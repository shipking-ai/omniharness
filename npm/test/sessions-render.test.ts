import assert from 'node:assert/strict';
import { test } from 'node:test';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { PassThrough, Writable } from 'node:stream';
import React from 'react';
import { render } from 'ink';

import { TerminalInterface } from '../src/ui/terminalInterface.js';
import type { MastraEngine } from '../src/agent/agentLoop.js';
import { saveSnapshot } from '../src/sessionList.js';
import { asStdin, asStdout } from './streams.js';

/**
 * The saved-session list, rendered from real snapshot files.
 *
 * What it has to answer before someone opens a session: when did it run, how
 * did it end, and what did it cost. Everything shown here comes from the
 * snapshot; a session that recorded no cost shows none.
 */

class FakeStdin extends PassThrough {
  isTTY = true;
  setRawMode(): void {}
  ref(): void {}
  unref(): void {}
}

class FakeStdout extends Writable {
  columns = 110;
  rows = 34;
  output = '';
  _write(chunk: Buffer | string, _e: BufferEncoding, cb: (e?: Error | null) => void): void {
    this.output += chunk.toString();
    cb();
  }
}

const sleep = (ms: number): Promise<void> => new Promise((resolve) => setTimeout(resolve, ms));
const ESC = String.fromCharCode(27);

function lastFrame(output: string): string {
  const parts = output.split(`${ESC}[G`);
  const frame = parts[parts.length - 1] ?? output;
  return frame.replace(new RegExp(`${ESC}\\[[0-9;?][0-9;?]*[A-Za-z]`, 'g'), '');
}

function engineFor(root: string): MastraEngine {
  return {
    client: {
      endpoint: 'http://localhost:20128',
      snapshotMetrics: () => ({ compression: { inputTokens: 0, compressedTokens: 0, ratio: 1, strategy: 'none' }, fallback: { attempts: 0 }, requestCount: 0 }),
    },
    state: {
      taskStatus: 'idle', activeModel: 'auto/best-coding', workspace: { root },
      messages: [], taskQueue: [], mode: 'build', permissionMode: 'ask',
    },
    skills: [], mcpTools: [],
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

/**
 * Wait for the frame to say something, then return it. The keypress below has
 * to arrive after Ink has mounted and attached its input handler: a key written
 * before that is dropped, and no amount of waiting afterwards brings it back.
 * That is what made this test fail on a loaded machine while the screen was
 * still correct — the fixed sleeps guessed at a moment instead of waiting for
 * one.
 */
async function waitForFrame(stdout: FakeStdout, check: (frame: string) => boolean, what: string): Promise<string> {
  const deadline = Date.now() + 5000;
  for (;;) {
    const frame = lastFrame(stdout.output);
    if (check(frame)) return frame;
    if (Date.now() > deadline) {
      throw new Error(`the frame never showed ${what}; last frame:\n${frame}`);
    }
    await sleep(10);
  }
}

async function openList(root: string): Promise<string> {
  const stdin = new FakeStdin();
  const stdout = new FakeStdout();
  const app = render(React.createElement(TerminalInterface, { engine: engineFor(root) }), {
    stdin: asStdin(stdin), stdout: asStdout(stdout), stderr: asStdout(new FakeStdout()), exitOnCtrlC: false,
  });
  try {
    // The home screen means the app is mounted and listening.
    await waitForFrame(stdout, (frame) => frame.includes('gateway'), 'the home screen');
    stdin.write(String.fromCharCode(1)); // Ctrl+A
    return await waitForFrame(stdout, (frame) => frame.includes('saved sessions'), 'the saved-session list');
  } finally {
    app.unmount();
  }
}

test('the session list shows when a session ran, how it ended and what it cost', async () => {
  const root = await mkdtemp(path.join(tmpdir(), 'oh-sessions-render-'));
  try {
    await saveSnapshot(root, 'recent-fix', {
      messages: [{ role: 'user', content: 'fix the thing', createdAt: new Date().toISOString() }],
      taskQueue: [],
      savedAt: new Date().toISOString(),
      state: 'done',
      usage: { tokensIn: 100, tokensOut: 20, costUSD: 0.0034 },
    });
    const text = await openList(root);
    assert.match(text, /saved sessions/);
    assert.match(text, /recent-fix/);
    assert.match(text, /done/, 'the recorded state must be shown');
    assert.match(text, /\$0\.0034/, 'the measured cost must be shown');
    assert.match(text, /now/, 'when it ran must be shown');
    assert.match(text, /enter resumes recent-fix/, 'the resume affordance must name the selection');
    assert.match(text, /\/sessions/, 'the list must say how to reopen it');
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('a session that recorded no cost shows none, never $0', async () => {
  const root = await mkdtemp(path.join(tmpdir(), 'oh-sessions-nocost-'));
  try {
    await saveSnapshot(root, 'old-run', {
      messages: [{ role: 'user', content: 'x', createdAt: new Date().toISOString() }],
      taskQueue: [],
      savedAt: new Date().toISOString(),
    });
    const text = await openList(root);
    assert.match(text, /old-run/);
    assert.doesNotMatch(text, /\$0\b/, `an unpriced session claimed a price:\n${text}`);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
