import assert from 'node:assert/strict';
import { test } from 'node:test';

import { FOLD_MARK, fold } from '../src/ui/fold.js';

test('a short text is left alone', () => {
  const folded = fold('a\nb\nc', 5);
  assert.deepEqual(folded.rows, ['a', 'b', 'c']);
  assert.equal(folded.hidden, 0);
});

test('a long text keeps its last line on screen', () => {
  // The tail is where a failing test prints why it failed. The old code kept
  // the first fourteeen rows and dropped the rest, so a run that failed at the
  // end looked like it had printed nothing about the failure.
  const lines = Array.from({ length: 1000 }, (_, index) => `line ${index + 1}`);
  const folded = fold(lines.join('\n'), 6);

  assert.ok(folded.rows.length <= 6, `fold produced ${folded.rows.length} rows for a budget of 6`);
  assert.equal(folded.rows.at(-1), 'line 1000', 'the last line of the output must stay visible');
  assert.equal(folded.rows[0], 'line 1', 'the first line is still worth showing');
});

test('nothing is lost or invented: shown plus hidden is the input', () => {
  const lines = Array.from({ length: 40 }, (_, index) => `row ${index}`);
  const folded = fold(lines.join('\n'), 5);
  const marker = FOLD_MARK(folded.hidden);
  const shown = folded.rows.filter((row) => row !== marker);

  assert.equal(folded.hidden + shown.length, lines.length);
  assert.deepEqual(shown, ['row 0', 'row 37', 'row 38', 'row 39']);
});

test('the marker names the key that expands it', () => {
  const folded = fold(Array.from({ length: 30 }, (_, index) => `${index}`).join('\n'), 4);
  assert.match(folded.rows.join('\n'), /hidden/);
  assert.match(FOLD_MARK(folded.hidden), /Ctrl\+T/);
});

test('any budget still returns rows and never more than three of them', () => {
  const text = 'a\nb\nc\nd\ne';
  for (const budget of [0, 1, 2, -3]) {
    const folded = fold(text, budget);
    assert.ok(folded.rows.length > 0, `budget ${budget} produced no rows`);
    assert.ok(folded.rows.length <= 3, `budget ${budget} produced ${folded.rows.length} rows`);
    assert.equal(folded.rows.at(-1), 'e', `budget ${budget} lost the last line`);
  }
});

test('a trailing newline does not hide the real last line', () => {
  // Command output almost always ends in a newline. Splitting that produces a
  // final empty element, and folding to a short budget would then spend its
  // last row on a blank line instead of the exit status.
  const folded = fold('head\nlast\n', 3);
  assert.deepEqual(folded.rows, ['head', 'last']);
  assert.equal(folded.hidden, 0);

  const long = fold(`${Array.from({ length: 20 }, (_, index) => `l${index}`).join('\n')}\n`, 4);
  assert.equal(long.rows.at(-1), 'l19');
});

test('empty lines inside the text are kept', () => {
  assert.deepEqual(fold('a\n\nb', 5).rows, ['a', '', 'b']);
});

test('one line with no newline is one row', () => {
  assert.deepEqual(fold('ok', 5), { rows: ['ok'], hidden: 0 });
  assert.deepEqual(fold('', 5), { rows: [''], hidden: 0 });
});
