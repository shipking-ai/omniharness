/**
 * A line diff for the approval panel.
 *
 * Before a tool call that needs a human, the panel has to show what would
 * change, not a JSON blob. The engine hands over the file's current content
 * and the content the call would write; this turns the pair into the unified
 * diff shape `parseDiff` already understands, so the panel colours it with the
 * same renderer the transcript uses for `git diff` output.
 *
 * Longest-common-subsequence, capped. A file too large to diff in a
 * millisecond is reported as such rather than stalling the panel: the number
 * of changed lines is still worth knowing, and a frozen screen is not.
 */

/** Above this many lines on either side the diff is summarised, not computed. */
export const MAX_DIFF_LINES = 400;

export interface DiffSummary {
  /** Unified-diff text, ready for `diffSegments`. Empty when nothing changed. */
  text: string;
  added: number;
  removed: number;
  /** True when the inputs were too large to diff line by line. */
  tooLarge: boolean;
}

/** Split into lines, dropping the single trailing empty element a final newline leaves. */
function toLines(text: string): string[] {
  if (text === '') return [];
  const lines = text.split('\n');
  if (lines.length > 1 && lines[lines.length - 1] === '') lines.pop();
  return lines;
}

/**
 * Longest-common-subsequence table over two line arrays. Returns the matched
 * index pairs in order, which is enough to walk both sides and mark the rest.
 */
function lcs(a: readonly string[], b: readonly string[]): Array<[number, number]> {
  const table: number[][] = Array.from({ length: a.length + 1 }, () => new Array<number>(b.length + 1).fill(0));
  for (let i = a.length - 1; i >= 0; i -= 1) {
    for (let j = b.length - 1; j >= 0; j -= 1) {
      table[i]![j] = a[i] === b[j] ? table[i + 1]![j + 1]! + 1 : Math.max(table[i + 1]![j]!, table[i]![j + 1]!);
    }
  }
  const pairs: Array<[number, number]> = [];
  let i = 0;
  let j = 0;
  while (i < a.length && j < b.length) {
    if (a[i] === b[j]) { pairs.push([i, j]); i += 1; j += 1; }
    else if (table[i + 1]![j]! >= table[i]![j + 1]!) i += 1;
    else j += 1;
  }
  return pairs;
}

/**
 * The diff of `before` → `after`, labelled `path`.
 *
 * `before` is undefined for a file that does not exist yet, which renders as
 * the `/dev/null` form every diff tool uses for a creation.
 */
export function lineDiff(before: string | undefined, after: string, path: string): DiffSummary {
  const oldLines = toLines(before ?? '');
  const newLines = toLines(after);

  if (oldLines.length > MAX_DIFF_LINES || newLines.length > MAX_DIFF_LINES) {
    return { text: '', added: newLines.length, removed: oldLines.length, tooLarge: true };
  }

  const pairs = lcs(oldLines, newLines);
  const body: string[] = [];
  let added = 0;
  let removed = 0;
  let ai = 0;
  let bi = 0;
  for (const [mi, mj] of [...pairs, [oldLines.length, newLines.length] as [number, number]]) {
    for (; ai < mi; ai += 1) { body.push(`-${oldLines[ai] ?? ''}`); removed += 1; }
    for (; bi < mj; bi += 1) { body.push(`+${newLines[bi] ?? ''}`); added += 1; }
    if (mi < oldLines.length) { body.push(` ${oldLines[mi] ?? ''}`); ai += 1; bi += 1; }
  }

  // No change means no diff, even though the walk above still emitted the
  // file's unchanged lines as context: a panel showing "no text change" above
  // a copy of the file reads as if something happened.
  if (added === 0 && removed === 0) return { text: '', added: 0, removed: 0, tooLarge: false };

  // No `@@` hunk header: the panel already says which file this is and how
  // many lines changed, and diff.ts prefixes a hunk marker with '@ ', which
  // drew as "@ @@ -1,3 +1,3 @@" — a row of punctuation saying nothing twice.
  const from = before === undefined ? '/dev/null' : `a/${path}`;
  const header = [`--- ${from}`, `+++ b/${path}`];
  return { text: [...header, ...body].join('\n'), added, removed, tooLarge: false };
}

/** One line for the panel header: `+4 -1`, or the reason there is no diff. */
export function changeLine(summary: DiffSummary): string {
  if (summary.tooLarge) return 'file too large to diff — the write replaces it';
  if (summary.added === 0 && summary.removed === 0) return 'no text change';
  return `+${summary.added} -${summary.removed}`;
}
