/**
 * Fitting the key legend onto one row.
 *
 * The legend is the only place the shortcuts are always visible, so it must
 * not be a fixed string that gets clipped: at 80 columns the old footer cut
 * `Shift+Tab perms · Ctrl+B panel · Ctrl+T tool · Ctrl+Y copy · Ctrl+C quit`
 * and the `? help` hint went off the row entirely, which made the one key that
 * explains the rest the first thing to disappear. Keys are given in priority
 * order and admitted while they fit, so a narrow terminal shows fewer keys
 * rather than half of each.
 */

/** Separator between keys, as the interface draws it. */
export const KEY_SEP = ' · ';

/**
 * As many keys as fit in `width` columns, in the order given. An empty string
 * when not even the first one fits — better than a clipped fragment.
 */
export function fitKeys(keys: readonly string[], width: number): string {
  let out = '';
  for (const key of keys) {
    const candidate = out === '' ? key : `${out}${KEY_SEP}${key}`;
    if (candidate.length > width) break;
    out = candidate;
  }
  return out;
}
