// The harness UI.
//
// No bundler, no CDN, no dependency. `omniharness serve` embeds this file in
// the binary and serves it from the same origin as the API, so the whole thing
// works on a laptop with no network — which is the point of a local-first
// harness. Nothing on the page moves except the status spinner: the terminal
// frame is one accent and no boxes, and this page follows it.

// ── The harness client ──────────────────────────────────────────────────
// The vocabulary is the one in docs/ux-states.md: nine state words, one status
// line, one place that decides what the run is doing.

const STATE_WORDS = ['ready', 'thinking', 'tool running', 'waiting for approval',
  'verifying', 'repairing', 'done', 'failed', 'cancelled'];

// Tools that prove a change: the project's checks, and the read-back.
const CHECK_TOOLS = new Set(['run_command', 'git_diff']);

const state = {
  events: [],
  blocks: [],
  approvals: [],
  taskId: '',
  sessionId: '',
  sessionTitle: '',
  running: false,
  startedAt: 0,
  finalState: '',
  costUsd: 0,
  tokensIn: 0,
  tokensOut: 0,
  currentTool: '',
  lastToolFailed: false,
  expanded: new Set(),
  lastSeq: 0,
  gaps: 0,
  follow: true,
};

const $ = (id) => document.getElementById(id);
const api = (path, options) => fetch(path, Object.assign({ headers: { 'Content-Type': 'application/json' } }, options));

// ── One status line ──────────────────────────────────────────────────────

/** The state word for what is happening now. Nothing else describes the run. */
function runState() {
  if (state.approvals.length > 0) return 'waiting for approval';
  if (state.running) {
    if (state.currentTool) {
      if (CHECK_TOOLS.has(state.currentTool)) return 'verifying';
      if (state.currentTool === 'write_file' && state.lastToolFailed) return 'repairing';
      return 'tool running';
    }
    return 'thinking';
  }
  if (state.finalState) return state.finalState;
  return 'ready';
}

/** A short line of what the state means for the person reading it. */
function doingLine() {
  switch (runState()) {
    case 'thinking': return 'waiting for the model';
    case 'waiting for approval': return 'review the call below';
    case 'repairing': return 'fixing what the check found';
    case 'verifying': return state.currentTool === 'git_diff' ? 'reading back the change' : 'running the project checks';
    case 'tool running': return state.currentTool;
    default: return '';
  }
}

function elapsed() {
  if (!state.running || !state.startedAt) return '';
  const ms = Math.max(0, Date.now() - state.startedAt);
  if (ms < 1000) return `${ms}ms`;
  const s = Math.floor(ms / 1000);
  if (s < 60) return `${s}s`;
  return `${Math.floor(s / 60)}m${String(s % 60).padStart(2, '0')}s`;
}

function money(usd) {
  if (!(usd > 0)) return '';
  return usd < 0.01 ? `$${usd.toFixed(4)}` : `$${usd.toFixed(2)}`;
}

/** A figure nobody measured is absent, never zero. */
function renderStatus() {
  const word = runState();
  const status = $('status');
  status.dataset.state = word;
  // One live element while a run is in flight, gone the moment it settles.
  $('spin').hidden = !state.running;
  $('state-word').textContent = word;
  const facts = [];
  const doing = doingLine();
  if (doing && doing !== word) facts.push(doing);
  const t = elapsed();
  if (t) facts.push(t);
  const c = money(state.costUsd);
  if (c) facts.push(c);
  if (state.tokensIn > 0) facts.push(`${compact(state.tokensIn)} in`);
  if (state.tokensOut > 0) facts.push(`${compact(state.tokensOut)} out`);
  $('state-facts').textContent = facts.length ? '· ' + facts.join(' · ') : '';
}

function compact(n) {
  if (n < 1000) return String(n);
  if (n < 1e6) return `${(n / 1000).toFixed(n < 10000 ? 1 : 0)}k`;
  return `${(n / 1e6).toFixed(1)}M`;
}

// ── Event blocks: one tool call, one block ───────────────────────────────

