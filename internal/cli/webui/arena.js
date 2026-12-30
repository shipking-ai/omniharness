// The Model Arena page: one prompt raced across several models, streamed into
// side-by-side columns, with a vote and a saved model record.
//
// The page talks only to /v1/arena/* on the same loopback server. Every answer
// arrives as Server-Sent Events (contender.delta, contender.done, run.done) and
// is rendered as markdown/code in its own column. A failed model shows its
// error in its column and never blocks the others.

(function () {
  'use strict';

  const $ = (id) => document.getElementById(id);

  const state = {
    catalog: [],
    defaults: [],
    selected: new Set(),
    run: null,
    results: {},
    cards: {},
    running: false,
    es: null,
    voteBusy: false,
    dirty: new Set(),
    raf: 0,
    activeRunId: '',
  };

  // ── Small helpers ───────────────────────────────────────────────────────

  async function getJSON(path) {
    const r = await fetch(path);
    return r.json();
  }

  async function postJSON(path, body) {
    const r = await fetch(path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body || {}),
    });
    const data = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(data.error || ('request failed: ' + r.status));
    return data;
  }

  function fmtMs(v) {
    return (typeof OH !== 'undefined' && OH.fmtMillis) ? OH.fmtMillis(v) : Math.round(v) + 'ms';
  }

  function fmtSpeed(v) {
    if (typeof v !== 'number' || !isFinite(v) || v <= 0) return '';
    return v.toFixed(1) + ' tok/s';
  }

  function statusLabel(status) {
    switch (status) {
      case 'running': return 'streaming';
      case 'done': return 'done';
      case 'error': return 'failed';
      case 'timeout': return 'timed out';
      case 'cancelled': return 'stopped';
      default: return status || '';
    }
  }

  // ── Markdown rendering (safe: everything is escaped on the way out) ─────

  const esc = (s) => (window.OHHighlight ? OHHighlight.escapeHTML(s) : String(s).replace(/[&<>]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;' }[c])));

  function normalizeLang(raw) {
    const lang = String(raw || '').trim().split(/\s+/)[0].toLowerCase();
    const map = {
      javascript: 'js', jsx: 'js', node: 'js',
      typescript: 'ts', tsx: 'ts',
      py: 'python', python3: 'python',
      sh: 'shell', bash: 'shell', zsh: 'shell', console: 'shell',
      rs: 'rust', golang: 'go', yml: 'yaml', md: 'markdown', jsonc: 'json',
    };
    const out = map[lang] || lang;
    return out || 'text';
  }

  function inlineMd(text) {
    let s = esc(text);
    const codes = [];
    s = s.replace(/`([^`]+)`/g, (m, c) => {
      codes.push(c);
      return '\u0000' + (codes.length - 1) + '\u0000';
    });
    s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
    s = s.replace(/(^|[^*])\*([^*\n]+)\*(?!\*)/g, '$1<em>$2</em>');
    s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, (m, label, url) => {
      const safe = url.replace(/"/g, '%22').replace(/\s/g, '');
      return '<a href="' + safe + '" target="_blank" rel="noopener noreferrer">' + label + '</a>';
    });
    s = s.replace(/\u0000(\d+)\u0000/g, (m, n) => '<code>' + codes[Number(n)] + '</code>');
    return s;
  }

  function renderBlocks(text) {
    const lines = text.replace(/\r\n/g, '\n').split('\n');
    let html = '';
    let para = [];
    let listType = null;
    let list = [];
    const flushPara = () => {
      if (para.length) {
        html += '<p>' + para.map(inlineMd).join('<br>') + '</p>';
        para = [];
      }
    };
    const flushList = () => {
      if (listType) {
        html += '<' + listType + '>' + list.map((li) => '<li>' + inlineMd(li) + '</li>').join('') + '</' + listType + '>';
        listType = null;
        list = [];
      }
    };
    for (const raw of lines) {
      const t = raw.trim();
      if (!t) { flushPara(); flushList(); continue; }
      const h = /^(#{1,4})\s+(.*)$/.exec(t);
      if (h) {
        flushPara(); flushList();
        const lvl = h[1].length;
        html += '<h' + lvl + '>' + inlineMd(h[2]) + '</h' + lvl + '>';
        continue;
      }
      const ul = /^[-*+]\s+(.*)$/.exec(t);
      if (ul) {
        flushPara();
        if (listType !== 'ul') { flushList(); listType = 'ul'; }
        list.push(ul[1]);
        continue;
      }
      const ol = /^\d+[.)]\s+(.*)$/.exec(t);
      if (ol) {
        flushPara();
        if (listType !== 'ol') { flushList(); listType = 'ol'; }
        list.push(ol[1]);
        continue;
      }
      const bq = /^>\s?(.*)$/.exec(t);
      if (bq) {
        flushPara(); flushList();
        html += '<blockquote>' + inlineMd(bq[1]) + '</blockquote>';
        continue;
      }
      flushList();
      para.push(raw);
    }
    flushPara(); flushList();
    return html;
  }

  function renderMarkdown(src) {
    if (!src) return '';
    let out = '';
    let i = 0;
    while (i < src.length) {
      const open = src.indexOf('```', i);
      if (open < 0) { out += renderBlocks(src.slice(i)); break; }
      if (open > i) out += renderBlocks(src.slice(i, open));
      const lineEnd = src.indexOf('\n', open);
      let lang = '';
      let codeStart;
      if (lineEnd < 0) {
        lang = src.slice(open + 3).trim();
        codeStart = src.length;
      } else {
        lang = src.slice(open + 3, lineEnd).trim();
        codeStart = lineEnd + 1;
      }
      const close = src.indexOf('```', codeStart);
      const code = close < 0 ? src.slice(codeStart) : src.slice(codeStart, close);
      const langClass = esc(lang.split(/\s+/)[0] || 'text');
      const highlighted = window.OHHighlight ? OHHighlight.highlight(code, normalizeLang(lang)) : esc(code);
      out += '<pre class="code"><code class="lang-' + langClass + '">' + highlighted + '</code></pre>';
      if (close < 0) break;
      i = close + 3;
      const nl = src.indexOf('\n', i);
      i = nl < 0 ? src.length : nl + 1;
    }
    return out;
  }

  // ── Gateway status ──────────────────────────────────────────────────────

  async function refreshHealth() {
    try {
      const h = await getJSON('/health');
      $('gw-text').textContent = h.omniroute ? 'gateway connected' : 'gateway unreachable';
      $('gw-dot').className = 'dot ' + (h.omniroute ? 'ok' : 'bad');
      $('gw-chip').className = 'chip ' + (h.omniroute ? 'ok' : 'bad');
    } catch (_) {
      $('gw-text').textContent = 'server unreachable';
      $('gw-dot').className = 'dot bad';
      $('gw-chip').className = 'chip bad';
    }
  }

  // ── Model picker ────────────────────────────────────────────────────────

  async function loadModels() {
    let body = {};
    try {
      body = await getJSON('/v1/arena/models');
    } catch (_) {
      body = { models: [], defaults: [], error: 'could not reach the local server' };
    }
    state.catalog = Array.isArray(body.models) ? body.models : [];
    state.defaults = Array.isArray(body.defaults) ? body.defaults : [];
    const known = new Set(state.defaults.concat(state.catalog));
    state.selected = new Set(state.defaults.filter(Boolean));
    // A default that is not in the catalog still belongs in the list: it is
    // what the config asked for.
    const all = [];
    for (const m of state.defaults.concat(state.catalog)) {
      if (m && !all.includes(m)) all.push(m);
    }
    state.catalog = all;
    if (known.size === 0 && all.length) {
      state.selected = new Set(all.slice(0, 3));
    }
    if (body.error) {
      $('pick-hint').textContent = 'catalog: ' + body.error;
    } else {
      $('pick-hint').textContent = all.length + ' model' + (all.length === 1 ? '' : 's') + ' in the gateway catalog';
    }
    renderPicker();
  }

  function renderPicker() {
    const box = $('picker');
    box.innerHTML = '';
    for (const model of state.catalog) {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'pick' + (state.selected.has(model) ? ' on' : '');
      btn.textContent = model;
      btn.title = model;
      btn.onclick = () => {
        if (state.selected.has(model)) state.selected.delete(model);
        else state.selected.add(model);
        renderPicker();
      };
      box.append(btn);
    }
  }

  // ── Columns ─────────────────────────────────────────────────────────────

  function buildColumns(run) {
    const cols = $('columns');
    cols.innerHTML = '';
    state.cards = {};
    state.results = {};
    for (const res of run.results) {
      state.results[res.model] = res;
      const card = document.createElement('article');
      card.className = 'col';
      card.dataset.model = res.model;

      const head = document.createElement('header');
      head.className = 'col-head';
      const idBox = document.createElement('div');
      idBox.className = 'col-id';
      const modelEl = document.createElement('div');
      modelEl.className = 'col-model';
      modelEl.textContent = res.model;
      const subEl = document.createElement('div');
      subEl.className = 'col-sub';
      const badge = document.createElement('span');
      badge.className = 'badge';
      idBox.append(modelEl, subEl);
      head.append(idBox, badge);

      const metrics = document.createElement('div');
      metrics.className = 'col-metrics';

      const answer = document.createElement('div');
      answer.className = 'col-answer md';

      const error = document.createElement('div');
      error.className = 'col-error';
      error.hidden = true;

      const foot = document.createElement('footer');
      foot.className = 'col-foot';
      const voteBtn = document.createElement('button');
      voteBtn.type = 'button';
      voteBtn.className = 'vote-btn';
      voteBtn.textContent = 'vote winner';
      voteBtn.onclick = () => vote(res.model);
      foot.append(voteBtn);

      card.append(head, metrics, answer, error, foot);
      cols.append(card);
      state.cards[res.model] = { card, subEl, badge, metrics, answer, error, voteBtn, lastAnswer: '', lastStatus: '' };
      updateCard(res.model);
    }
    $('empty').hidden = run.results.length > 0;
    $('columns').hidden = run.results.length === 0;
  }

  function updateCard(model) {
    const refs = state.cards[model];
    const res = state.results[model];
    if (!refs || !res) return;

    refs.badge.textContent = statusLabel(res.status);
    refs.badge.className = 'badge ' + (res.status || '');

    // Sub line: what actually answered, when the gateway said.
    const sub = [];
    if (res.resolvedModel && res.resolvedModel !== model) sub.push('answered by ' + res.resolvedModel);
    if (res.provider) sub.push(res.provider);
    refs.subEl.textContent = sub.join(' · ');

    // Only measured figures get a row: an absent figure stays absent.
    const metrics = [];
    if (typeof res.firstTokenMs === 'number') metrics.push(['first token', fmtMs(res.firstTokenMs)]);
    if (typeof res.totalMs === 'number' && res.status !== 'running') metrics.push(['total', fmtMs(res.totalMs)]);
    if (typeof res.tokensPerSec === 'number') metrics.push(['speed', fmtSpeed(res.tokensPerSec)]);
    if (typeof res.completionTokens === 'number') metrics.push(['tokens out', String(res.completionTokens)]);
    refs.metrics.innerHTML = '';
    for (const [label, value] of metrics) {
      const span = document.createElement('span');
      span.className = 'metric';
      span.textContent = label;
      const b = document.createElement('b');
      b.textContent = value;
      span.append(b);
      refs.metrics.append(span);
    }
    refs.metrics.hidden = metrics.length === 0;

    if (res.answer !== refs.lastAnswer) {
      refs.answer.innerHTML = renderMarkdown(res.answer || '');
      refs.lastAnswer = res.answer || '';
    }
    if (res.error) {
      refs.error.hidden = false;
      refs.error.className = 'col-error' + (res.status === 'running' ? ' streaming' : '');
      refs.error.textContent = res.error;
    } else {
      refs.error.hidden = true;
    }

    // Vote affordances.
    const run = state.run;
    const voted = !!(run && run.vote);
    const canVote = !state.running && !voted && res.status === 'done';
    refs.voteBtn.disabled = !canVote || state.voteBusy;
    const isWinner = voted && run.vote.winner === model;
    refs.voteBtn.classList.toggle('chosen', isWinner);
    refs.voteBtn.textContent = isWinner ? 'winner' : 'vote winner';
    refs.card.classList.toggle('winner', isWinner);
    refs.card.classList.toggle('failed', res.status === 'error' || res.status === 'timeout' || res.status === 'cancelled');
  }

  function markDirty(model) {
    state.dirty.add(model);
    if (state.raf) return;
    state.raf = requestAnimationFrame(() => {
      state.raf = 0;
      const list = Array.from(state.dirty);
      state.dirty.clear();
      for (const m of list) updateCard(m);
    });
  }

  function renderAllCards() {
    for (const model of Object.keys(state.results)) updateCard(model);
    updateVoteBanner();
  }

  function updateVoteBanner() {
    const run = state.run;
    const banner = $('vote-banner');
    if (!run) {
      banner.hidden = true;
      return;
    }
    banner.hidden = false;
    $('vote-prompt').textContent = run.prompt;
    $('vote-prompt').title = run.prompt;
    const voteState = $('vote-state');
    const drawBtn = $('draw');
    if (run.vote) {
      const isDraw = run.vote.winner === 'draw';
      voteState.className = 'vote-state' + (isDraw ? ' draw' : '');
      voteState.textContent = isDraw ? 'called a draw' : 'winner: ' + run.vote.winner;
      drawBtn.hidden = true;
      return;
    }
    drawBtn.hidden = false;
    const completed = (run.results || []).filter((r) => r.status === 'done').length;
    drawBtn.disabled = state.running || state.voteBusy || completed < 2;
    drawBtn.textContent = 'call it a draw';
    if (state.running) {
      voteState.className = 'vote-state';
      voteState.textContent = 'streaming…';
    } else if (state.run.status === 'cancelled') {
      voteState.className = 'vote-state';
      voteState.textContent = completed >= 1 ? 'stopped — vote if an answer is usable' : 'stopped';
    } else {
      voteState.className = 'vote-state';
      voteState.textContent = completed >= 2 ? 'pick the best answer' : (completed === 1 ? 'only one answer finished' : 'no answer finished');
    }
  }

  function setRunning(running) {
    state.running = running;
    $('run').disabled = running;
    $('cancel').hidden = !running;
    $('cancel').disabled = false;
  }

  // ── Streaming a run ─────────────────────────────────────────────────────

  function closeStream() {
    if (state.es) {
      state.es.close();
      state.es = null;
    }
  }

  function followRun(runId) {
    closeStream();
    const es = new EventSource('/v1/arena/runs/' + encodeURIComponent(runId) + '/events');
    state.es = es;
    es.onmessage = (raw) => {
      let e;
      try { e = JSON.parse(raw.data); } catch (_) { return; }
      handleEvent(e);
    };
    es.onerror = () => {
      // While running, the browser reconnects by itself with Last-Event-ID
      // and the server replays the missed events. After the run ends there is
      // nothing to reconnect to.
      if (!state.running) closeStream();
    };
  }

  function handleEvent(e) {
    switch (e.type) {
      case 'contender.started': {
        if (!state.results[e.model]) {
          state.results[e.model] = { model: e.model, status: 'running', answer: '' };
        } else {
          state.results[e.model].status = 'running';
        }
        markDirty(e.model);
        break;
      }
      case 'contender.delta': {
        let r = state.results[e.model];
        if (!r) {
          r = state.results[e.model] = { model: e.model, status: 'running', answer: '' };
        }
        r.status = 'running';
        r.answer = (r.answer || '') + (e.delta || '');
        if (typeof e.firstTokenMs === 'number' && typeof r.firstTokenMs !== 'number') {
          r.firstTokenMs = e.firstTokenMs;
        }
        markDirty(e.model);
        break;
      }
      case 'contender.done':
      case 'contender.error': {
        if (e.result) {
          state.results[e.model] = e.result;
        } else if (state.results[e.model]) {
          state.results[e.model].status = e.status || 'error';
          state.results[e.model].error = e.error || '';
        }
        markDirty(e.model);
        break;
      }
      case 'run.done': {
        if (e.run) {
          state.run = e.run;
          for (const r of e.run.results) state.results[r.model] = r;
        } else if (state.run) {
          state.run = Object.assign({}, state.run, { status: e.status || 'done' });
        }
        setRunning(false);
        closeStream();
        renderAllCards();
        refreshStats();
        refreshHistory();
        break;
      }
      default:
        break;
    }
  }

  async function startRace() {
    if (state.running) return;
    const prompt = $('prompt').value.trim();
    if (!prompt) {
      $('pick-hint').textContent = 'type a prompt first';
      $('prompt').focus();
      return;
    }
    const models = Array.from(state.selected);
    if (models.length === 0) {
      $('pick-hint').textContent = 'pick at least one model';
      return;
    }
    $('pick-hint').textContent = 'starting ' + models.length + ' model' + (models.length === 1 ? '' : 's') + '…';
    $('run').disabled = true;
    let body;
    try {
      body = await postJSON('/v1/arena/runs', { prompt, models });
    } catch (err) {
      $('pick-hint').textContent = err.message || String(err);
      $('run').disabled = false;
      return;
    }
    const run = body.run;
    state.run = run;
    state.activeRunId = run.id;
    setRunning(true);
    buildColumns(run);
    updateVoteBanner();
    $('pick-hint').textContent = 'racing ' + run.results.length + ' models';
    followRun(run.id);
    refreshHistory();
  }

  async function cancelRace() {
    if (!state.run || !state.running) return;
    $('cancel').disabled = true;
    try {
      await postJSON('/v1/arena/runs/' + encodeURIComponent(state.run.id) + '/cancel', {});
    } catch (err) {
      $('pick-hint').textContent = err.message || String(err);
      $('cancel').disabled = false;
    }
  }

  async function vote(winner) {
    if (!state.run || state.running || state.voteBusy || state.run.vote) return;
    state.voteBusy = true;
    renderAllCards();
    try {
      const body = await postJSON('/v1/arena/runs/' + encodeURIComponent(state.run.id) + '/vote', { winner });
      state.run = body.run;
      for (const r of body.run.results) state.results[r.model] = r;
      renderAllCards();
      refreshStats();
      refreshHistory();
    } catch (err) {
      $('pick-hint').textContent = err.message || String(err);
    } finally {
      state.voteBusy = false;
      renderAllCards();
    }
  }

  // ── Stats and history ───────────────────────────────────────────────────

  async function refreshStats() {
    let stats = [];
    try {
      const body = await getJSON('/v1/arena/stats');
      stats = Array.isArray(body.stats) ? body.stats : [];
    } catch (_) {
      return;
    }
    const box = $('stats');
    box.innerHTML = '';
    if (!stats.length) {
      const none = document.createElement('div');
      none.className = 'none';
      none.textContent = 'no runs yet';
      box.append(none);
      return;
    }
    const table = document.createElement('table');
    table.className = 'stats';
    const thead = document.createElement('thead');
    const hr = document.createElement('tr');
    for (const h of ['model', 'W-L-D', 'speed', 'first']) {
      const th = document.createElement('th');
      th.textContent = h;
      hr.append(th);
    }
    thead.append(hr);
    const tbody = document.createElement('tbody');
    for (const s of stats) {
      const tr = document.createElement('tr');
      const mdl = document.createElement('td');
      mdl.className = 'model';
      mdl.textContent = s.model;
      mdl.title = s.model + ' · ' + s.runs + ' run(s), ' + s.errors + ' failed';
      tr.append(mdl);

      const rec = document.createElement('td');
      rec.className = 'num';
      rec.textContent = s.wins + '-' + s.losses + '-' + s.draws;
      rec.title = 'wins ' + s.wins + ', losses ' + s.losses + ', draws ' + s.draws;
      tr.append(rec);

      const spd = document.createElement('td');
      spd.className = 'num';
      spd.textContent = typeof s.avgTokensPerSec === 'number' ? fmtSpeed(s.avgTokensPerSec) : '—';
      tr.append(spd);

      const ft = document.createElement('td');
      ft.className = 'num';
      ft.textContent = typeof s.avgFirstTokenMs === 'number' ? fmtMs(s.avgFirstTokenMs) : '—';
      tr.append(ft);

      tbody.append(tr);
    }
    table.append(thead, tbody);
    box.append(table);
  }

  function voteSummary(run) {
    if (!run.vote) return ['no vote', ''];
    if (run.vote.winner === 'draw') return ['draw', 'draw'];
    return ['won: ' + run.vote.winner, ''];
  }

  async function refreshHistory() {
    let runs = [];
    try {
      const body = await getJSON('/v1/arena/history');
      runs = Array.isArray(body.runs) ? body.runs : [];
    } catch (_) {
      return;
    }
    const box = $('history');
    box.innerHTML = '';
    if (!runs.length) {
      const none = document.createElement('div');
      none.className = 'none';
      none.textContent = 'no runs yet';
      box.append(none);
      return;
    }
    for (const run of runs) {
      const item = document.createElement('button');
      item.type = 'button';
      item.className = 'hist' + (run.id === state.activeRunId ? ' active' : '');

      const prompt = document.createElement('div');
      prompt.className = 'hist-prompt';
      prompt.textContent = run.prompt;
      prompt.title = run.prompt;

      const meta = document.createElement('div');
      meta.className = 'hist-meta';
      const time = document.createElement('span');
      const when = run.createdAt ? new Date(run.createdAt) : null;
      time.textContent = when && !isNaN(when) ? when.toLocaleString() : '';
      const models = document.createElement('span');
      models.textContent = run.results.length + ' model' + (run.results.length === 1 ? '' : 's');
      const [summary, cls] = voteSummary(run);
      const voteEl = document.createElement('span');
      voteEl.className = 'hist-vote ' + cls;
      voteEl.textContent = summary;
      meta.append(time, models, voteEl);

      item.append(prompt, meta);
      item.onclick = () => loadRun(run.id);
      box.append(item);
    }
  }

  async function loadRun(runId) {
    closeStream();
    setRunning(false);
    try {
      const body = await getJSON('/v1/arena/runs/' + encodeURIComponent(runId));
      const run = body.run;
      if (!run) return;
      state.run = run;
      state.activeRunId = run.id;
      buildColumns(run);
      renderAllCards();
      refreshHistory();
      window.scrollTo({ top: 0, behavior: 'smooth' });
    } catch (_) { /* history entry vanished; nothing to show */ }
  }

  // ── Boot ────────────────────────────────────────────────────────────────

  function boot() {
    $('run').onclick = (e) => { e.preventDefault(); startRace(); };
    $('cancel').onclick = cancelRace;
    $('draw').onclick = () => vote('draw');
    $('prompt').addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
        e.preventDefault();
        startRace();
      }
    });
    $('composer').addEventListener('submit', (e) => {
      e.preventDefault();
      startRace();
    });

    refreshHealth();
    loadModels();
    refreshStats();
    refreshHistory();
    setInterval(refreshHealth, 15000);
    $('prompt').focus();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }

  // Exposed for the render tests: pure functions with no DOM needed.
  window.OHArena = { renderMarkdown: renderMarkdown, normalizeLang: normalizeLang, statusLabel: statusLabel };
})();
