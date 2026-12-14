import assert from 'node:assert/strict';
import { test } from 'node:test';
import { PassThrough, Writable } from 'node:stream';
import React from 'react';
import { render } from 'ink';

import { TerminalInterface } from '../src/ui/terminalInterface.js';
import { debounceResizeEvents } from '../src/ui/resizeDebounce.js';
import type { MastraEngine } from '../src/agent/agentLoop.js';
import { asStdin, asStdout } from './streams.js';

class FakeStdin extends PassThrough {
  isTTY = true;
  setRawMode(): void {}
  ref(): void {}
  unref(): void {}
}

/** Counts writes as a proxy for redraws — each Ink frame is one write. */
class CountingStdout extends Writable {
  columns = 120;
  rows = 40;
  writes = 0;
  _write(_chunk: Buffer | string, _e: BufferEncoding, cb: (e?: Error | null) => void): void {
    this.writes += 1;
    cb();
  }
}

const sleep = (ms: number): Promise<void> => new Promise((resolve) => setTimeout(resolve, ms));

function fakeEngine(): MastraEngine {
  return {
    client: { endpoint: 'http://localhost:20128', snapshotMetrics: () => ({ compression: { inputTokens: 0, compressedTokens: 0, ratio: 1, strategy: 'none' }, fallback: { attempts: 0 } }) },
    state: { activeModel: 'auto/best-coding', workspace: { root: '/w' }, messages: [], taskQueue: [], mode: 'build', permissionMode: 'ask' },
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

// Reproduces what a Windows Terminal maximise-then-restore actually sends: not
// one resize event but a burst of intermediate sizes a few milliseconds apart,
// as the window animates through the transition. Reacting to each one is what
// left duplicated prompt boxes and orphaned frame fragments on screen — Ink
// redrew mid-animation against a size that was already stale by the time the
// escape sequences reached the terminal.
test('a burst of resize events during a maximise/restore produces one redraw, not one per event', async () => {
  const stdin = new FakeStdin();
  // This is what cli.tsx does before handing stdout to render(): the wrapper
  // has to be the thing Ink itself subscribes to, or its own internal
  // listener still redraws once per raw event regardless of anything this
  // test — or the component — does.
  // A window much longer than the 80ms the program uses, on purpose. The
  // contract under test is "every event in one window produces one redraw",
  // and that has to hold whatever the machine's scheduling does. At 80ms a
  // loaded machine can wake the test after 100ms, which splits the burst into
  // several windows and makes an honest debounce look broken. The margin here
  // is two hundred times the gap between events, so only a debounce that does
  // not coalesce at all can fail.
  const stdout = debounceResizeEvents(asStdout(new CountingStdout()), 1000);
  const counting = stdout as unknown as CountingStdout;
  const app = render(React.createElement(TerminalInterface, { engine: fakeEngine() }), {
    stdin: asStdin(stdin), stdout, stderr: asStdout(new CountingStdout()), exitOnCtrlC: false,
  });

  // Count the resize deliveries the stream itself makes, through the same
  // patched .on Ink uses. Counting frames written is not a usable measure: the
  // interface also redraws on its own — a clock, a spinner — and a burst
  // measured in writes picked up those unrelated frames and failed at random.
  // How many times a resize listener runs is the thing that decides whether
  // Ink redraws once or once per event.
  let delivered = 0;
  stdout.on('resize', () => { delivered += 1; });

  await sleep(100); // let the initial render, boot sequence and probes settle

  const before = counting.writes;
  const deliveredBefore = delivered;

  // The burst: columns and rows both moving, a few milliseconds apart, the
  // way an animated snap actually arrives — not a single clean jump. The gap
  // between events matters less than staying inside the debounce window for
  // the whole burst.
  const sizes: Array<[number, number]> = [
    [120, 40], [110, 38], [95, 34], [80, 30], [70, 26], [80, 30],
  ];
  // Emitted in one turn, not a few milliseconds apart. A real animate burst
  // arrives inside one debounce window whatever the gap; waiting between
  // events made this test depend on the machine being scheduled on time, and
  // on a busy machine the gaps outgrew the window and the burst split itself.
  // Nothing here needs the clock, so nothing here uses it.
  for (const [columns, rows] of sizes) {
    counting.columns = columns;
    counting.rows = rows;
    counting.emit('resize');
  }

  // Trailing edge: nothing may be delivered while the burst is still arriving.
  assert.equal(delivered - deliveredBefore, 0, 'a resize listener ran before the burst ended');

  // Wait for the window to close and the listener to run, rather than guessing
  // how long the timer, the render and the write take on a loaded machine.
  const deadline = Date.now() + 10_000;
  while (delivered === deliveredBefore && Date.now() < deadline) {
    await sleep(10);
  }
  const afterBurst = delivered - deliveredBefore;
  const afterSettle = counting.writes - before;

  app.unmount();

  assert.equal(
    afterBurst, 1,
    `the burst delivered ${afterBurst} resize events; undebounced resize handling delivers one per event and redraws once per event`,
  );
  assert.ok(
    afterSettle >= 1,
    'the settled size must still produce a redraw — debouncing must not swallow the resize outright',
  );
});
