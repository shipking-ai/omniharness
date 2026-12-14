/**
 * Tool row composition.
 *
 * Follows the two shapes OpenCode uses (MIT, anomalyco/opencode): a one-line
 * inline row with a fixed-width status column so descriptions align down the
 * page, and a block form for output, marked with a rule down its left edge
 * rather than boxed on all four sides — a full border around every tool
 * result turns a transcript into a stack of crates.
 */

import { clip } from './clip.js';

// Re-exported because callers of this module reach for it alongside the row
// helpers; the implementation lives in one place.
export { clip };

export type ToolStatus = 'running' | 'done' | 'error' | 'denied';

/**
 * Width of the status column. Every marker is padded to it, so the tool
 * descriptions start at the same column whatever happened to the call. The
 * markers were 'ok' (2), 'FAIL' (4) and '..' (2), which meant every failure
 * shunted its own description two columns right.
 */
// Five, not four: the longest marker is 'FAIL', and padding to its own
// length leaves no gap, so a failed call rendered as "FAIL$ go test ...".
// The extra column is the separator, which is why the head is not padded
// again on the other side.
export const STATUS_WIDTH = 5;

/** Plain-word status marker, padded to a fixed column. No glyphs. */
export function statusMarker(status: ToolStatus): string {
  switch (status) {
    case 'running': return '..'.padEnd(STATUS_WIDTH);
    case 'error': return 'FAIL'.padEnd(STATUS_WIDTH);
    case 'denied': return 'no'.padEnd(STATUS_WIDTH);
    default: return 'ok'.padEnd(STATUS_WIDTH);
  }
}

/**
 * The text beside the marker: a verb and its target, clipped to the room
 * actually left once the status column and the indent are accounted for.
 * Sizing this to the full width is what makes rows wrap and the column
 * collapse.
 */
/**
 * The glyph in front of a tool call, one column wide plus its gap.
 *
 * Shape, not hue, tells the kinds apart: an open circle reads a file, a filled
 * one changes it, `$` runs a command, `+-` reads a diff. A colour per tool was
 * the alternative and it made the transcript a paint chart — and the glyph
 * survives NO_COLOR, which the colour did not.
 */
export function toolIcon(tool: string): string {
  switch (tool) {
    case 'read_file': return '○';
    case 'write_file': return '●';
    case 'run_command': return '$';
    case 'git_diff': return '±';
    case 'semantic_search': return '◇';
    case 'index_workspace': return '▪';
    case 'update_todo': return '→';
    default: return '●';
  }
}

/** Columns the icon and its gap take at the start of a row. */
export const TOOL_ICON_WIDTH = 2;

/**
 * The state word at the end of a tool row. Short on purpose: it sits in a
 * right-hand column, and "running" there pushed the argument off the row.
 */
export function toolState(status: ToolStatus): string {
  switch (status) {
    case 'running': return 'run';
    case 'error': return 'FAIL';
    case 'denied': return 'no';
    default: return 'ok';
  }
}

export interface ToolRowParts {
  /** One-column glyph, without its gap. */
  icon: string;
  /** The verb, clipped only if the argument cannot fit at all. */
  verb: string;
  /** The argument, clipped to the room left on the row. */
  arg: string;
  /** Spaces that push the state word to the right edge. */
  pad: string;
  /** The state word: ok, run, FAIL or no. */
  state: string;
}

/**
 * One tool call as one row: icon, verb, argument, then the state.
 *
 * The gap between the state and the left-hand part is two columns, not the
 * rest of the row. Right-aligning the state put it sixty columns from the call
 * it described on a wide terminal, which reads as two columns of unrelated
 * text; a short row ends where it ends.
 */
export function toolRow(tool: string, verb: string, target: string, status: ToolStatus, width: number): ToolRowParts {
  const state = toolState(status);
  const flattened = target.replace(/\s+/g, ' ').trim();
  const room = Math.max(6, width - TOOL_ICON_WIDTH - state.length - 4);
  let verbText = verb;
  let argText = flattened;
  const head = verbText === '' ? argText : `${verbText} ${argText}`;
  if (head.length > room) {
    const roomForArg = Math.max(0, room - (verbText === '' ? 0 : verbText.length + 1));
    argText = roomForArg > 1 ? clip(argText, roomForArg) : '';
    if (argText === '' && verbText !== '') verbText = clip(verbText, room);
  }
  return { icon: toolIcon(tool), verb: verbText, arg: argText, pad: '  ', state };
}

export function toolHead(verb: string, target: string, width: number, reserve = 0): string {
  // `reserve` is room kept for something drawn after the head on the same
  // row — the collapse hint, today. Without it the hint pushed itself onto a
  // line of its own, which is worse than not showing it.
  const room = Math.max(8, width - STATUS_WIDTH - 2 - Math.max(0, reserve));
  if (target === '') return clip(verb, room);
  const head = `${verb} ${target}`;
  return clip(head, room);
}