const MARK = {
  'task.started': '>', 'task.completed': 'ok', 'task.failed': 'FAIL', 'task.cancelled': 'FAIL',
  'strategy.selected': '-', 'agent.created': '-', 'agent.updated': '..', 'agent.completed': 'ok',
  'agent.failed': 'FAIL', 'model.requested': '..', 'model.responded': 'ok', 'model.failed': 'FAIL',
  'tool.requested': '..', 'tool.started': '..', 'tool.completed': 'ok', 'tool.failed': 'FAIL',
  'approval.requested': '>', 'approval.granted': 'ok', 'approval.denied': 'FAIL',
  'evaluation.completed': 'ok', 'repair.started': '..', 'repair.completed': 'ok',
  'budget.exceeded': 'FAIL', 'session.started': '-',
};

function toneOf(type) {
  if (type.endsWith('.failed') || type.endsWith('.cancelled') || type.endsWith('.denied') || type === 'budget.exceeded') return 'bad';
  if (type.startsWith('approval') || type.startsWith('repair')) return 'warn';
  if (type.endsWith('.completed') || type.endsWith('.responded') || type.endsWith('.granted')) return 'ok';
  if (type.endsWith('.requested') || type.endsWith('.updated') || type.endsWith('.started')) return 'busy';
  return '';
}

function summarise(e) {
  const d = e.data || {};
  if (d.message) return d.message;
  if (d.error) return d.error;
  if (d.model) return d.model + (d.tokensOut ? ` · ${d.tokensOut} out` : '');
  if (d.tool) return d.tool;
  if (d.strategy) return d.strategy + (d.reason ? ` · ${d.reason}` : '');
  if (d.outcome) return `${d.evaluator || 'evaluator'} · ${d.outcome}`;
  if (d.prompt) return d.prompt;
  if (d.title) return d.title;
  if (d.status) return d.status;
  return '';
}

function clockOf(e) {
  const t = e.time ? new Date(e.time) : new Date();
  return isNaN(t) ? '' : t.toTimeString().slice(0, 8);
}

/**
 * Group the events into blocks. A tool call and everything that happens to it
 * become one block, because four rows per call turns a run into a log file.
 */
function buildBlocks() {
  const out = [];
  let open = null;
  state.events.forEach((e, index) => {
    const type = e.type;
    const d = e.data || {};
    if (type === 'tool.requested') {
      open = { kind: 'tool', key: `t${index}`, tool: d.tool || 'tool', target: targetOf(d), status: 'running', output: '', meta: '' };
      out.push(open);
      return;
    }
    if (open && (type === 'tool.started' || type === 'tool.completed' || type === 'tool.failed')) {
      if (type === 'tool.completed') { open.status = 'ok'; open.output = d.output || open.output; }
      if (type === 'tool.failed') { open.status = 'failed'; open.output = d.error || d.output || open.output; }
      if (d.duration) open.meta = durationOf(d.duration);
      if (type !== 'tool.started') open = null;
      return;
    }
    if (open && type === 'observation.created') {
      if (!open.output) open.output = d.summary || '';
      return;
    }
    open = null;
    // The card below says all of this, in order, with the answers. A row that
    // repeats it is a second status area for the same question.
    if (type === 'approval.requested') return;
    out.push({ kind: 'event', key: `e${index}`, type, text: summarise(e), time: clockOf(e), tone: toneOf(type) });
  });
  return out;
}

/** What a tool call is aimed at, from the tool's own arguments. */
function targetOf(d) {
  if (typeof d.command === 'string' && d.command) return `$ ${d.command}`;
  if (typeof d.path === 'string' && d.path) return d.path;
  if (typeof d.input === 'string' && d.input) return d.input;
  return '';
}

function durationOf(ns) {
  // Go time.Duration serialises as nanoseconds.
  const ms = Number(ns) / 1e6;
  if (!isFinite(ms) || ms <= 0) return '';
  return ms < 1000 ? `${Math.round(ms)}ms` : `${(ms / 1000).toFixed(1)}s`;
}

// ── Rendering ────────────────────────────────────────────────────────────

const FOLD_ROWS = 3;

/** One small glyph marks a call; the tool name says which one it was. */
const TOOL_ICON = { run_command: '$', write_file: '+', git_diff: '~' };
const TOOL_STATE = { ok: 'ok', failed: 'FAIL', running: 'run' };

