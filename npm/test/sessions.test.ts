import assert from 'node:assert/strict';
import os from 'node:os';
import path from 'node:path';
import { promises as fs } from 'node:fs';
import { test } from 'node:test';

import { resumeHint, sessionRows } from '../src/ui/sessions.js';
import { listSessions, saveSnapshot } from '../src/sessionList.js';

/** A fixed clock, so "when" is a fact of the test rather than of the day. */
const NOW = Date.parse('2026-12-14T12:00:00Z');

test('a session with no recorded state or cost shows neither', () => {
  // Every snapshot written before those facts were stored has neither. An
  // absent fact must read as absent: "$0" would claim the session was free,
  // and a make-believe state would claim the run ended cleanly.
  const [row] = sessionRows([{ name: 'old-run', savedAt: '2026-12-14T11:00:00Z' }], 4, 70, NOW);
  assert.equal(row?.state, '');
  assert.equal(row?.cost, '');
  assert.ok(!JSON.stringify(row).includes('$0'), 'must not claim a cost nobody measured');
});

test('a measured cost is shown at the precision that keeps it real', () => {
  const [cheap, dear] = sessionRows([
    { name: 'cheap', savedAt: '2026-12-14T11:00:00Z', costUSD: 0.0034 },
    { name: 'dear', savedAt: '2026-12-14T11:00:00Z', costUSD: 12.3456 },
  ], 4, 70, NOW);
  assert.equal(cheap?.cost, '$0.0034', 'sub-cent spend is the normal case');
  assert.equal(dear?.cost, '$12.35');
});

test('a recorded state is shown in the same words the footer uses', () => {
  const [row] = sessionRows([{ name: 'fix', savedAt: '2026-12-14T11:00:00Z', state: 'done' }], 4, 70, NOW);
  assert.equal(row?.state, 'done');
});

test('when a session ran comes from the time it was saved', () => {
  const rows = sessionRows([
    { name: 'an-hour-ago', savedAt: '2026-12-14T11:00:00Z' },
    { name: 'just-now', savedAt: '2026-12-14T11:59:50Z' },
    { name: 'unknown', savedAt: '' },
    { name: 'corrupt', savedAt: 'not a date' },
  ], 6, 70, NOW);
  assert.deepEqual(rows.map((row) => row.when), ['1h ago', 'now', '', '']);
});

test('a row fits the width it was given', () => {
  const items = [
    { name: 'a-very-long-session-name-that-would-wrap-if-it-were-not-clipped', savedAt: '2026-12-14T09:00:00Z', state: 'completed', costUSD: 0.0034 },
    { name: 'short', savedAt: '2026-12-14T10:00:00Z', state: 'failed', costUSD: 1.5 },
  ];
  for (const width of [24, 34, 48, 80]) {
    for (const row of sessionRows(items, 4, width, NOW)) {
      const line = [row.when, row.state, row.cost, row.name].filter(Boolean).join(' · ');
      assert.ok([...line].length <= width, `"${line}" is wider than ${width}`);
    }
  }
});

test('the columns cannot collide: a long name is clipped, the facts are not', () => {
  const [row] = sessionRows([
    { name: 'a-name-that-is-far-too-long-for-the-column-it-has-to-live-in', savedAt: '2026-12-14T11:00:00Z', state: 'done', costUSD: 0.0034 },
  ], 4, 60, NOW);
  assert.equal(row?.when, '1h ago');
  assert.equal(row?.state, 'done');
  assert.equal(row?.cost, '$0.0034');
  assert.ok((row?.name ?? '').endsWith('…'), 'the name is the thing that gives way');
});

test('the list is capped, and the resume hint names the selected session', () => {
  const rows = sessionRows(
    Array.from({ length: 10 }, (_, index) => ({ name: `s${index}`, savedAt: '2026-12-14T11:00:00Z' })),
    3,
    70,
    NOW,
  );
  assert.equal(rows.length, 3);
  const hint = resumeHint('fix-the-tests');
  assert.ok(hint.includes('fix-the-tests'), `hint does not name the session: ${hint}`);
  assert.ok(hint.includes('enter'), `hint does not say how to resume: ${hint}`);
});

// The list is only truthful if the snapshot on disk carries the facts. A
// snapshot saved before they existed must still list, with neither.
test('listSessions reads the recorded state and cost, and omits them when absent', async () => {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), 'oh-sessions-'));
  await saveSnapshot(root, 'with-facts', {
    messages: [{ role: 'user', content: 'hi', createdAt: '2026-12-14T11:00:00Z' }],
    taskQueue: [],
    savedAt: '2026-12-14T11:00:00Z',
    state: 'done',
    usage: { tokensIn: 1200, tokensOut: 340, costUSD: 0.0034 },
  });
  await saveSnapshot(root, 'old-format', {
    messages: [{ role: 'user', content: 'hi', createdAt: '2026-12-14T10:00:00Z' }],
    taskQueue: [],
    savedAt: '2026-12-14T10:00:00Z',
  });

  const found = await listSessions(root);
  const withFacts = found.find((entry) => entry.name === 'with-facts');
  const oldFormat = found.find((entry) => entry.name === 'old-format');
  assert.equal(withFacts?.state, 'done');
  assert.equal(withFacts?.costUSD, 0.0034);
  assert.equal(oldFormat?.state, undefined);
  assert.equal(oldFormat?.costUSD, undefined, 'an unmeasured session must not report a cost');
  await fs.rm(root, { recursive: true, force: true });
});
