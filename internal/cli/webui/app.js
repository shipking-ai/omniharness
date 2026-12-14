// The routing graph, and the harness UI that sits on top of it.
//
// No bundler, no CDN, no dependency. `omniharness serve` embeds this file in
// the binary and serves it from the same origin as the API, so the whole thing
// works on a laptop with no network — which is the point of a local-first
// harness. A three.js tag would have undone that for a background.

// ── A very small 3D layer ────────────────────────────────────────────────
// Enough matrix maths for one perspective scene. Column-major, like WebGL.

function perspective(fovY, aspect, near, far) {
  const f = 1 / Math.tan(fovY / 2);
  return [
    f / aspect, 0, 0, 0,
    0, f, 0, 0,
    0, 0, (far + near) / (near - far), -1,
    0, 0, (2 * far * near) / (near - far), 0,
  ];
}

function multiply(a, b) {
  const out = new Array(16).fill(0);
  for (let c = 0; c < 4; c++) {
    for (let r = 0; r < 4; r++) {
      let sum = 0;
      for (let k = 0; k < 4; k++) sum += a[k * 4 + r] * b[c * 4 + k];
      out[c * 4 + r] = sum;
    }
  }
  return out;
}

function rotationY(t) {
  const c = Math.cos(t), s = Math.sin(t);
  return [c, 0, -s, 0, 0, 1, 0, 0, s, 0, c, 0, 0, 0, 0, 1];
}

function rotationX(t) {
  const c = Math.cos(t), s = Math.sin(t);
  return [1, 0, 0, 0, 0, c, s, 0, 0, -s, c, 0, 0, 0, 0, 1];
}

function translation(x, y, z) {
  return [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, x, y, z, 1];
}

// ── The scene ────────────────────────────────────────────────────────────
// Nodes are providers and agents; edges are routes between them. It is not
// decoration: a model call lights the edge it travelled, a tool call pulses
// its node, and a failure flashes red. What you see is the run.

const NODE_COUNT = 260;
const LINK_DISTANCE = 3.8;
const MAX_LINKS = 700;