/** Fold text to a few rows, keeping the first and the last. */
function foldLines(text, budget) {
  const lines = text.replace(/\n$/, '').split('\n');
  const room = Math.max(3, budget);
  if (lines.length <= room) return { lines, hidden: 0 };
  const tail = room - 2;
  return { lines: [lines[0], null, ...lines.slice(lines.length - tail)], hidden: lines.length - 1 - tail };
}

function looksLikeDiff(text) {
  return /^(---|\+\+\+) /m.test(text) || /^[+-][^+-]/m.test(text);
}

function outputEl(text, expanded) {
  const pre = document.createElement('pre');
  pre.className = expanded ? 'tool-out expanded' : 'tool-out';
  const folded = expanded ? { lines: text.replace(/\n$/, '').split('\n'), hidden: 0 } : foldLines(text, FOLD_ROWS);
  const diff = looksLikeDiff(text);
  for (const line of folded.lines) {
    const span = document.createElement('span');
    if (line === null) {
      span.className = 'fold';
      span.textContent = `… ${folded.hidden} line${folded.hidden === 1 ? '' : 's'} hidden — expand to read`;
    } else {
      if (diff) {
        // Only real changes are coloured: a file header or a hunk marker is
        // context, and painting `---` red claims a removal that did not happen.
        const header = line.startsWith('--- ') || line.startsWith('+++ ') || line.startsWith('@@');
        if (header) span.className = 'fold';
        else if (line.startsWith('+')) span.className = 'ln-add';
        else if (line.startsWith('-')) span.className = 'ln-del';
      }
      span.textContent = line;
    }
    pre.append(span, document.createTextNode('\n'));
  }
  // Expanded output scrolls inside the card (max-height in CSS) rather than
  // being cut: the whole point of expanding is to see the rest.
  return pre;
}

function toolEl(block) {
  const card = document.createElement('article');
  card.className = 'tool';
  card.dataset.status = block.status;

  const head = document.createElement('div');
  head.className = 'tool-head';
  const icon = document.createElement('span');
  icon.className = 'tool-icon';
  icon.textContent = TOOL_ICON[block.tool] || '\u2022';
  icon.setAttribute('aria-hidden', 'true');
  const name = document.createElement('span');
  name.className = 'tool-name';
  name.textContent = block.tool;
  head.append(icon, name);
  if (block.target) {
    const target = document.createElement('span');
    target.className = 'tool-target';
    target.textContent = block.target;
    target.title = block.target;
    head.append(target);
  }
  const stateWord = document.createElement('span');
  stateWord.className = 'tool-state';
  stateWord.textContent = TOOL_STATE[block.status] || 'run';
  head.append(stateWord);
  if (block.meta) head.title = block.meta;
  if (block.output) {
    const expanded = state.expanded.has(block.key);
    const toggle = document.createElement('button');
    toggle.className = 'tool-toggle';
    toggle.type = 'button';
    toggle.textContent = expanded ? 'collapse' : 'expand';
    toggle.setAttribute('aria-expanded', String(expanded));
    toggle.onclick = () => {
      if (expanded) state.expanded.delete(block.key);
      else state.expanded.add(block.key);
      render();
    };
    head.append(toggle);
  }
  card.append(head);
  if (block.output) card.append(outputEl(block.output, state.expanded.has(block.key)));
  return card;
}

/** Your words: the prompt, marked in the gutter, in the brighter ink. */
function youEl(block) {
  const row = document.createElement('div');
  row.className = 'msg you';
  const body = document.createElement('div');
  body.className = 'msg-body';
  body.textContent = block.text;
  row.append(body);
  return row;
}

function eventEl(block) {
  if (block.type === 'task.started' && block.text) return youEl(block);
  const row = document.createElement('div');
  row.className = 'ev ' + block.tone;
  for (const [cls, text] of [['ev-t', block.time], ['ev-m', MARK[block.type] || '-'], ['ev-d', block.text]]) {
    const cell = document.createElement('span');
    cell.className = cls;
    cell.textContent = text;
    row.append(cell);
  }
  return row;
}

function render() {
  const stream = $('stream');
  const blocks = buildBlocks();
  state.blocks = blocks;
  const has = blocks.length > 0;
  $('empty').hidden = has;
  stream.hidden = !has;
  stream.textContent = '';
  for (const block of blocks) stream.append(block.kind === 'tool' ? toolEl(block) : eventEl(block));
  renderStatus();
  if (state.follow) {
    const scroll = $('scroll');
    scroll.scrollTop = scroll.scrollHeight;
  }
}

