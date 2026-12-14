/**
 * Folding long tool output into a few rows.
 *
 * A tool's output is worth seeing at both ends: the first line says what the
 * command was doing, and the last line says how it ended — a test runner
 * prints its reasoning there, and a build prints "0 errors" there. The old
 * renderer kept the first fourteen rows and threw the rest away, so a failing
 * check scrolled past as a run of passing noise with no verdict under it.
 *
 * So the fold keeps the head, the tail, and counts what it left out. Nothing
 * is invented: `hidden + shown` is always the number of lines in the input.
 */

/** How many rows the marker itself takes; kept out of the content count. */
const MARKER_ROWS = 1;
/** Fewer than this and there is no room for a head, a marker and a tail. */
const MIN_BUDGET = MARKER_ROWS + 2;

export interface FoldedText {
  /** Rows to draw, marker included. Never more than the budget. */
  rows: string[];
  /** Lines of the input that are not on screen. */
  hidden: number;
}

/**
 * The row that stands in for the lines left out. It names the key, because a
 * folded block with no way to see the rest is a dead end.
 */
export const FOLD_MARK = (hidden: number): string =>
  `… ${hidden} line${hidden === 1 ? '' : 's'} hidden · Ctrl+T shows all`;

/**
 * Fold `text` to at most `budget` rows, keeping its first and last lines.
 *
 * A budget below three is raised to three: two lines cannot show a head, a
 * marker and a tail, and dropping either end is the bug this exists to fix.
 */
export function fold(text: string, budget: number): FoldedText {
  const lines = splitLines(text);
  const room = Math.max(MIN_BUDGET, Math.floor(Number.isFinite(budget) ? budget : MIN_BUDGET));

  if (lines.length <= room) return { rows: lines, hidden: 0 };

  const tailCount = room - MARKER_ROWS - 1;
  const hidden = lines.length - (1 + tailCount);
  return {
    rows: [lines[0]!, FOLD_MARK(hidden), ...lines.slice(lines.length - tailCount)],
    hidden,
  };
}

/**
 * The same fold over rows that are not plain text — a diff, already wrapped
 * into styled segments. The caller places the marker itself, between the head
 * and the tail, so the marker can carry that caller's styling.
 */
export function foldRows<T>(rows: readonly T[], budget: number): { rows: T[]; hidden: number } {
  const room = Math.max(MIN_BUDGET, Math.floor(Number.isFinite(budget) ? budget : MIN_BUDGET));
  if (rows.length <= room) return { rows: [...rows], hidden: 0 };
  const tailCount = room - MARKER_ROWS - 1;
  return {
    rows: [rows[0]!, ...rows.slice(rows.length - tailCount)],
    hidden: rows.length - (1 + tailCount),
  };
}

/**
 * Split on newlines and drop the one empty element a trailing newline leaves
 * behind. Command output nearly always ends in a newline; without this the
 * fold spends its last row on a blank line and the exit status goes unseen.
 */
function splitLines(text: string): string[] {
  if (text === '') return [''];
  const lines = text.split('\n');
  if (lines.length > 1 && lines[lines.length - 1] === '') lines.pop();
  return lines.length > 0 ? lines : [''];
}
