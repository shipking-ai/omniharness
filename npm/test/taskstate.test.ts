import assert from 'node:assert/strict';
import { test } from 'node:test';

import { doingLine, runState, stateLabel, type RunState, type RunStateInput } from '../src/ui/taskstate.js';

// The footer used to guess its own word — `busy ? 'working' : 'ready'` — and
// never read the engine's TaskStatus at all, so a failed turn said "ready".
// These are the words the interface is allowed to use, in the order a run
// moves through them.
const STATES: readonly RunState[] = [
  'ready', 'thinking', 'tool running', 'waiting for approval',
  'verifying', 'repairing', 'done', 'failed', 'cancelled',
];

const idle: RunStateInput = { status: 'idle', busy: false, awaitingApproval: false };
const running: RunStateInput = { status: 'running', busy: true, awaitingApproval: false };

test('the state words are exactly the ones the interface shows', () => {
  for (const state of STATES) {
    assert.equal(stateLabel(state), state, `stateLabel(${state}) invented a different word`);
  }
  // The words the old footer used instead of a real state must not come back:
  // 'working' hid whether the model, a tool or an approval was the holdup.
  for (const state of STATES) {
    assert.doesNotMatch(stateLabel(state), /working|ready\b.*run|complete/, `stateLabel(${state}) is not one of the agreed words`);
  }
  assert.equal(new Set(STATES).size, STATES.length, 'the state list has a duplicate');
});

test('an open approval outranks a running tool', () => {
  // The tool is blocked inside the approval gate; calling it "tool running"
  // describes the thing that is not happening.
  assert.equal(
    runState({ ...running, tool: 'run_command', awaitingApproval: true }),
    'waiting for approval',
  );
  assert.equal(
    runState({ status: 'completed', busy: true, tool: 'write_file', awaitingApproval: true }),
    'waiting for approval',
  );
});

test('verifying is the checks and the read-back, not every command', () => {
  for (const tool of ['run_command', 'git_diff']) {
    assert.equal(runState({ ...running, tool }), 'verifying', `${tool} runs a check and should read as verifying`);
  }
  for (const tool of ['read_file', 'write_file', 'semantic_search', 'update_todo', 'index_workspace']) {
    assert.equal(runState({ ...running, tool }), 'tool running', `${tool} is not a check`);
  }
});

test('repairing means a check failed and the agent is editing again', () => {
  // write_file on its own is the plan working: 'repairing' would claim a
  // failure that did not happen.
  assert.equal(runState({ ...running, tool: 'write_file' }), 'tool running');
  assert.equal(runState({ ...running, tool: 'write_file', lastToolFailed: false }), 'tool running');
  // After a failed check it is a repair, and only for an edit.
  assert.equal(runState({ ...running, tool: 'write_file', lastToolFailed: true }), 'repairing');
  assert.equal(runState({ ...running, tool: 'read_file', lastToolFailed: true }), 'tool running');
});

test('done, failed and cancelled come from the engine, not from the busy flag', () => {
  // The busy flag lags the engine by one render: it is still true on the frame
  // where the run has just finished. Reading it first is what made a failed
  // turn show "working" and then "ready".
  for (const [status, want] of [['completed', 'done'], ['failed', 'failed'], ['cancelled', 'cancelled']] as const) {
    assert.equal(runState({ ...idle, status }), want, `${status} reads as ${want} when idle`);
    assert.equal(runState({ ...idle, status, busy: true }), want, `${status} reads as ${want} even while busy is still set`);
  }
});

test('a run with no tool yet is thinking; a quiet session is ready', () => {
  assert.equal(runState(idle), 'ready');
  assert.equal(runState({ ...idle, status: 'planning' }), 'ready');
  assert.equal(runState({ ...idle, status: 'planning', busy: true }), 'thinking');
  assert.equal(runState({ ...idle, status: 'running', busy: true }), 'thinking');
  // The engine's own waiting state is the approval gate, even before the
  // panel has been drawn.
  assert.equal(runState({ ...idle, status: 'waiting' }), 'waiting for approval');
});

test('a settled run says nothing about what it is doing', () => {
  assert.equal(doingLine(idle), '', 'a ready session has no activity to describe');
  assert.equal(doingLine({ ...idle, status: 'completed' }), '');
  assert.equal(doingLine({ ...idle, status: 'failed' }), '');
  assert.equal(doingLine({ ...idle, status: 'cancelled' }), '');
});

test('a running turn describes what it is doing', () => {
  assert.ok(doingLine({ ...running }).length > 0, 'thinking has no description');
  assert.ok(doingLine({ ...running, tool: 'read_file' }).length > 0, 'a tool call has no description');
  assert.ok(doingLine({ ...running, awaitingApproval: true }).length > 0, 'an approval has no description');
});

test('the description matches the state it belongs to', () => {
  // The per-tool phrases the footer already used are kept: they were right.
  assert.equal(doingLine({ ...running, tool: 'read_file' }), 'reading files');
  assert.equal(doingLine({ ...running, tool: 'semantic_search' }), 'searching the workspace');
  // Verifying is two different jobs, and the line should say which.
  const checks = doingLine({ ...running, tool: 'run_command' });
  const readBack = doingLine({ ...running, tool: 'git_diff' });
  assert.match(checks, /check/, `"${checks}" does not name the checks it is running`);
  assert.match(readBack, /read/, `"${readBack}" does not say it is reading the change back`);
  assert.notEqual(checks, readBack, 'the two verifying tools read the same');
  assert.match(doingLine({ ...running, tool: 'write_file', lastToolFailed: true }), /fix/, 'a repair does not say what it is fixing');
  assert.ok(doingLine({ ...running, awaitingApproval: true }).length > 0);
});