// ── Approvals ────────────────────────────────────────────────────────────

function diffLines(before, after) {
  const a = (before || '').replace(/\n$/, '').split('\n');
  const b = (after || '').replace(/\n$/, '').split('\n');
  if (a.length > 400 || b.length > 400) return null;
  const table = Array.from({ length: a.length + 1 }, () => new Array(b.length + 1).fill(0));
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      table[i][j] = a[i] === b[j] ? table[i + 1][j + 1] + 1 : Math.max(table[i + 1][j], table[i][j + 1]);
    }
  }
  const out = [];
  let i = 0, j = 0;
  while (i < a.length && j < b.length) {
    if (a[i] === b[j]) { out.push([' ', a[i]]); i++; j++; }
    else if (table[i + 1][j] >= table[i][j + 1]) { out.push(['-', a[i]]); i++; }
    else { out.push(['+', b[j]]); j++; }
  }
  for (; i < a.length; i++) out.push(['-', a[i]]);
  for (; j < b.length; j++) out.push(['+', b[j]]);
  return out;
}

function approvalEl(a) {
  const card = document.createElement('section');
  card.className = 'approval';
  card.setAttribute('aria-label', 'approval needed');

  const top = document.createElement('div');
  top.className = 'approval-top';
  const word = document.createElement('span');
  word.className = 'approval-state';
  word.textContent = 'waiting for approval';
  const tool = document.createElement('span');
  tool.className = 'approval-tool';
  tool.textContent = a.tool || 'this task';
  const risk = document.createElement('span');
  risk.className = 'approval-risk';
  risk.textContent = (a.risk || 'unknown') + ' risk';
  top.append(word, tool, risk);
  card.append(top);

  const row = (label, value, mono) => {
    const line = document.createElement('div');
    line.className = 'approval-row';
    const k = document.createElement('span');
    k.className = 'approval-k';
    k.textContent = label;
    const v = document.createElement('span');
    v.className = 'approval-v';
    if (mono) {
      const code = document.createElement('code');
      code.textContent = value;
      v.append(code);
    } else {
      v.textContent = value;
    }
    line.append(k, v);
    return line;
  };

  card.append(row('why', a.reason || 'the engine asked for a decision', false));
  if (a.command) card.append(row('what', a.command, true));
  if (a.path) card.append(row('path', a.path, true));

  if (a.content !== undefined && a.content !== '') {
    const diff = diffLines(a.before || '', a.content);
    if (diff) {
      const pre = document.createElement('pre');
      pre.className = 'approval-diff';
      for (const [kind, line] of diff) {
        const span = document.createElement('span');
        span.className = kind === '+' ? 'ln-add' : kind === '-' ? 'ln-del' : 'ln-ctx';
        span.textContent = kind + line;
        pre.append(span, document.createTextNode('\n'));
      }
      card.append(pre);
    } else {
      card.append(row('diff', 'this file is too large to diff — the write replaces it', false));
    }
  }

  const actions = document.createElement('div');
  actions.className = 'approval-actions';
  const deny = document.createElement('button');
  deny.type = 'button';
  deny.className = 'deny';
  deny.textContent = 'deny';
  deny.onclick = () => answer(a.id, 'deny');
  const once = document.createElement('button');
  once.type = 'button';
  once.className = 'grant';
  once.textContent = 'approve';
  once.onclick = () => answer(a.id, 'once');
  const session = document.createElement('button');
  session.type = 'button';
  session.className = 'session-grant';
  session.textContent = 'approve for this session';
  session.onclick = () => answer(a.id, 'session');
  // Deny sits first so approve is never the button under the cursor by
  // accident.
  actions.append(deny, once, session);
  card.append(actions);
  return card;
}

function renderApprovals() {
  const box = $('approvals');
  const had = box.childElementCount;
  box.textContent = '';
  for (const a of state.approvals) box.append(approvalEl(a));
  renderStatus();
  // A new question is the reason the run stopped: bring it into view, but do
  // not pull the page out from under someone reading further back.
  if (box.childElementCount > had && state.follow) {
    const scroll = $('scroll');
    scroll.scrollTop = scroll.scrollHeight;
  }
}