function createScene(canvas) {
  const gl = canvas.getContext('webgl', { alpha: false, antialias: true });
  if (!gl) return null;

  // A GPU context is not forever: a driver reset, a laptop switching graphics,
  // or a software renderer under load all take it away, and everything drawn
  // afterwards silently does nothing. Found the hard way — a headless run kept
  // showing one frozen frame no matter what the scene was told to do, and the
  // only sign was CONTEXT_LOST_WEBGL in the console.
  let lost = false;
  canvas.addEventListener('webglcontextlost', (e) => {
    // Without preventDefault the context is never eligible for restoration.
    e.preventDefault();
    lost = true;
  });
  canvas.addEventListener('webglcontextrestored', () => {
    // Rebuilding the scene is the honest response: every buffer, shader and
    // uniform location belonged to the context that went away.
    lost = false;
    const rebuilt = createScene(canvas);
    if (rebuilt) Object.assign(scene, rebuilt);
  });

  const compile = (type, src) => {
    const sh = gl.createShader(type);
    gl.shaderSource(sh, src);
    gl.compileShader(sh);
    if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS)) {
      console.warn('shader:', gl.getShaderInfoLog(sh));
      return null;
    }
    return sh;
  };

  const program = gl.createProgram();
  const vs = compile(gl.VERTEX_SHADER, `
    attribute vec3 position;
    attribute float energy;
    uniform mat4 mvp;
    uniform float pointScale;
    varying float vEnergy;
    varying float vDepth;
    void main() {
      vec4 clip = mvp * vec4(position, 1.0);
      gl_Position = clip;
      vEnergy = energy;
      vDepth = clamp(1.0 - (clip.w - 6.0) / 26.0, 0.15, 1.0);
      gl_PointSize = pointScale * (1.0 + energy * 2.2) * vDepth;
    }
  `);
  const fs = compile(gl.FRAGMENT_SHADER, `
    precision mediump float;
    uniform vec3 baseColor;
    uniform vec3 hotColor;
    uniform float alpha;
    uniform float round;
    varying float vEnergy;
    varying float vDepth;
    void main() {
      float mask = 1.0;
      if (round > 0.5) {
        vec2 d = gl_PointCoord - vec2(0.5);
        float r = dot(d, d);
        if (r > 0.25) discard;
        mask = smoothstep(0.25, 0.02, r);
      }
      vec3 color = mix(baseColor, hotColor, clamp(vEnergy, 0.0, 1.0));
      gl_FragColor = vec4(color, alpha * mask * vDepth);
    }
  `);
  if (!vs || !fs) return null;
  gl.attachShader(program, vs);
  gl.attachShader(program, fs);
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) return null;
  gl.useProgram(program);

  const loc = {
    position: gl.getAttribLocation(program, 'position'),
    energy: gl.getAttribLocation(program, 'energy'),
    mvp: gl.getUniformLocation(program, 'mvp'),
    pointScale: gl.getUniformLocation(program, 'pointScale'),
    baseColor: gl.getUniformLocation(program, 'baseColor'),
    hotColor: gl.getUniformLocation(program, 'hotColor'),
    alpha: gl.getUniformLocation(program, 'alpha'),
    round: gl.getUniformLocation(program, 'round'),
  };

  const nodes = [];
  for (let i = 0; i < NODE_COUNT; i++) {
    // Spread through a slab rather than a cube: the camera looks along z, and
    // a cube wastes most of its volume outside the frustum.
    nodes.push({
      x: (Math.random() - 0.5) * 26,
      y: (Math.random() - 0.5) * 15,
      z: (Math.random() - 0.5) * 16,
      vx: (Math.random() - 0.5) * 0.006,
      vy: (Math.random() - 0.5) * 0.006,
      vz: (Math.random() - 0.5) * 0.006,
      energy: 0,
    });
  }

  const pointPos = new Float32Array(NODE_COUNT * 3);
  const pointEnergy = new Float32Array(NODE_COUNT);
  const linkPos = new Float32Array(MAX_LINKS * 6);
  const linkEnergy = new Float32Array(MAX_LINKS * 2);
  const posBuf = gl.createBuffer();
  const energyBuf = gl.createBuffer();
  const linkPosBuf = gl.createBuffer();
  const linkEnergyBuf = gl.createBuffer();

  gl.enable(gl.BLEND);
  gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);
  gl.disable(gl.DEPTH_TEST);

  const readVar = (name, fallback) => {
    const v = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    const m = /^#?([0-9a-f]{6})$/i.exec(v);
    if (!m) return fallback;
    const n = parseInt(m[1], 16);
    return [((n >> 16) & 255) / 255, ((n >> 8) & 255) / 255, (n & 255) / 255];
  };

  let spin = 0;
  let pulse = 0;
  let tone = 'idle';

  function resize() {
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const w = canvas.clientWidth, h = canvas.clientHeight;
    if (canvas.width !== w * dpr || canvas.height !== h * dpr) {
      canvas.width = Math.max(1, Math.floor(w * dpr));
      canvas.height = Math.max(1, Math.floor(h * dpr));
    }
    gl.viewport(0, 0, canvas.width, canvas.height);
  }

  function frame(dt) {
    if (lost) return;
    resize();
    // Idle drifts slowly; a live run spins the graph up. The difference is
    // meant to be readable from across a room.
    spin += dt * (0.05 + pulse * 0.55);
    pulse = Math.max(0, pulse - dt * 0.55);

    let links = 0;
    for (let i = 0; i < NODE_COUNT; i++) {
      const n = nodes[i];
      n.x += n.vx; n.y += n.vy; n.z += n.vz;
      if (Math.abs(n.x) > 13) n.vx *= -1;
      if (Math.abs(n.y) > 7.5) n.vy *= -1;
      if (Math.abs(n.z) > 8) n.vz *= -1;
      n.energy = Math.max(0, n.energy - dt * 0.9);
      pointPos[i * 3] = n.x; pointPos[i * 3 + 1] = n.y; pointPos[i * 3 + 2] = n.z;
      pointEnergy[i] = n.energy;
    }
    for (let i = 0; i < NODE_COUNT && links < MAX_LINKS; i++) {
      for (let j = i + 1; j < NODE_COUNT && links < MAX_LINKS; j++) {
        const a = nodes[i], b = nodes[j];
        const dx = a.x - b.x, dy = a.y - b.y, dz = a.z - b.z;
        if (dx * dx + dy * dy + dz * dz > LINK_DISTANCE * LINK_DISTANCE) continue;
        const o = links * 6;
        linkPos[o] = a.x; linkPos[o + 1] = a.y; linkPos[o + 2] = a.z;
        linkPos[o + 3] = b.x; linkPos[o + 4] = b.y; linkPos[o + 5] = b.z;
        linkEnergy[links * 2] = a.energy;
        linkEnergy[links * 2 + 1] = b.energy;
        links++;
      }
    }

    const aspect = canvas.width / Math.max(1, canvas.height);
    const mvp = multiply(
      perspective(Math.PI / 3.4, aspect, 0.1, 120),
      multiply(translation(0, 0, -21), multiply(rotationY(spin), rotationX(Math.sin(spin * 0.4) * 0.16))),
    );

    const accent = readVar('--accent', [0.18, 0.83, 0.75]);
    const hot = tone === 'error' ? readVar('--error', [0.95, 0.39, 0.49])
      : tone === 'warn' ? readVar('--warn', [0.9, 0.73, 0.33])
        : readVar('--info', [0.34, 0.71, 1.0]);

    const ground = readVar('--ground', [0.055, 0.063, 0.086]);
    gl.clearColor(ground[0], ground[1], ground[2], 1);
    gl.clear(gl.COLOR_BUFFER_BIT);
    gl.uniformMatrix4fv(loc.mvp, false, new Float32Array(mvp));
    gl.uniform3fv(loc.baseColor, new Float32Array(accent));
    gl.uniform3fv(loc.hotColor, new Float32Array(hot));

    // Edges first, so nodes sit on top of them.
    gl.bindBuffer(gl.ARRAY_BUFFER, linkPosBuf);
    gl.bufferData(gl.ARRAY_BUFFER, linkPos.subarray(0, links * 6), gl.DYNAMIC_DRAW);
    gl.enableVertexAttribArray(loc.position);
    gl.vertexAttribPointer(loc.position, 3, gl.FLOAT, false, 0, 0);
    gl.bindBuffer(gl.ARRAY_BUFFER, linkEnergyBuf);
    gl.bufferData(gl.ARRAY_BUFFER, linkEnergy.subarray(0, links * 2), gl.DYNAMIC_DRAW);
    gl.enableVertexAttribArray(loc.energy);
    gl.vertexAttribPointer(loc.energy, 1, gl.FLOAT, false, 0, 0);
    gl.uniform1f(loc.alpha, 0.30);
    gl.uniform1f(loc.round, 0);
    gl.uniform1f(loc.pointScale, 1);
    gl.drawArrays(gl.LINES, 0, links * 2);

    gl.bindBuffer(gl.ARRAY_BUFFER, posBuf);
    gl.bufferData(gl.ARRAY_BUFFER, pointPos, gl.DYNAMIC_DRAW);
    gl.vertexAttribPointer(loc.position, 3, gl.FLOAT, false, 0, 0);
    gl.bindBuffer(gl.ARRAY_BUFFER, energyBuf);
    gl.bufferData(gl.ARRAY_BUFFER, pointEnergy, gl.DYNAMIC_DRAW);
    gl.vertexAttribPointer(loc.energy, 1, gl.FLOAT, false, 0, 0);
    gl.uniform1f(loc.alpha, 0.95);
    gl.uniform1f(loc.round, 1);
    gl.uniform1f(loc.pointScale, 6.5 * Math.min(window.devicePixelRatio || 1, 2));
    gl.drawArrays(gl.POINTS, 0, NODE_COUNT);
  }

  const scene = {
    frame,
    // Called from the event stream. `strength` lights nodes; `kind` picks the
    // colour the graph flashes.
    excite(strength, kind) {
      tone = kind || 'idle';
      pulse = Math.min(1, pulse + strength);
      const lit = Math.round(strength * 26) + 4;
      for (let i = 0; i < lit; i++) {
        nodes[Math.floor(Math.random() * NODE_COUNT)].energy = 1;
      }
    },
  };
  return scene;
}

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
  reduced: false,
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
  pre.className = 'tool-out';
  const folded = expanded ? { lines: text.replace(/\n$/, '').split('\n'), hidden: 0 } : foldLines(text, FOLD_ROWS);
  const diff = looksLikeDiff(text);
  for (const line of folded.lines) {
    const span = document.createElement('span');
    if (line === null) {
      span.className = 'fold';
      span.textContent = `… ${folded.hidden} line${folded.hidden === 1 ? '' : 's'} hidden — expand to read`;
    } else {
      if (diff) {
        if (line.startsWith('+')) span.className = 'ln-add';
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
  const mark = document.createElement('span');
  mark.className = 'tool-mark';
  mark.textContent = block.status === 'ok' ? 'ok' : block.status === 'failed' ? 'FAIL' : '..';
  const name = document.createElement('span');
  name.className = 'tool-name';
  name.textContent = block.tool;
  head.append(mark, name);
  if (block.target) {
    const target = document.createElement('span');
    target.className = 'tool-target';
    target.textContent = block.target;
    target.title = block.target;
    head.append(target);
  }
  if (block.meta) {
    const meta = document.createElement('span');
    meta.className = 'tool-meta';
    meta.textContent = block.meta;
    head.append(meta);
  }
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

function eventEl(block) {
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

function connectStream(scene) {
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
      if (scene) {
        const tone = toneOf(type);
        scene.excite(type.startsWith('model') || type.startsWith('tool') ? 0.5 : 0.25,
          tone === 'bad' ? 'error' : tone === 'warn' ? 'warn' : 'idle');
      }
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
  state.reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches;

  // The scene is decoration. Without WebGL, or with reduced motion asked for,
  // the page is complete and correct without it — that is why nothing below
  // depends on it.
  if (state.reduced) {
    $('bg').hidden = true;
  } else {
    const scene = createScene($('bg'));
    if (!scene) {
      $('bg').hidden = true;
    } else {
      let last = performance.now();
      const tick = (now) => {
        const dt = Math.min(0.05, (now - last) / 1000);
        last = now;
        scene.frame(dt);
        requestAnimationFrame(tick);
      };
      requestAnimationFrame(tick);
      state.scene = scene;
    }
  }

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
  connectStream(state.scene);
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
