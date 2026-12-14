/**
 * Data shaping for the saved-session list.
 *
 * The list has to answer three questions about a snapshot the user is about to
 * open: when did it run, how did it end, and what did it cost. Two of those
 * are not in every snapshot — they were added later — so a row carries only
 * what the file actually recorded. A missing cost shows nothing; it must never
 * render as "$0", which reads as "this session was free".
 */

import { clip } from './clip.js';
import { relativeTime } from './home.js';
import { formatCost } from './sidebar.js';

export interface SessionFacts {
  name: string;
  /** When the snapshot was saved, as the ISO string the store wrote. */
  savedAt?: string;
  /** The state the turn ended in, when the snapshot recorded one. */
  state?: string;
  /** Spend the gateway measured for the session; absent when never measured. */
  costUSD?: number;
}

export interface SessionRow {
  name: string;
  /** Age of the snapshot, e.g. "2h ago"; empty when it has no usable time. */
  when: string;
  /** The recorded state word; empty when the snapshot has none. */
  state: string;
  /** The measured spend; empty when the snapshot has none. */
  cost: string;
}

/** Gap between the parts of a row, in columns. */
export const COLUMN_SEP = ' · ';
const SEP_WIDTH = COLUMN_SEP.length;
/** Room the name keeps before a column is dropped rather than squeezed. */
const MIN_NAME = 6;

/**
 * The rows to show, newest first is the caller's job — this keeps the order it
 * is given, caps the count, and makes every row fit `width`.
 *
 * On a narrow terminal a column is dropped rather than wrapped or clipped: a
 * cost cut to "…" says less than no cost at all. Cost goes first, then state,
 * then when, so the name always survives.
 */
export function sessionRows(
  items: readonly SessionFacts[],
  limit: number,
  width: number,
  now: number = Date.now(),
): SessionRow[] {
  const rows: SessionRow[] = items.slice(0, Math.max(0, limit)).map((item) => ({
    name: item.name,
    when: item.savedAt ? relativeTime(item.savedAt, now) : '',
    state: item.state ?? '',
    cost: item.costUSD !== undefined && item.costUSD > 0 ? formatCost(item.costUSD) : '',
  }));
  if (rows.length === 0) return [];

  const widest = (pick: (row: SessionRow) => string): number =>
    rows.reduce((max, row) => Math.max(max, [...pick(row)].length), 0);

  let whenWidth = widest((row) => row.when);
  let stateWidth = widest((row) => row.state);
  let costWidth = widest((row) => row.cost);

  const needed = (): number =>
    whenWidth + stateWidth + costWidth
    + (whenWidth > 0 ? SEP_WIDTH : 0)
    + (stateWidth > 0 ? SEP_WIDTH : 0)
    + (costWidth > 0 ? SEP_WIDTH : 0)
    + MIN_NAME;

  if (needed() > width && costWidth > 0) costWidth = 0;
  if (needed() > width && stateWidth > 0) stateWidth = 0;
  if (needed() > width && whenWidth > 0) whenWidth = 0;

  const fixed = whenWidth + stateWidth + costWidth
    + (whenWidth > 0 ? SEP_WIDTH : 0)
    + (stateWidth > 0 ? SEP_WIDTH : 0)
    + (costWidth > 0 ? SEP_WIDTH : 0);
  const nameWidth = Math.max(1, width - fixed);

  return rows.map((row) => ({
    name: clip(row.name, nameWidth),
    when: whenWidth > 0 ? clip(row.when, whenWidth) : '',
    state: stateWidth > 0 ? clip(row.state, stateWidth) : '',
    cost: costWidth > 0 ? clip(row.cost, costWidth) : '',
  }));
}

/**
 * The line under the list, naming the selected session and the two ways back
 * to it. The command is the one this interface answers, not a CLI flag that
 * does not exist for snapshots.
 */
export function resumeHint(name: string): string {
  return `enter resumes ${name} · /sessions reopens this list`;
}
