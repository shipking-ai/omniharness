import assert from 'node:assert/strict';
import { test } from 'node:test';

import { fitKeys, KEY_SEP } from '../src/ui/legend.js';

test('a legend that fits is left whole', () => {
  const keys = ['Ctrl+O models', 'Ctrl+E mode', '? help'];
  assert.equal(fitKeys(keys, 80), keys.join(KEY_SEP));
});

test('a narrow row drops whole keys from the end instead of cutting one in half', () => {
  const keys = ['Ctrl+O models', 'Ctrl+E mode', 'Shift+Tab perms', '? help'];
  const out = fitKeys(keys, 30);
  assert.equal(out, 'Ctrl+O models · Ctrl+E mode');
  assert.ok(out.length <= 30);
  assert.ok(!out.endsWith('·'));
});

test('the highest-priority key survives every width, and nothing overruns', () => {
  const keys = ['Enter send', '? help', 'Ctrl+E mode', 'Ctrl+B panel', 'Ctrl+A sessions', 'Ctrl+T expand'];
  for (const width of [4, 9, 10, 12, 20, 40, 74, 120]) {
    const out = fitKeys(keys, width);
    assert.ok(out.length <= width, `${out.length} columns in ${width}`);
    // Below the length of the first key there is no legend, not a stub of one;
    // at or above it the first key is never the one dropped.
    if (width >= 'Enter send'.length) {
      assert.ok(out.startsWith('Enter send'), `width ${width} lost the first key: ${out}`);
    } else {
      assert.equal(out, '', `width ${width} produced a fragment: ${out}`);
    }
  }
  // At a width where the help key fits beside the first, it must be there: it
  // was the key that fell off the old fixed footer first.
  assert.match(fitKeys(keys, 30), /\? help/);
});

test('a width too small for one key gives nothing rather than a fragment', () => {
  assert.equal(fitKeys(['Ctrl+O models'], 4), '');
});
