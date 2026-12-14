import assert from 'node:assert/strict';
import { test } from 'node:test';

import { changeLine, lineDiff, MAX_DIFF_LINES } from '../src/ui/diffpreview.js';

test('a one-line change is one added and one removed line', () => {
  const summary = lineDiff('a\nb\nc\n', 'a\nB\nc\n', 'src/a.ts');
  assert.equal(summary.added, 1);
  assert.equal(summary.removed, 1);
  assert.match(summary.text, /^--- a\/src\/a\.ts$/m);
  assert.match(summary.text, /^\+B$/m);
  assert.match(summary.text, /^-b$/m);
  // Unchanged context stays visible, so the change has somewhere to sit.
  assert.match(summary.text, /^ a$/m);
  assert.match(summary.text, /^ c$/m);
  assert.equal(changeLine(summary), '+1 -1');
});

test('identical content is reported as no change rather than an empty diff', () => {
  const summary = lineDiff('same\n', 'same\n', 'src/a.ts');
  assert.equal(summary.added, 0);
  assert.equal(summary.removed, 0);
  assert.equal(summary.text, '');
  assert.equal(changeLine(summary), 'no text change');
});

test('a file that does not exist yet is a creation, not a deletion of everything', () => {
  const summary = lineDiff(undefined, 'one\ntwo\n', 'src/new.ts');
  assert.equal(summary.removed, 0);
  assert.equal(summary.added, 2);
  assert.match(summary.text, /^--- \/dev\/null$/m);
  assert.match(summary.text, /^\+\+\+ b\/src\/new\.ts$/m);
});

test('a large file is summarised instead of diffed line by line', () => {
  const big = Array.from({ length: MAX_DIFF_LINES + 1 }, (_, index) => `line ${index}`).join('\n');
  const summary = lineDiff(big, `${big}\nextra`, 'big.txt');
  assert.equal(summary.tooLarge, true);
  assert.equal(summary.text, '');
  assert.match(changeLine(summary), /too large to diff/);
});
