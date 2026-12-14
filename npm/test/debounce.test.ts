import assert from 'node:assert/strict';
import { test } from 'node:test';

import { debounce } from '../src/ui/debounce.js';

/**
 * The debounce is a timer, so these tests move the timer itself instead of
 * sleeping and hoping the machine wakes up in time. A burst measured in real
 * milliseconds tests the scheduler, not the debounce: a loaded machine
 * stretches 5ms gaps past a 30ms window and the test fails with the code
 * unchanged.
 */
const timers = (t: { mock: { timers: { enable: (options: { apis: Array<'setTimeout'> }) => void } } }): void => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
};

test('a burst of calls produces exactly one, after the burst ends', (t) => {
  // This is the resize-storm case: Windows Terminal fires several resize
  // events a few milliseconds apart while a maximise/restore animates. Each
  // one reacting on its own is what produced the duplicated frames.
  timers(t);
  let calls = 0;
  const d = debounce(() => { calls += 1; }, 30);

  for (let i = 0; i < 8; i++) d();
  assert.equal(calls, 0, 'must not have fired while the burst was still arriving');

  t.mock.timers.tick(29);
  assert.equal(calls, 0, 'must wait the whole window after the last call');

  t.mock.timers.tick(1);
  assert.equal(calls, 1, `fired ${calls} times, want exactly one call for the whole burst`);
});

test('only the last call in the burst is the one that runs', (t) => {
  timers(t);
  const seen: number[] = [];
  const d = debounce((n: number) => seen.push(n), 20);

  d(1); d(2); d(3);
  t.mock.timers.tick(20);

  assert.deepEqual(seen, [3], 'an intermediate size must never reach the caller');
});

test('calls spaced further apart than the delay each fire on their own', (t) => {
  timers(t);
  let calls = 0;
  const d = debounce(() => { calls += 1; }, 20);

  d();
  t.mock.timers.tick(40);
  d();
  t.mock.timers.tick(40);

  assert.equal(calls, 2, 'a deliberate, unhurried resize must not be swallowed');
});

test('cancel drops a pending call', (t) => {
  // The case a missing cancel breaks: a resize arrives just before the
  // component unmounts, and the debounced setState fires afterwards anyway.
  timers(t);
  let calls = 0;
  const d = debounce(() => { calls += 1; }, 20);

  d();
  d.cancel();
  t.mock.timers.tick(60);

  assert.equal(calls, 0, 'a cancelled call must never run');
});

test('calling again after cancel schedules a fresh call', (t) => {
  timers(t);
  let calls = 0;
  const d = debounce(() => { calls += 1; }, 20);

  d();
  d.cancel();
  d();
  t.mock.timers.tick(60);

  assert.equal(calls, 1, 'cancel must not permanently disable the debounced function');
});
