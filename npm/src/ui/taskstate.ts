/**
 * What the run is actually doing, in one place.
 *
 * The footer used to work this out inline — `busy && currentTool ? phaseFor(tool)
 * : busy ? 'working' : 'ready'` — and never read the engine's TaskStatus at all.
 * Two words had to carry seven states, so a failed turn said "ready" and a wait
 * on the approval gate said "working". The engine already distinguishes idle,
 * planning, running, waiting, completed, failed and cancelled; this module turns
 * that, plus the tool in flight, into the words the interface shows.
 *
 * `verifying` is the checks and the read-back: run_command and git_diff are the
 * two calls the work discipline uses to prove a change, and calling them "tool
 * running" hid the part of the loop the reader most wants to see. `repairing` is
 * narrower still: an edit made *because* the previous tool failed. An ordinary
 * edit is not a repair, and saying so would claim a failure that did not happen.
 */

import type { TaskStatus } from '../types/index.js';

/** The words the footer may show. Nothing else describes a run. */
export type RunState =
  | 'ready'
  | 'thinking'
  | 'tool running'
  | 'waiting for approval'
  | 'verifying'
  | 'repairing'
  | 'done'
  | 'failed'
  | 'cancelled';

export interface RunStateInput {
  /** The engine's own status for the task. */
  status: TaskStatus;
  /** A run is in flight. Lags the engine by one render, so it never decides a terminal state. */
  busy: boolean;
  /** The tool running now, when the engine has said. */
  tool?: string;
  /** The approval panel is open and the run is blocked on a human. */
  awaitingApproval: boolean;
  /** The last finished tool failed, so an edit now is a repair. */
  lastToolFailed?: boolean;
}

/**
 * Every state, and the word for it. Written out rather than derived from the
 * type so a new state cannot arrive with an empty label.
 */
const LABELS: Record<RunState, string> = {
  ready: 'ready',
  thinking: 'thinking',
  'tool running': 'tool running',
  'waiting for approval': 'waiting for approval',
  verifying: 'verifying',
  repairing: 'repairing',
  done: 'done',
  failed: 'failed',
  cancelled: 'cancelled',
};

/** The display word for a state. One of the nine above, always. */
export function stateLabel(state: RunState): string {
  return LABELS[state];
}

/** The two tools that prove a change: the project's checks, and the diff read back. */
function isCheck(tool: string | undefined): boolean {
  return tool === 'run_command' || tool === 'git_diff';
}

/**
 * The state to show. Order matters, and each step is a decision:
 *
 *  1. An open approval is the truth: the tool is blocked, not running.
 *  2. A terminal status comes from the engine and outranks the busy flag, which
 *     is still true on the frame where a run has just finished.
 *  3. A tool in flight, classified as a check, a repair, or plain work.
 *  4. The engine's own `waiting` state, before the panel has been drawn.
 *  5. A run with no tool yet is waiting on the model.
 *  6. Otherwise the session is quiet: `ready`.
 */
export function runState(input: RunStateInput): RunState {
  if (input.awaitingApproval) return 'waiting for approval';

  switch (input.status) {
    case 'completed': return 'done';
    case 'failed': return 'failed';
    case 'cancelled': return 'cancelled';
    default: break;
  }

  if (input.tool !== undefined && input.tool !== '') {
    if (isCheck(input.tool)) return 'verifying';
    if (input.tool === 'write_file' && input.lastToolFailed === true) return 'repairing';
    return 'tool running';
  }

  if (input.status === 'waiting') return 'waiting for approval';
  if (input.busy) return 'thinking';
  return 'ready';
}

/**
 * The phrases the footer already used for each tool, kept as they were: they
 * named the work, and nobody had complained about them.
 */
const TOOL_LINES: Record<string, string> = {
  read_file: 'reading files',
  write_file: 'editing files',
  run_command: 'running the project checks',
  semantic_search: 'searching the workspace',
  index_workspace: 'indexing the workspace',
  update_todo: 'updating the plan',
  start_preview: 'starting preview',
  write_memory: 'remembering',
  git_diff: 'reading back the change',
  attach: 'attaching files',
};

/**
 * A short line of what is happening, beside the state word and the tool name.
 * Empty when there is nothing to say: a settled run that keeps describing
 * itself reads as a run that has not settled.
 */
export function doingLine(input: RunStateInput): string {
  switch (runState(input)) {
    case 'ready':
    case 'done':
    case 'failed':
    case 'cancelled':
      return '';
    case 'thinking':
      return 'waiting for the model';
    case 'waiting for approval':
      return 'review the call below';
    case 'repairing':
      return 'fixing what the check found';
    case 'verifying':
      // Two different jobs behind one word, so the line says which one.
      return input.tool === 'git_diff' ? 'reading back the change' : 'running the project checks';
    case 'tool running':
      return TOOL_LINES[input.tool ?? ''] ?? 'running a tool';
    default:
      return '';
  }
}