async function answer(id, decision) {
  await api('/v1/approvals/' + encodeURIComponent(id), {
    method: 'POST',
    body: JSON.stringify({ decision }),
  });
  await refreshApprovals();
}

async function refreshApprovals() {
  try {
    const r = await api('/v1/approvals');
    const body = await r.json();
    state.approvals = body.approvals || [];
    renderApprovals();
  } catch { /* the stream brings it round again */ }
}

// ── Sessions ─────────────────────────────────────────────────────────────

async function refreshSessions() {
  try {
    const r = await api('/v1/sessions');
    const body = await r.json();
    const list = (body.sessions || []).slice(0, 40);
    const box = $('sessions');
    box.textContent = '';
    if (list.length === 0) {
      const none = document.createElement('div');
      none.className = 'sessions-empty';
      none.textContent = 'none yet';
      box.append(none);
      return;
    }
    for (const s of list) {
      const item = document.createElement('button');
      item.type = 'button';
      item.className = 'session' + (s.id === state.sessionId ? ' active' : '');
      const name = document.createElement('span');
      name.className = 'session-name';
      name.textContent = s.title || s.name || s.id;
      const facts = document.createElement('span');
      facts.className = 'session-facts';
      facts.textContent = (s.createdAt ? when(s.createdAt) + ' · ' : '') + String(s.id || '').slice(0, 8);
      item.append(name, facts);
      item.title = `${s.title || s.id} — click to resume`;
      item.onclick = () => resumeSession(s);
      box.append(item);
    }
  } catch { /* the rail is not worth an error banner */ }
}

function when(iso) {
  const t = Date.parse(iso);
  if (!isFinite(t)) return '';
  const s = Math.max(0, Math.round((Date.now() - t) / 1000));
  if (s < 60) return 'now';
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return `${Math.floor(s / 86400)}d ago`;
}

/** Pick a saved session back up: load what it did, and continue in it. */
async function resumeSession(s) {
  state.sessionId = s.id;
  state.sessionTitle = s.title || s.name || '';
  state.finalState = '';
  state.costUsd = 0;
  state.tokensIn = 0;
  state.tokensOut = 0;
  try {
    const r = await api('/v1/sessions/' + encodeURIComponent(s.id));
    const body = await r.json();
    const tasks = body.tasks || [];
    state.events = tasks.map((t) => ({
      type: t.status === 'failed' ? 'task.failed' : 'task.completed',
      time: t.createdAt || t.updatedAt,
      data: { prompt: (t.spec && t.spec.prompt) || t.id, status: t.status, costUsd: t.metrics && t.metrics.costUsd },
    }));
    const last = tasks[tasks.length - 1];
    if (last && (last.status === 'completed' || last.status === 'failed' || last.status === 'cancelled')) {
      state.finalState = last.status === 'completed' ? 'done' : last.status === 'failed' ? 'failed' : 'cancelled';
    }
  } catch {
    state.events = [];
  }
  render();
  refreshSessions();
  $('prompt').focus();
}

// ── Running a task ───────────────────────────────────────────────────────

async function submit() {
  const prompt = $('prompt').value.trim();
  if (!prompt || state.running) return;
  state.running = true;
  state.events = [];
  state.expanded.clear();
  state.startedAt = Date.now();
  state.finalState = '';
  state.costUsd = 0;
  state.tokensIn = 0;
  state.tokensOut = 0;
  state.currentTool = '';
  state.lastToolFailed = false;
  state.follow = true;
  render();
  $('go').disabled = true;
  $('cancel').hidden = false;
  $('prompt').value = '';
  autosize();

  try {
    const r = await api('/v1/tasks', {
      method: 'POST',
      body: JSON.stringify({ prompt, sessionId: state.sessionId || undefined }),
    });
    const body = await r.json();
    state.sessionId = body.sessionId || state.sessionId;
    const status = (body.task && body.task.status) || (body.error ? 'failed' : '');
    if (status) state.finalState = status === 'completed' ? 'done' : status === 'failed' ? 'failed' : status === 'cancelled' ? 'cancelled' : '';
    if (body.error) state.events.push({ type: 'task.failed', data: { error: String(body.error) } });
  } catch {
    state.finalState = 'failed';
    state.events.push({ type: 'task.failed', data: { error: 'the server did not answer' } });
  } finally {
    state.running = false;
    state.currentTool = '';
    state.taskId = '';
    $('go').disabled = false;
    $('cancel').hidden = true;
    render();
    refreshApprovals();
    refreshSessions();
  }
}

async function cancel() {
  if (!state.taskId) return;
  await api('/v1/tasks/' + encodeURIComponent(state.taskId) + '/cancel', { method: 'POST' });
}

// ── The live stream ──────────────────────────────────────────────────────

function connectStream() {
  const es = new EventSource('/v1/events');
  es.onopen = () => { $('link').textContent = 'live'; };
  es.onerror = () => { $('link').textContent = 'reconnecting'; };

  for (const type of Object.keys(MARK)) {
    es.addEventListener(type, (raw) => {
      let e;
      try { e = JSON.parse(raw.data); } catch { return; }
      e.type = type;

      // The SSE id is the bus publish counter. A gap means this client fell
      // behind and the server dropped events for it — worth saying out loud.
      const seq = Number(raw.lastEventId || 0);
      if (state.lastSeq && seq > state.lastSeq + 1) {
        state.gaps += seq - state.lastSeq - 1;
        $('gaps').hidden = false;
        $('gaps').textContent = `${state.gaps} events dropped — this client fell behind`;
      }
      if (seq) state.lastSeq = seq;

      const d = e.data || {};
      if (e.taskId) state.taskId = e.taskId;
      if (type === 'task.started') { state.running = true; state.startedAt = e.time ? Date.parse(e.time) : Date.now(); }
      if (type === 'tool.requested') state.currentTool = d.tool || '';
      if (type === 'tool.completed') { state.currentTool = ''; state.lastToolFailed = false; }
      if (type === 'tool.failed') { state.currentTool = ''; state.lastToolFailed = true; }
      if (type === 'model.responded') {
        if (d.costUsd > 0) state.costUsd += d.costUsd;
        if (d.tokensIn > 0) state.tokensIn += d.tokensIn;
        if (d.tokensOut > 0) state.tokensOut += d.tokensOut;
      }
      if (type === 'task.completed') { state.running = false; state.finalState = 'done'; state.currentTool = ''; }
      if (type === 'task.failed') { state.running = false; state.finalState = 'failed'; state.currentTool = ''; }
      if (type === 'task.cancelled') { state.running = false; state.finalState = 'cancelled'; state.currentTool = ''; }
      if (type.startsWith('approval.')) refreshApprovals();

      state.events.push(e);
      if (state.events.length > 600) state.events = state.events.slice(-600);
      render();
    });
  }
}

async function health() {
  try {
    const r = await api('/health');
    const h = await r.json();
    $('version').textContent = (h.version || '').replace(/^omniharness /, 'v');
    $('gw').textContent = h.omniroute ? 'connected' : 'unreachable';
    $('gw-dot').className = 'dot ' + (h.omniroute ? 'ok' : 'bad');
  } catch {
    $('gw').textContent = 'no server';
    $('gw-dot').className = 'dot bad';
  }
}

function autosize() {
  const el = $('prompt');
  el.style.height = 'auto';
  el.style.height = Math.min(el.scrollHeight, 180) + 'px';
}

function boot() {
  $('go').onclick = submit;
  $('cancel').onclick = cancel;
  $('prompt').addEventListener('input', autosize);
  $('prompt').addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); submit(); }
  });
  document.addEventListener('keydown', (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a') {
      e.preventDefault();
      $('sessions').querySelector('.session')?.focus();
    }
  });
  $('scroll').addEventListener('scroll', () => {
    const el = $('scroll');
    state.follow = el.scrollHeight - el.scrollTop - el.clientHeight < 48;
  });

  health();
  refreshApprovals();
  refreshSessions();
  connectStream();
  setInterval(health, 15000);
  // Elapsed time ticks on its own; rebuilding the transcript for a clock would
  // throw away the reader's scroll position every second.
  setInterval(() => { if (state.running) renderStatus(); }, 500);
  renderStatus();
  $('prompt').focus();
}

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', boot);
} else {
  boot();
}
