import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Box, Static, Text, useApp, useInput, useStdin, useStdout } from 'ink';
import Spinner from 'ink-spinner';
import type { MastraEngine, HarnessEvent, ApprovalAction, ApprovalResolution } from '../agent/agentLoop.js';
import type { AgentMode, HarnessMessage, PermissionMode, TodoItem } from '../types/index.js';
import { appendPromptHistory, loadPromptHistory } from '../promptHistory.js';
import { listSessions, loadSnapshot, saveSnapshot, deleteSnapshot } from '../sessionList.js';
import { deleteAt, deleteBefore, insertAt, layoutEditor, lineEndAt, lineStartAt, moveHorizontal, moveVerticalWrapped, normalizePaste } from './editor.js';
import { renderMarkdown, type MarkdownSegment } from './markdown.js';
import { looksLikeDiff, diffSegments } from './diff.js';
import { palette } from './palette.js';
import { capabilityLine, recentRows, shortenPath, twoColumn, type RecentSession } from './home.js';
import { compactTokens, conversationWidth, formatCost, overflowCount, sidebarMode, SIDEBAR_WIDTH, todoRows } from './sidebar.js';
import { clip } from './clip.js';
import { fold, foldRows, FOLD_MARK } from './fold.js';
import { doingLine, runState, stateLabel } from './taskstate.js';
import { resumeHint, sessionRows } from './sessions.js';
import { changeLine, lineDiff } from './diffpreview.js';
import { fitKeys } from './legend.js';
import { planViewport } from './viewport.js';
import { toolRow, type ToolStatus } from './toolrow.js';
import { contextMeter, meterBar, windowIndex, type WindowIndex } from './modelWindows.js';
import { BEL, SYNC_QUERY, isSyncOutputReply, osc9Notify, osc52Copy, shouldNudgeOnFinish, wrapSynchronizedOutput } from './termcaps.js';
import { KITTY_POP, KITTY_PUSH, KITTY_QUERY, isEncodedKey, isKittyQueryResponse, parseRawKey, type KeyAction } from './keys.js';
import { ownVersion } from '../update.js';

interface Props { engine: MastraEngine }

type LineRole = 'user' | 'assistant' | 'error' | 'thinking' | 'tool';
interface Line { role: LineRole; text: string; model?: string; toolName?: string; url?: string; saved?: string; provider?: string; fallback?: boolean }

/** A tool call collapsed into a compact card (name, target, status). */
interface ToolCard {
  id: string;
  name: string;
  target: string;
  status: 'running' | 'done' | 'error';
  summary?: string;
  /** Raw output trail captured before/while running (rendered as a diff if it looks like one). */
  trail?: string;
}

/** One parallel worker in a CRAZY-mode swarm. */
interface AgentLane { id: string; label: string; status: 'spawned' | 'working' | 'done' | 'error'; note?: string }

interface PickerItem { id: string; group: 'combos' | 'auto'; strategy?: string }

const PALETTE = palette();

// There is no per-mode colour and no per-agent palette any more. Both were
// identity by hue, and between them they spent six colours on a screen whose
// only real signal is "this is the part to read". Mode and permissions are
// words in a field, and a swarm lane is marked with a word like every other
// finished (or failing) thing.

function describeTarget(name: string, input: unknown): string {
  if (input && typeof input === 'object') {
    const record = input as Record<string, unknown>;
    if (typeof record.path === 'string') return record.path;
    if (typeof record.command === 'string') return record.command;
    if (typeof record.query === 'string') return record.query.slice(0, 48);
  }
  return '';
}

/** Short verb shown on a tool card header, per tool type. */
function toolVerb(tool: string): string {
  switch (tool) {
    case 'read_file': return 'read';
    case 'write_file': return 'edit';
    case 'run_command': return '$';
    case 'git_diff': return 'diff';
    case 'semantic_search': return 'search';
    case 'index_workspace': return 'index';
    case 'update_todo': return 'plan';
    case 'write_memory': return 'memory';
    case 'start_preview': return 'preview';
    case 'route': return 'route';
    default: return tool;
  }
}

/** Map a restored transcript message into a rendered line (used on startup). */
function lineFromMessage(message: HarnessMessage): Line {
  switch (message.role) {
    case 'user': return { role: 'user', text: message.content };
    case 'assistant': return { role: 'assistant', text: message.content, model: message.model };
    case 'thought': return { role: 'thinking', text: message.content };
    case 'tool': return { role: 'tool', text: message.content, toolName: message.toolName ?? 'tool' };
    case 'error': return { role: 'error', text: message.content };
    default: return { role: 'tool', text: message.content, toolName: message.role }; // action / command
  }
}

const MODE_SEQ: AgentMode[] = ['plan', 'build', 'research', 'crazy'];

const PERM_SEQ: PermissionMode[] = ['ask', 'acceptEdits', 'bypass'];
const PERM_LABEL: Record<PermissionMode, string> = { ask: 'manual', acceptEdits: 'accept edits', bypass: 'bypass' };
/** Only bypass is coloured: it is the one permission that removes a guard. */
const PERM_COLOR = (p: PermissionMode): string => (p === 'bypass' ? PALETTE.warn : PALETTE.muted);

/**
 * The widest the content is allowed to get, however wide the terminal is.
 * Past roughly this the eye loses the start of a line on the way back from
 * the end of it, and the chrome ends up further from what it describes.
 */
const MAX_MEASURE = 100;

const clamp = (value: number, min: number, max: number): number => Math.min(max, Math.max(min, value));
const widthOf = (stdout: NodeJS.WriteStream): number => Math.max(48, stdout.columns ?? 80);
/** Terminal height, floored so the layout maths never goes negative. */
const rowsOf = (stdout: NodeJS.WriteStream): number => Math.max(8, stdout.rows ?? 24);


/** Word-wrap text to width, honoring existing newlines and hard-breaking long words. */
function wrap(text: string, width: number): string[] {
  const out: string[] = [];
  for (const paragraph of text.split('\n')) {
    if (paragraph === '') { out.push(''); continue; }
    let current = '';
    for (const word of paragraph.split(' ')) {
      const candidate = current ? `${current} ${word}` : word;
      if (candidate.length <= width) { current = candidate; continue; }
      if (current) { out.push(current); current = ''; }
      let rest = word;
      while (rest.length > width) { out.push(rest.slice(0, width)); rest = rest.slice(width); }
      current = rest;
    }
    if (current) out.push(current);
  }
  return out.length > 0 ? out : [''];
}

function labelFor(role: LineRole, model?: string, toolName?: string, fallback?: string): string {
  switch (role) {
    case 'user': return 'you';
    case 'error': return 'error';
    case 'thinking': return 'thinking';
    case 'tool': return toolName ? `tool · ${toolName}` : 'tool';
    default: return model ?? fallback ?? 'assistant';
  }
}

/**
 * markdown.ts names its highlights by role (cyan for code and headings, blue
 * for a link). The frame has one accent, so both land on it; green and red stay
 * as they are, because those two mean added and removed.
 */
const TONE: Record<string, string | undefined> = { cyan: PALETTE.accent, blue: PALETTE.accent };

/**
 * A run of styled text. Dim is the only tone a body has: colour is kept for
 * verdicts, so a paragraph of prose is never a colour decision.
 */
function SegmentText({ segments, dim }: { segments: readonly MarkdownSegment[]; dim?: boolean }): React.ReactElement {
  return <Text>{segments.map((segment, index) => (
    <Text key={index} bold={segment.bold} italic={segment.italic} strikethrough={segment.strikethrough} underline={segment.underline} dimColor={segment.dim ?? dim} color={segment.color ? TONE[segment.color] ?? segment.color : undefined}>{segment.text}</Text>
  ))}</Text>;
}

/**
 * Body of a tool card, rendered per tool type and folded to `budget` rows.
 *
 * It used to be `split('\n').slice(0, 14)`: the first fourteen rows and no
 * tail. A failing check prints its verdict in the last line, so the collapsed
 * card showed a wall of passing output and no reason for the failure. The fold
 * keeps the head, the last lines, and a count of what it left out.
 *
 * Everything here is output, so everything here is dim. A failed exit is the
 * one line that earns a colour, because it is the one line that means "stop".
 */
function renderToolBody(card: ToolCard, width: number, budget: number): React.ReactElement {
  const trail = card.trail;
  if (!trail) return card.summary ? <Text dimColor>{clip(card.summary, width)}</Text> : <Text dimColor>(no output)</Text>;
  if (looksLikeDiff(trail)) {
    const folded = foldRows(diffSegments(trail, width), budget);
    if (folded.hidden === 0) {
      return <>{folded.rows.map((segments, index) => <SegmentText key={index} segments={segments} dim />)}</>;
    }
    return <>
      <SegmentText segments={folded.rows[0] ?? []} dim />
      <Text dimColor>{FOLD_MARK(folded.hidden)}</Text>
      {folded.rows.slice(1).map((segments, index) => <SegmentText key={`t-${index}`} segments={segments} dim />)}
    </>;
  }
  const folded = fold(trail, budget);
  return <>{folded.rows.map((line, index) => {
    const exit = card.name === 'run_command' ? /^exit (\d+)/.exec(line) : null;
    const failed = exit !== null && exit[1] !== '0';
    return <Text key={index} dimColor={!failed} color={failed ? PALETTE.error : undefined}>{line.slice(0, width)}</Text>;
  })}</>;
}

/**
 * What a pending call would actually do, in one line: the command it would
 * run, the file it would write, or its arguments for anything else.
 */
function approvalSubject(action: ApprovalAction): string {
  const record = action.input as Record<string, unknown>;
  if (action.tool === 'run_command') return `$ ${String(record.command ?? '(no command given)')}`;
  if (action.tool === 'write_file') return String(record.path ?? '(unnamed file)');
  if (typeof record.path === 'string') return record.path;
  if (typeof record.query === 'string') return record.query;
  return JSON.stringify(record).slice(0, 120);
}

/**
 * One settled transcript entry, rendered exactly once into `<Static>` (native
 * scrollback): one gutter, one hierarchy, no frames.
 *
 * Your words are the bright ones and carry a `>` — nothing else in the
 * transcript is set bold. The model's reply is plain body text under a dim
 * byline, so the words read as the answer and the name reads as a footnote. A
 * note the harness wrote about itself is one dim line. That is the whole
 * hierarchy; before, every role had its own bullet and its own hue, which put
 * four colours in a conversation that only has two speakers.
 */
function TranscriptEntry({ line, width, fallbackModel, gap }: { line: Line; width: number; fallbackModel: string; gap: boolean }): React.ReactElement {
  if (line.role === 'user') {
    const rows = wrap(line.text, Math.max(8, width - 2));
    return <Box flexDirection="column" marginTop={1}>
      {rows.map((text, index) => <Text key={index} bold>{index === 0 ? '> ' : '  '}{text}</Text>)}
    </Box>;
  }
  if (line.role === 'tool') {
    const rows = wrap(line.text, Math.max(8, width - 2));
    return <Box flexDirection="column" marginTop={gap ? 1 : 0}>
      {rows.map((text, index) => <Text key={index} dimColor>{index === 0 ? '· ' : '  '}{text}</Text>)}
    </Box>;
  }
  if (line.role === 'error') {
    const rows = wrap(line.text, Math.max(8, width - 2));
    return <Box flexDirection="column" marginTop={1}>
      {rows.map((text, index) => <Text key={index}>
        {index === 0 ? <Text bold color={PALETTE.error}>FAIL </Text> : '     '}{text}
      </Text>)}
    </Box>;
  }
  const baseLabel = labelFor(line.role, line.model, line.toolName, fallbackModel);
  const byline = line.role === 'assistant' && line.provider
    ? `${baseLabel} · via ${line.provider}${line.fallback ? ' (failover)' : ''}`
    : line.role === 'thinking' ? 'thinking' : baseLabel;
  return <Box flexDirection="column" marginTop={1}>
    <Text dimColor>{byline}</Text>
    {renderMarkdown(line.text, width).map((segments, index) => <SegmentText key={index} segments={segments} dim={line.role === 'thinking'} />)}
    {line.saved ? <Text dimColor>{line.saved}</Text> : null}
  </Box>;
}

/** Shown until the first prompt: what the harness is pointed at, and how to drive it. */
export interface SidebarProps {
  width: number;
  model: string;
  mode: AgentMode;
  perm: PermissionMode;
  workspace: string;
  agents: readonly AgentLane[];
  todos: readonly TodoItem[];
  skills: number;
  plugins: number;
}

/**
 * The session panel, shown beside the live region on Ctrl+B.
 *
 * It carries what the conversation column should not have to: what is
 * running, what is queued, and what the turn has cost. The shape follows
 * OpenCode's session sidebar (MIT); the implementation is ours, because Ink
 * has neither a scrollbox nor absolute positioning, so it cannot scroll
 * independently or overlay the conversation.
 *
 * Sections are absent rather than empty. A heading with nothing under it
 * reads as something failing to load.
 */
function SidebarPanel(props: SidebarProps): React.ReactElement {
  const { width, model, mode, perm, workspace, agents, todos, skills, plugins } = props;
  const inner = Math.max(10, width - 4);
  // Two columns of slack, not one. At an exact fit Ink still wraps, and a
  // wrapped value in a 34-column panel shows as a stray blank line under a
  // bare label — measured, not reasoned about.
  const value = Math.max(6, inner - LABEL_WIDTH - 2);
  const shownTodos = todoRows(todos, 6, inner - 2);
  const moreTodos = overflowCount(todos.length, shownTodos.length);

  // One hairline, not a frame: the panel is a column beside the conversation
  // and the rule is the only thing that has to say so.
  return <Box flexDirection="column" width={width} borderStyle="single" borderColor={PALETTE.muted} borderTop={false} borderBottom={false} borderRight={false} paddingLeft={1}>
    <Text dimColor>session</Text>
    <Field label="model">{clip(model, value)}</Field>
    <Field label="mode">{mode}</Field>
    <Field label="perms">
      <Text color={mode === 'crazy' ? PALETTE.warn : PERM_COLOR(perm)}>{mode === 'crazy' ? 'bypass' : PERM_LABEL[perm]}</Text>
    </Field>
    <Field label="cwd">{shortenPath(workspace, value)}</Field>
    {skills > 0 && <Field label="skills">{clip(plugins > 0 ? `${skills} · ${plugins} plugins` : String(skills), value)}</Field>}

    {agents.length > 0 && <Box flexDirection="column" marginTop={1}>
      <Text dimColor>agents</Text>
      {agents.slice(-6).map((lane) => <Text key={lane.id}>
        <Text color={lane.status === 'error' ? PALETTE.error : undefined} dimColor={lane.status !== 'error'}>{lane.status === 'error' ? 'FAIL' : lane.status === 'done' ? 'ok  ' : '..  '}</Text>
        <Text dimColor>{clip(lane.label, inner - 5)}</Text>
      </Text>)}
    </Box>}

    {shownTodos.length > 0 && <Box flexDirection="column" marginTop={1}>
      <Text dimColor>plan</Text>
      {shownTodos.map((row) => <Text key={row.title} dimColor={!row.active} color={row.active ? PALETTE.accent : undefined}>
        {row.marker} {row.title}
      </Text>)}
      {moreTodos > 0 && <Text dimColor>+{moreTodos} more</Text>}
    </Box>}

    <Box marginTop={1}><Text dimColor>Ctrl+B hides this</Text></Box>
  </Box>;
}

interface HeroProps {
  width: number;
  endpoint: string;
  model: string;
  mode: AgentMode;
  perm: PermissionMode;
  workspace: string;
  sessions: readonly RecentSession[];
  skills: number;
  plugins: number;
  mcpTools: number;
}

/**
 * Width of the dim label column on the home screen. The value gets whatever is
 * left, and every caller has to subtract this: a value sized to the whole box
 * wraps onto a second line and the block stops being a fixed height.
 */
const LABEL_WIDTH = 10;

/** One labelled line: a dim fixed-width label, then the value. */
function Field({ label, children }: { label: string; children: React.ReactNode }): React.ReactElement {
  return <Text><Text dimColor>{label.padEnd(LABEL_WIDTH)}</Text>{children}</Text>;
}

/**
 * The home screen, shown while the transcript is empty.
 *
 * Two columns when the terminal is wide enough — what this session is on the
 * left, what you can pick up and what you can press on the right — stacking
 * below that rather than squeezing. Everything on it is read from the running
 * session: there is no placeholder copy and no invented "what's new" feed,
 * because a home screen that shows things which are not true is worse than a
 * plain one.
 */
export function Hero(props: HeroProps): React.ReactElement {
  const { width, endpoint, model, mode, perm, workspace, sessions, skills, plugins, mcpTools } = props;
  const wide = twoColumn(width);
  const outer = width;
  const column = wide ? Math.floor((outer - 3) / 2) : outer;
  const inner = Math.max(12, column - 4);

  // Values sit to the right of the label, so that is the room they actually get.
  const value = Math.max(8, inner - LABEL_WIDTH);
  // Whole parts, in order, while they fit. A value cut mid-word ("1 mcp…")
  // looks like a rendering fault, not a fact, so the tail is dropped instead.
  const withMcp = capabilityLine(skills, plugins, mcpTools);
  const withoutMcp = capabilityLine(skills, plugins, 0);
  const capability = withMcp.length <= value
    ? withMcp
    : withoutMcp.length <= value
      ? withoutMcp
      : (skills > 0 ? `${skills} skills` : '');
  const recent = recentRows(sessions, 4, Math.max(8, inner - 9));

  const session = <Box flexDirection="column" width={column}>
    <Text bold>omniharness <Text dimColor>{ownVersion()}</Text></Text>
    <Box marginTop={1} flexDirection="column">
      <Field label="workspace">{shortenPath(workspace, value)}</Field>
      <Field label="gateway">{shortenPath(endpoint, value)}</Field>
      <Field label="model">{clip(model, value)}</Field>
      <Field label="mode">{mode}</Field>
      <Field label="perms">
        <Text color={mode === 'crazy' ? PALETTE.warn : PERM_COLOR(perm)}>{mode === 'crazy' ? 'bypass' : PERM_LABEL[perm]}</Text>
      </Field>
      {capability !== '' && <Field label="loaded">{clip(capability, value)}</Field>}
    </Box>
  </Box>;

  // No frames on the home screen either. The two columns are held apart by the
  // gap and the headings; a box around each one made the first thing you see a
  // pair of crates.
  const aside = <Box flexDirection="column" width={column} marginLeft={wide ? 2 : 0} marginTop={wide ? 0 : 1}>
    {recent.length > 0 && <Box flexDirection="column" marginBottom={1}>
      <Text dimColor>recent</Text>
      {recent.map((row) => <Text key={row.name}>
        <Text dimColor>{row.age.padEnd(8)}</Text>{row.name}
      </Text>)}
      <Text dimColor>/sessions for all</Text>
    </Box>}
    <Box flexDirection="column">
      <Text dimColor>keys</Text>
      {/* Kept short enough to sit on one line in the narrow column: a wrapped
          key hint is harder to scan than no hint. */}
      <Text><Text color={PALETTE.accent}>{'Ctrl+E'.padEnd(LABEL_WIDTH)}</Text><Text dimColor>cycle mode</Text></Text>
      <Text><Text color={PALETTE.accent}>{'Shift+Tab'.padEnd(LABEL_WIDTH)}</Text><Text dimColor>cycle perms</Text></Text>
      <Text><Text color={PALETTE.accent}>{'Ctrl+O'.padEnd(LABEL_WIDTH)}</Text><Text dimColor>pick a model</Text></Text>
      <Text dimColor>/help for the rest</Text>
    </Box>
  </Box>;

  return <Box flexDirection="column" width={outer}>
    {/* flex-start so the shorter column does not stretch to the taller one
        and leave a tall empty frame. */}
    <Box flexDirection={wide ? 'row' : 'column'} alignItems="flex-start">
      {session}
      {aside}
    </Box>
  </Box>;
}

export function TerminalInterface({ engine }: Props): React.ReactElement {
  const { exit } = useApp();
  const { stdout } = useStdout();
  const { stdin } = useStdin();
  const [width, setWidth] = useState(() => widthOf(stdout));
  // Height has to be state for the same reason width is. Maximising and
  // then floating a window changes rows without necessarily changing
  // columns, and setting width to the value it already had re-renders
  // nothing — so the live region kept the height budget of the old
  // terminal and overran the viewport.
  const [rows, setRows] = useState(() => rowsOf(stdout));
  const [edit, setEdit] = useState({ value: '', cursor: 0 });
  const inputWidth = Math.max(16, Math.min(width, MAX_MEASURE) - 12);  // recomputed below once the split is known
  // Settled transcript. Rendered once each into <Static> — the terminal's own
  // scrollback is the history; there is no in-app viewport to scroll.
  const [lines, setLines] = useState<Line[]>(() => engine.state.messages.map(lineFromMessage));
  const [staticKey, setStaticKey] = useState(0); // bumped on /clear to reset <Static>
  const promptHistoryRef = useRef<string[]>([]);
  const historyIdxRef = useRef(-1);
  const syncPromptHistory = (next: string[]): void => { promptHistoryRef.current = next; };
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [pickerOpen, setPickerOpen] = useState(false);
  const [pickerItems, setPickerItems] = useState<readonly PickerItem[]>([]);
  const [pickerIndex, setPickerIndex] = useState(0);
  const [pickerError, setPickerError] = useState<string>();
  // Context windows the catalog states, keyed by model id. Empty until the
  // catalog has been read; the meter falls back to its own table meanwhile.
  const [windows, setWindows] = useState<WindowIndex>(() => new Map());
  const [mode, setMode] = useState<AgentMode>(engine.state.mode);
  const [permMode, setPermMode] = useState<PermissionMode>(engine.state.permissionMode ?? 'ask');
  const [approval, setApproval] = useState<ApprovalAction | null>(null);
  const approvalResolve = useRef<((decision: ApprovalResolution) => void) | null>(null);

  const [liveThink, setLiveThink] = useState('');
  const [liveAnswer, setLiveAnswer] = useState('');
  const [kitty, setKitty] = useState<boolean | null>(null);
  const [sessionsList, setSessionsList] = useState<{ name: string; savedAt: string; state?: string; costUSD?: number }[]>([]);
  const [sessionsOpen, setSessionsOpen] = useState(false);
  const [sessionsIndex, setSessionsIndex] = useState(0);
  const [taskQueue, setTaskQueue] = useState<readonly TodoItem[]>(engine.state.taskQueue);
  const [currentTool, setCurrentTool] = useState<string>();
  const [toolCards, setToolCards] = useState<readonly ToolCard[]>([]);
  const [expandedTool, setExpandedTool] = useState<string>();
  const [agents, setAgents] = useState<readonly AgentLane[]>([]);
  const runStartedAt = useRef<number | null>(null);
  const [now, setNow] = useState(() => Date.now());
  const queuedRef = useRef<{ prompt: string; attachSpec?: string } | null>(null);
  const [queued, setQueued] = useState<string>();
  // Recent snapshots for the home screen. Read once on mount and left
  // alone: the home screen is only on screen before the first turn.
  const [recentSessions, setRecentSessions] = useState<readonly RecentSession[]>([]);
  // Off by default: it is a second thing to read, and the conversation is
  // the first. Ctrl+B brings it in.
  const [sidebarWanted, setSidebarWanted] = useState(false);
  const [layoutDebug, setLayoutDebug] = useState(false);
  const syncRestoreRef = useRef<(() => void) | null>(null);

  const pushLine = (line: Line): void => setLines((current) => [...current, line]);
  const pushTool = (text: string, toolName = 'system'): void => pushLine({ role: 'tool', text, toolName });
  /** The gateway's own usage snapshot, read at the moment a fact is recorded. */
  const metricsNow = (): ReturnType<MastraEngine['client']['snapshotMetrics']> => engine.client.snapshotMetrics();

  /** Open the saved-session list, and say so when there is nothing to open. */
  const openSessions = (): void => {
    void listSessions(engine.state.workspace.root).then((found) => {
      setSessionsList(found);
      setSessionsIndex(0);
      setSessionsOpen(found.length > 0);
      if (found.length === 0) pushTool('no saved sessions — /save <name> keeps this one', 'sessions');
    });
  };

  useEffect(() => {
    let alive = true;
    void loadPromptHistory().then((history) => {
      if (alive && promptHistoryRef.current.length === 0) syncPromptHistory(history);
    }).catch(() => { /* history is best-effort */ });
    void listSessions(engine.state.workspace.root).then((found) => {
      if (alive) setRecentSessions(found);
    }).catch(() => { /* no snapshots is the common case, not a failure */ });
    void Promise.resolve().then(() => engine.client.listCatalog()).then((catalog) => {
      if (alive) setWindows(windowIndex(catalog));
    }).catch(() => { /* an unreadable catalog leaves the meter on its built-in table */ });
    return () => { alive = false; };
  }, []);

  useEffect(() => {
    // The real fix for a resize storm (maximise/restore firing a burst of
    // intermediate sizes) lives one layer down, in resizeDebounce.ts: it
    // coalesces delivery of the raw 'resize' event on the stream itself,
    // before Ink's own internal listener — which redraws unconditionally on
    // every tick, independent of any component state — ever sees it. This
    // handler can stay a plain listener because of that; by the time it
    // fires, the event has already been coalesced upstream.
    const onResize = (): void => {
      setWidth(widthOf(stdout));
      setRows(rowsOf(stdout));
    };
    stdout.on('resize', onResize);
    stdout.write(KITTY_PUSH);
    let kittyTimer: ReturnType<typeof setTimeout> | undefined;

    // Two independent probes, not one shared listener. They used to be a
    // single handler torn down together after 300ms, on the assumption both
    // replies would have arrived by then. Some terminals answer the
    // synchronized-output query well after that — observed landing right
    // around a resize, though the terminal's own reasons for the delay are
    // opaque from here — and a listener already removed cannot catch a late
    // reply. Two things followed from that: synchronized output silently
    // never turned on for the rest of the session, and the reply itself, with
    // nothing left to claim it, reached Ink's own useInput and got typed into
    // the input box as literal text (the isEncodedKey guard now recognises
    // and drops that shape regardless, but the actual fix is to keep
    // listening for it rather than lean on that alone).
    const onSyncProbe = (chunk: Buffer): void => {
      if (syncRestoreRef.current !== null) return;
      if (!isSyncOutputReply(chunk.toString())) return;
      syncRestoreRef.current = wrapSynchronizedOutput(stdout as unknown as { write: (c: unknown, ...r: unknown[]) => boolean });
      stdin?.off('data', onSyncProbe);
    };

    // The kitty check is a UI decision — whether Ctrl+letter and a distinct
    // Shift+Tab are available — that has to resolve one way or the other, so
    // it keeps a bounded timeout; "no answer in 300ms" is itself the answer.
    const onKittyProbe = (chunk: Buffer): void => {
      if (!isKittyQueryResponse(chunk.toString())) return;
      if (kittyTimer) clearTimeout(kittyTimer);
      stdin?.off('data', onKittyProbe);
      setKitty(true);
    };

    if (stdin) {
      stdin.on('data', onSyncProbe);
      stdin.on('data', onKittyProbe);
      kittyTimer = setTimeout(() => { setKitty(false); stdin.off('data', onKittyProbe); }, 300);
      stdout.write(SYNC_QUERY);
      stdout.write(KITTY_QUERY);
    } else {
      setKitty(false);
    }
    const unsubscribe = engine.subscribe((event: HarnessEvent) => {
      switch (event.type) {
        case 'thinking_delta': setLiveThink((current) => current + event.delta); break;
        case 'text_delta': setLiveAnswer((current) => current + event.delta); break;
        case 'thinking':
          if (event.text) pushLine({ role: 'thinking', text: event.text });
          setLiveThink('');
          break;
        case 'text':
          pushLine({
            role: 'assistant', text: event.content, model: event.model,
            provider: event.provider, fallback: event.fallback,
            saved: event.compression ? `${Math.round((1 - event.compression.ratio) * 100)}% saved (${event.compression.strategy.toUpperCase()}) · ${event.compression.savedTokens.toLocaleString()} tokens` : undefined,
          });
          setLiveAnswer('');
          break;
        case 'route':
          pushLine({
            role: 'tool', toolName: 'route',
            text: event.fallback
              ? `route · failover → ${event.provider ?? 'unknown'} (attempt ${event.attempts + 1})${event.reason ? ` · ${event.reason}` : ''}`
              : `route · ${event.provider ?? 'unknown'}`,
          });
          break;
        case 'agent':
          setAgents((current) => {
            const prev = current.find((lane) => lane.id === event.id);
            const next = current.filter((lane) => lane.id !== event.id);
            // Keep the last meaningful note when a status-only update carries none.
            next.push({ id: event.id, label: event.label, status: event.status, note: event.note ?? prev?.note });
            return next.sort((a, b) => a.id.localeCompare(b.id));
          });
          break;
        case 'tool_start':
          setToolCards((current) => [...current, {
            id: `tc-${Date.now().toString(36)}-${current.length}`, name: event.tool,
            target: describeTarget(event.tool, event.input), status: 'running',
            trail: typeof event.input === 'object' && event.input !== null
              && typeof (event.input as Record<string, unknown>).content === 'string'
              ? String((event.input as Record<string, unknown>).content) : undefined,
          }]);
          setCurrentTool(event.tool);
          break;
        case 'tool_result':
          setToolCards((current) => current.length === 0
            ? current
            : current.map((card, index) => index === current.length - 1
              ? { ...card, status: 'done', summary: event.summary, trail: card.trail ?? event.detail }
              : card));
          setCurrentTool(undefined);
          break;
        case 'todos':
          setTaskQueue(event.todos);
          break;
        case 'preview':
          pushLine({ role: 'tool', text: `preview: ${event.url}`, toolName: 'preview', url: event.url });
          break;
        case 'attach':
          pushLine({ role: 'tool', text: `attached: ${event.name} (${event.kind}, ${event.size} bytes)`, toolName: 'attach' });
          break;
      }
    });
    engine.setApprovalHandler((action) => new Promise<ApprovalResolution>((resolve) => {
      approvalResolve.current = resolve;
      setApproval(action);
    }));
    const onUnload = (): void => { engine.stop(); stdout.write(KITTY_POP); };
    process.on('exit', onUnload);
    return () => {
      if (kittyTimer) clearTimeout(kittyTimer);
      stdin?.off('data', onSyncProbe);
      stdin?.off('data', onKittyProbe);
      stdout.off('resize', onResize); // resizeDebounce cancels the coalesced timer on .off itself
      const pendingApproval = approvalResolve.current;
      approvalResolve.current = null;
      pendingApproval?.({ approved: false });
      engine.stop();
      unsubscribe();
      process.off('exit', onUnload);
      syncRestoreRef.current?.();
      syncRestoreRef.current = null;
      stdout.write(KITTY_POP);
    };
  }, [engine, stdout, stdin]);

  const loadPicker = async (): Promise<void> => {
    setPickerError(undefined);
    try {
      const [accountCombos, catalog] = await Promise.all([engine.client.listCombos(), engine.client.listCatalog()]);
      setWindows(windowIndex(catalog));
      const modelIds = catalog.map((entry) => entry.id);
      const items: PickerItem[] = [];
      for (const combo of accountCombos) {
        if (combo.name.trim() !== '' && !items.some((item) => item.id === combo.name)) {
          items.push({ id: combo.name, group: 'combos', strategy: combo.strategy });
        }
      }
      for (const id of [...new Set(modelIds.filter((id) => id.startsWith('auto/')))].sort()) {
        if (!items.some((item) => item.id === id)) items.push({ id, group: 'auto' });
      }
      setPickerItems(items);
      setPickerIndex(Math.max(0, items.findIndex((item) => item.id === engine.state.activeModel)));
    } catch (reason: unknown) {
      setPickerItems([]);
      setPickerError(reason instanceof Error ? reason.message : String(reason));
    }
  };

  const cycleMode = (): void => {
    const next = MODE_SEQ[(MODE_SEQ.indexOf(mode) + 1) % MODE_SEQ.length];
    setMode(next);
    engine.state.mode = next;
    pushTool(`mode → ${next}`, 'mode');
  };

  /** Shift+Tab cycles how tool approvals are handled (manual → accept edits → bypass). */
  const cyclePerm = (): void => {
    const next = PERM_SEQ[(PERM_SEQ.indexOf(permMode) + 1) % PERM_SEQ.length]!;
    setPermMode(next);
    engine.state.permissionMode = next;
    pushTool(`permissions → ${PERM_LABEL[next]}${mode === 'crazy' ? ' (crazy mode still bypasses)' : ''}`, 'permissions');
  };

  const approve = (approved: boolean, trust?: string): void => {
    const resolve = approvalResolve.current;
    setApproval(null); approvalResolve.current = null;
    resolve?.({ approved, trust });
  };

  /** Copy the most recent assistant reply to the clipboard via OSC 52. */
  const yankLastBlock = (): void => {
    const target = [...lines].reverse().find((entry) => entry.role === 'assistant') ?? lines[lines.length - 1];
    if (!target) return;
    const seq = osc52Copy(target.text);
    if (!seq) { pushTool('clipboard: block too large to copy', 'clipboard'); return; }
    try {
      stdout.write(seq);
      pushTool(`copied ${target.text.length} chars to clipboard`, 'clipboard');
    } catch { /* clipboard write is best-effort */ }
  };

  /** Kick off an engine run for `prompt`, attaching `attachSpec` files first when given. */
  const startRun = (prompt: string, attachSpec?: string): void => {
    setEdit({ value: '', cursor: 0 }); setBusy(true); setError(undefined);
    setToolCards([]);
    setExpandedTool(undefined);
    setAgents([]);
    if (runStartedAt.current === null) runStartedAt.current = Date.now();
    setNow(Date.now());
    historyIdxRef.current = -1;
    if (prompt) {
      syncPromptHistory([prompt, ...promptHistoryRef.current.filter((entry) => entry !== prompt)].slice(0, 200));
      void appendPromptHistory(prompt).catch(() => { /* best-effort */ });
    }
    if (!attachSpec) pushLine({ role: 'user', text: prompt });
    void (async (): Promise<void> => {
      try {
        if (attachSpec) await engine.attach(attachSpec.split(/\s+/).filter(Boolean));
        await engine.run(prompt);
        // CRAZY mode: once a plan exists, fan the rest of it out across parallel workers.
        if (engine.state.mode === 'crazy' && typeof engine.runSwarm === 'function') {
          const pending = engine.state.taskQueue.filter((item) => item.status === 'pending').length;
          if (pending >= 2) {
            setToolCards([]); // the planning turn's cards give way to the swarm rail
            setExpandedTool(undefined);
            await engine.runSwarm({ maxAgents: 3 });
          }
        }
      } catch (reason: unknown) {
        const message = reason instanceof Error ? reason.message : String(reason);
        setError(message); pushLine({ role: 'error', text: message });
      } finally {
        const startedAt = runStartedAt.current;
        setBusy(false);
        setCurrentTool(undefined);
        setToolCards((current) => current.map((card) => card.status === 'running' ? { ...card, status: 'error' } : card));
        setAgents((current) => current.map((lane) => lane.status === 'working' || lane.status === 'spawned' ? { ...lane, status: 'done' } : lane));
        runStartedAt.current = null;
        setLiveThink('');
        setLiveAnswer('');
        if (startedAt !== null && shouldNudgeOnFinish(Date.now() - startedAt)) {
          try { stdout.write(osc9Notify('OmniHarness — run finished')); stdout.write(BEL); } catch { /* nudge is best-effort */ }
        }
      }
    })();
  };

  /** ↑ walks older prompts, ↓ walks newer; ↓ past the newest clears the input. */
  const navigateHistory = (older: boolean): void => {
    const history = promptHistoryRef.current;
    if (history.length === 0) return;
    const idx = historyIdxRef.current;
    const next = older
      ? (idx < 0 ? 0 : Math.min(idx + 1, history.length - 1))
      : (idx <= 0 ? -1 : idx - 1);
    historyIdxRef.current = next;
    setEdit(next < 0 ? { value: '', cursor: 0 } : { value: history[next] ?? '', cursor: (history[next] ?? '').length });
  };

  const browsingHistory = (): boolean => historyIdxRef.current >= 0 || edit.value === '';

  /** Chapters: one per user turn, titled by the prompt's first line. */
  const chapters = (): { index: number; title: string }[] =>
    lines.flatMap((line, index) => line.role === 'user'
      ? [{ index, title: line.text.split('\n')[0]!.slice(0, 60) || '(empty prompt)' }]
      : []);

  const HELP: readonly string[] = [
    '/help — show commands',
    '/clear — start a fresh conversation',
    '/sessions — list saved sessions (enter to resume)',
    '/save <name> — snapshot the current session',
    '/forget <name> — delete a saved session',
    '/attach <files> — attach files to the next message',
    '/find <text> — list transcript lines containing <text>',
    '/chapters — list the turns in this session',
    'keys: Ctrl+O models · Ctrl+A sessions · Ctrl+E mode · Shift+Tab permissions (manual · accept edits · bypass) · Ctrl+B session panel · Ctrl+T expand a tool card · Ctrl+Y copy reply · Ctrl+L layout · ? help · Ctrl+C cancel/quit · up/down history',
    'history scrolls in your terminal · a prompt typed mid-run is queued and sent when the run ends',
  ];

  /** Apply a semantic key action, honoring the active overlay (approval, picker). */
  const applyAction = (action: KeyAction): void => {
    if (approval && action.kind !== 'submit' && action.kind !== 'escape' && action.kind !== 'ctrlC') return;
    if (sessionsOpen && action.kind !== 'submit' && action.kind !== 'escape' && action.kind !== 'ctrlA' && action.kind !== 'up' && action.kind !== 'down') return;
    if (pickerOpen && action.kind !== 'submit' && action.kind !== 'escape' && action.kind !== 'up' && action.kind !== 'down') return;
    switch (action.kind) {
      case 'submit':
        if (approval) { approve(true); return; }
        if (sessionsOpen) {
          const selected = sessionsList[sessionsIndex];
          if (selected) {
            void loadSnapshot(engine.state.workspace.root, selected.name).then((snapshot) => {
              if (snapshot == null) { pushLine({ role: 'error', text: `snapshot ${selected.name} is unreadable` }); return; }
              setStaticKey((k) => k + 1);
              setLines([...snapshot.messages.map(lineFromMessage), { role: 'tool', toolName: 'sessions', text: `session resumed: ${selected.name} (${snapshot.messages.length} messages)` }]);
              setTaskQueue(snapshot.taskQueue);
            });
          }
          setSessionsOpen(false);
          return;
        }
        if (pickerOpen) {
          const selected = pickerItems[pickerIndex];
          if (selected) {
            void engine.selectModel(selected.id);
            setPickerOpen(false);
            pushTool(`model → ${selected.id} (saved as default)`, 'model');
          }
          return;
        }
        {
          const raw = edit.value.trim();
          const attachMatch = /^\/attach\s+(.+)$/.exec(raw);
          if (raw === '/help') {
            HELP.forEach((text) => pushTool(text, 'help'));
            setEdit({ value: '', cursor: 0 }); historyIdxRef.current = -1;
            return;
          }
          const findMatch = /^\/find\s+(.+)$/.exec(raw);
          if (findMatch) {
            const needle = findMatch[1]!.toLowerCase();
            const hits = lines.filter((line) => line.text.toLowerCase().includes(needle));
            if (hits.length === 0) pushTool(`no match for "${findMatch[1]}"`, 'find');
            else {
              pushTool(`find "${findMatch[1]}" · ${hits.length} match${hits.length === 1 ? '' : 'es'}`, 'find');
              hits.slice(-6).forEach((hit) => pushTool(`  ${labelFor(hit.role, hit.model, hit.toolName)} · ${clip(hit.text.replace(/\n/g, ' '), Math.max(20, width - 16))}`, 'find'));
            }
            setEdit({ value: '', cursor: 0 }); historyIdxRef.current = -1;
            return;
          }
          if (raw === '/chapters' || raw === '/chapter') {
            const list = chapters();
            if (list.length === 0) pushTool('no chapters yet — each prompt starts one', 'chapters');
            else list.forEach((chapter, order) => pushTool(`${order + 1}. ${chapter.title}`, 'chapters'));
            setEdit({ value: '', cursor: 0 }); historyIdxRef.current = -1;
            return;
          }
          if (raw === '/sessions') {
            void listSessions(engine.state.workspace.root).then((sessions) => {
              setSessionsList(sessions);
              setSessionsIndex(0);
              setSessionsOpen(sessions.length > 0);
              if (sessions.length === 0) pushTool('no saved sessions — use /save <name> to snapshot this one', 'sessions');
            });
            setEdit({ value: '', cursor: 0 });
            return;
          }
          const saveMatch = /^\/save\s+([\w.-]+)$/.exec(raw);
          if (saveMatch) {
            const name = saveMatch[1]!;
            void saveSnapshot(engine.state.workspace.root, name, {
              messages: [...engine.state.messages], taskQueue: [...engine.state.taskQueue], savedAt: new Date().toISOString(),
              // Recorded so the session list can say how this ended and what it
              // cost. Absent metrics stay absent: an unpriced run writes no
              // cost, and the list then shows none rather than "$0".
              state: engine.state.taskStatus,
              ...(metricsNow().usage ? {
                usage: {
                  tokensIn: metricsNow().usage!.tokensIn,
                  tokensOut: metricsNow().usage!.tokensOut,
                  costUSD: metricsNow().usage!.costUsd,
                },
              } : {}),
            }).then(() => pushTool(`session saved: ${name}`, 'sessions'))
              .catch((reason: unknown) => pushLine({ role: 'error', text: `save failed: ${reason instanceof Error ? reason.message : String(reason)}` }));
            setEdit({ value: '', cursor: 0 });
            return;
          }
          const delMatch = /^\/forget\s+([\w.-]+)$/.exec(raw);
          if (delMatch) {
            void deleteSnapshot(engine.state.workspace.root, delMatch[1]!).then(() => pushTool(`session deleted: ${delMatch[1]}`, 'sessions'));
            setEdit({ value: '', cursor: 0 });
            return;
          }
          if (raw === '/clear') {
            historyIdxRef.current = -1;
            setTaskQueue([]);
            setError(undefined);
            setCurrentTool(undefined);
            setToolCards([]);
            setExpandedTool(undefined);
            setAgents([]);
            runStartedAt.current = null;
            setLiveThink('');
            setLiveAnswer('');
            syncPromptHistory([]);
            setStaticKey((k) => k + 1);
            setLines([]);
            void engine.clearHistory().catch(() => { /* best-effort */ });
            setEdit({ value: '', cursor: 0 });
            return;
          }
          const prompt = attachMatch ? '' : raw;
          const attachSpec = attachMatch ? attachMatch[1]! : undefined;
          if (!prompt && !attachSpec) return;
          if (busy) {
            queuedRef.current = { prompt, attachSpec };
            setQueued(prompt || `/attach ${attachSpec ?? ''}`.trim());
            setEdit({ value: '', cursor: 0 });
            historyIdxRef.current = -1;
            return;
          }
          startRun(prompt, attachSpec);
        }
        return;
      case 'escape':
        if (approval) { approve(false); return; }
        if (sessionsOpen) { setSessionsOpen(false); return; }
        if (pickerOpen) { setPickerOpen(false); return; }
        return;
      case 'ctrlC':
        if (busy) { engine.cancel(); return; }
        exit();
        return;
      case 'ctrlM': cycleMode(); return;
      case 'shiftTab': cyclePerm(); return;
      case 'ctrlO': setPickerOpen(true); void loadPicker(); return;
      case 'ctrlE': cycleMode(); return;
      case 'ctrlB': setSidebarWanted((on) => !on); return;
      case 'ctrlA':
        if (sessionsOpen) { setSessionsOpen(false); return; }
        openSessions();
        return;
      case 'help': HELP.forEach((text) => pushTool(text, 'help')); return;
      case 'up':
        if (sessionsOpen) { setSessionsIndex((current) => clamp(current - 1, 0, Math.max(0, sessionsList.length - 1))); return; }
        if (pickerOpen) { setPickerIndex((current) => clamp(current - 1, 0, Math.max(0, pickerItems.length - 1))); return; }
        if (!busy && promptHistoryRef.current.length > 0 && browsingHistory()) { navigateHistory(true); return; }
        setEdit((current) => ({ ...current, cursor: moveVerticalWrapped(current.value, current.cursor, -1, inputWidth) }));
        return;
      case 'down':
        if (sessionsOpen) { setSessionsIndex((current) => clamp(current + 1, 0, Math.max(0, sessionsList.length - 1))); return; }
        if (pickerOpen) { setPickerIndex((current) => clamp(current + 1, 0, Math.max(0, pickerItems.length - 1))); return; }
        if (!busy && browsingHistory()) { navigateHistory(false); return; }
        setEdit((current) => ({ ...current, cursor: moveVerticalWrapped(current.value, current.cursor, +1, inputWidth) }));
        return;
      case 'left': setEdit((current) => ({ ...current, cursor: moveHorizontal(current.value, current.cursor, -1) })); return;
      case 'right': setEdit((current) => ({ ...current, cursor: moveHorizontal(current.value, current.cursor, +1) })); return;
      case 'home': setEdit((current) => ({ ...current, cursor: lineStartAt(current.value, current.cursor) })); return;
      case 'end': setEdit((current) => ({ ...current, cursor: lineEndAt(current.value, current.cursor) })); return;
      case 'newline': setEdit((current) => insertAt(current.value, current.cursor, '\n')); return;
      case 'backspace': setEdit((current) => deleteBefore(current.value, current.cursor)); return;
      case 'delete': setEdit((current) => deleteAt(current.value, current.cursor)); return;
      case 'tab': setEdit((current) => insertAt(current.value, current.cursor, '\t')); return;
    }
  };

  useInput((value, key) => {
    if (approval) {
      if (value === 'y' || value === 'Y' || key.return) { approve(true); return; }
      if (value === 'n' || value === 'N' || key.escape) { approve(false); return; }
      if (value === 'a' || value === 'A') { approve(true, approval.scopes[approval.scopes.length - 1]?.id); return; }
      if (value === 't' || value === 'T') { approve(true, approval.scopes[0]?.id); return; }
      const digit = Number(value);
      if (Number.isInteger(digit) && digit >= 1 && digit <= approval.scopes.length) { approve(true, approval.scopes[digit - 1]?.id); return; }
      return;
    }
    if (key.ctrl && value === 'c') { applyAction({ kind: 'ctrlC' }); return; }
    if (key.ctrl && value.toLowerCase() === 'm') { applyAction({ kind: 'ctrlM' }); return; }
    if (key.ctrl && value.toLowerCase() === 'o') { applyAction({ kind: 'ctrlO' }); return; }
    if (key.ctrl && value.toLowerCase() === 'e') { applyAction({ kind: 'ctrlE' }); return; }
    if (key.ctrl && value.toLowerCase() === 'b') { applyAction({ kind: 'ctrlB' }); return; }
    if (key.ctrl && value.toLowerCase() === 'a') { applyAction({ kind: 'ctrlA' }); return; }
    // `?` opens help only on an empty prompt, as the Go cockpit does, so it
    // cannot swallow the first character of a question someone is typing.
    if (value === '?' && edit.value === '') { applyAction({ kind: 'help' }); return; }
    if (pickerOpen) {
      if (key.escape) { applyAction({ kind: 'escape' }); return; }
      if (key.upArrow || value === 'k') { applyAction({ kind: 'up' }); return; }
      if (key.downArrow || value === 'j') { applyAction({ kind: 'down' }); return; }
      if (key.return) { applyAction({ kind: 'submit' }); return; }
      return;
    }
    if (sessionsOpen) {
      if (key.escape) { applyAction({ kind: 'escape' }); return; }
      if (key.upArrow) { applyAction({ kind: 'up' }); return; }
      if (key.downArrow) { applyAction({ kind: 'down' }); return; }
      if (key.return) { applyAction({ kind: 'submit' }); return; }
      return;
    }
    if (key.ctrl && value.toLowerCase() === 'l') { setLayoutDebug((current) => !current); return; }
    if (key.ctrl && value.toLowerCase() === 'y') { yankLastBlock(); return; }
    if (key.ctrl && value.toLowerCase() === 't') {
      const latest = toolCards[toolCards.length - 1];
      setExpandedTool((current) => (latest && current === latest.id) ? undefined : (latest ? latest.id : undefined));
      return;
    }
    // Shift+Tab is owned by the raw-stdin listener (parseRawKey handles ESC[Z and
    // kitty ESC[9;2u); swallow it here so it never lands as a literal tab.
    if (key.tab && key.shift) return;
    if (key.tab) { applyAction({ kind: 'tab' }); return; }
    if (key.return) { applyAction({ kind: 'submit' }); return; }
    if (value === '\n') { applyAction({ kind: 'newline' }); return; }
    if (key.backspace) { applyAction({ kind: 'backspace' }); return; }
    if (key.escape) { applyAction({ kind: 'escape' }); return; }
    if (!key.upArrow && !key.downArrow && !key.leftArrow && !key.rightArrow) historyIdxRef.current = -1;
    if (key.upArrow) { applyAction({ kind: 'up' }); return; }
    if (key.downArrow) { applyAction({ kind: 'down' }); return; }
    if (key.leftArrow) { applyAction({ kind: 'left' }); return; }
    if (key.rightArrow) { applyAction({ kind: 'right' }); return; }
    if (value.length > 1 && !isEncodedKey(value)) { setEdit((current) => insertAt(current.value, current.cursor, normalizePaste(value))); return; }
    if (!key.ctrl && !key.meta && value && !isEncodedKey(value)) setEdit((current) => insertAt(current.value, current.cursor, value));
  });

  useEffect(() => {
    if (!stdin) return;
    const onData = (chunk: Buffer): void => {
      const action = parseRawKey(chunk.toString());
      if (action) applyAction(action);
    };
    stdin.on('data', onData);
    return () => { stdin.off('data', onData); };
  }, [stdin, applyAction]);

  useEffect(() => {
    if (!busy) return;
    const id = setInterval(() => setNow(Date.now()), 250);
    return () => clearInterval(id);
  }, [busy]);

  useEffect(() => {
    if (busy) return;
    const pending = queuedRef.current;
    if (!pending) return;
    queuedRef.current = null;
    setQueued(undefined);
    startRun(pending.prompt, pending.attachSpec);
  }, [busy]);

  const modeKey = kitty === true ? 'M' : 'E';
  const modeAccent = PALETTE.accent;
  // On a wide terminal the UI used to stretch edge to edge, which puts the
  // input box and the text you are reading at opposite ends of the screen.
  // Hold the content to a readable measure and centre it instead; below that
  // measure the gutter collapses and nothing changes.
  const sideMode = sidebarMode(width, sidebarWanted);
  // With the panel beside it the conversation gets what is left, so the
  // centred measure applies to the pair rather than to the text alone.
  const measure = Math.min(width, sideMode === 'split' ? MAX_MEASURE + SIDEBAR_WIDTH + 1 : MAX_MEASURE);
  const gutter = Math.max(2, Math.floor((width - measure) / 2));
  const convoWidth = conversationWidth(measure, sideMode);
  const contentWidth = Math.max(20, convoWidth - 6);
  const terminalRows = rows;

  const metrics = engine.client.snapshotMetrics();
  // The prompt tokens of the last completion, as the gateway counted them,
  // are the size of the context the next turn will carry.
  const contextTokens = metrics.usage?.contextTokens ?? 0;
  // Sized to the model that answered, when the gateway named one: an `auto/*`
  // engine or a combo can land anywhere, and the window is that model's.
  const meter = contextMeter(contextTokens, metrics.fallback.model ?? engine.state.activeModel, metrics.fallback.activeProvider, windows);
  const meterColor = meter.zone === 'danger' ? PALETTE.error : meter.zone === 'warn' ? PALETTE.warn : PALETTE.muted;
  const contextLabel = contextTokens > 0 ? `ctx [${meterBar(meter.fraction, 8)}] ${Math.round(meter.fraction * 100)}%` : '';
  const compression = metrics.compression.inputTokens > 0 ? `${Math.round((1 - metrics.compression.ratio) * 100)}% ${metrics.compression.strategy.toUpperCase()}` : '';

  // One place decides what the run is doing, from the engine's own status plus
  // the tool in flight. The footer reads it; nothing else describes state.
  const doneAgents = agents.filter((lane) => lane.status === 'done').length;
  const lastToolFailed = toolCards.length > 0 && toolCards[toolCards.length - 1]!.status === 'error';
  const runInput = { status: engine.state.taskStatus, busy, tool: currentTool, awaitingApproval: approval !== null, lastToolFailed };
  const stateWord = stateLabel(runState(runInput));
  const detail = doingLine(runInput);
  // The live line is on screen while the run is active, judged from the state
  // word rather than the local busy flag. The flag lags the engine: a tool can
  // already be in flight while it is still false, and the footer then named a
  // state with no spinner beside it.
  const live = stateWord === 'thinking' || stateWord === 'tool running'
    || stateWord === 'verifying' || stateWord === 'repairing'
    || stateWord === 'waiting for approval';
  const stateColor = stateWord === 'failed'
    ? PALETTE.error
    : stateWord === 'done'
      ? PALETTE.success
      : stateWord === 'waiting for approval'
        ? PALETTE.warn
        : stateWord === 'ready' || stateWord === 'cancelled'
          ? PALETTE.muted
          : modeAccent;
  const elapsedMs = busy && runStartedAt.current !== null ? Math.max(0, now - runStartedAt.current) : 0;
  const elapsed = busy
    ? (elapsedMs >= 60_000 ? `${Math.floor(elapsedMs / 60_000)}m${String(Math.floor((elapsedMs % 60_000) / 1000)).padStart(2, '0')}s` : `${Math.floor(elapsedMs / 1000)}s`)
    : '';
  // Seconds and money are shown only when they were measured. A cost nobody
  // priced is absent, not "$0"; the same for a token count nobody reported.
  const costLine = (metrics.usage?.costUsd ?? 0) > 0 ? formatCost(metrics.usage?.costUsd ?? 0) : '';
  const tokensIn = metrics.usage?.tokensIn ?? 0;
  const tokensOut = metrics.usage?.tokensOut ?? 0;
  const tokenLine = tokensIn > 0 || tokensOut > 0
    ? [tokensIn > 0 ? `${compactTokens(tokensIn)} in` : '', tokensOut > 0 ? `${compactTokens(tokensOut)} out` : ''].filter(Boolean).join(' · ')
    : '';
  // The facts beside the state word, in priority order and fitted to the row,
  // so the line never wraps: a state row that continues on a second line
  // stops reading as one line. Mode and permissions come last because they
  // are also on the session panel.
  const idleFacts = fitKeys([
    costLine, tokenLine, contextLabel,
    compression ? `saved ${compression}` : '',
    metrics.remainingQuota !== undefined ? `quota ${metrics.remainingQuota}` : '',
    agents.length > 0 ? `swarm ${doneAgents}/${agents.length}` : '',
    `${mode} · ${mode === 'crazy' ? 'bypass' : PERM_LABEL[permMode]}`,
  ].filter((part) => part !== ''), Math.max(0, contentWidth - stateWord.length - 3));
  // While a run is live the line is the verb and the clock; mode and spend come
  // back when it stops. Facts that never change are not news.
  const liveFacts = fitKeys(
    [costLine, tokenLine, contextLabel].filter((part) => part !== ''),
    Math.max(0, contentWidth - 28),
  );

  // Keys in priority order, fitted to the row. A narrow terminal shows fewer
  // keys rather than half of one, and `? help` sits near the front because it
  // is the key that explains the rest.
  const legend = fitKeys([
    'Enter send', '? help', `Ctrl+${modeKey} mode`, `Ctrl+C ${busy ? 'cancel' : 'quit'}`,
    'Ctrl+T expand', 'Ctrl+O models', 'Shift+Tab perms', 'Ctrl+B panel',
    'Ctrl+A sessions', 'Ctrl+J newline', 'Ctrl+Y copy',
  ], contentWidth);

  // What a pending edit would change, worked out once when the panel opens.
  const approvalPreview = useMemo(() => {
    if (approval === null || approval.tool !== 'write_file') return null;
    const content = approval.input.content;
    if (typeof content !== 'string') return null;
    const path = typeof approval.input.path === 'string' ? approval.input.path : '(unnamed)';
    const summary = lineDiff(approval.before, content, path);
    const width = Math.max(10, contentWidth - 4);
    // The diff gets what is left after the panel's own rows, the editor, the
    // footer and the terminal's chrome. On an 80×24 screen that is a handful
    // of rows; on a tall terminal it is the cap. A panel taller than the
    // viewport is what makes Ink redraw over the transcript above it.
    const budget = Math.max(4, Math.min(10, rows - 15));
    const folded = foldRows(diffSegments(summary.text, width), budget);
    return { path, change: changeLine(summary), tooLarge: summary.tooLarge, rows: folded.rows, hidden: folded.hidden, width };
  }, [approval, contentWidth, rows]);

  const savedRows = sessionRows(sessionsList, 8, Math.max(20, contentWidth - 4), now);
  // One name column, so the facts start on one vertical line down the list.
  const savedNameWidth = savedRows.reduce((max, row) => Math.max(max, [...row.name].length), 0);

  const editorLayout = useMemo(() => layoutEditor(edit.value, edit.cursor, inputWidth), [edit.value, edit.cursor, inputWidth]);
  const liveThinkLines = useMemo(() => renderMarkdown(liveThink, contentWidth), [liveThink, contentWidth]);
  const liveAnswerLines = useMemo(() => renderMarkdown(liveAnswer, contentWidth), [liveAnswer, contentWidth]);

  // Cap the streaming region so a long think/answer can't crowd out the chrome;
  // the complete text lands in <Static> once the event fires.
  // What fits. The old budget subtracted a fixed 14 rows of guesswork and
  // never bounded the sections it was competing with, so a short terminal
  // still produced a frame taller than itself.
  const view = planViewport({
    rows: terminalRows,
    editorLines: editorLayout.lines.length,
    toolCards: toolCards.length,
    todos: taskQueue.length,
    // While the approval panel is open it is the thing to read, so the home
    // screen and the queue give way to it rather than pushing it off screen.
    wantHero: lines.length === 0 && !busy && approval === null,
  });
  const liveBudget = view.liveLines;
  const liveThinkView = liveThinkLines.slice(-Math.max(2, Math.floor(liveBudget / 2)));
  const liveAnswerView = liveAnswerLines.slice(-liveBudget);


  const panel = <SidebarPanel
    width={SIDEBAR_WIDTH}
    model={engine.state.activeModel}
    mode={mode}
    perm={permMode}
    workspace={engine.state.workspace.root}
    agents={agents}
    todos={taskQueue}
    skills={engine.skills.length}
    plugins={new Set(engine.skills.map((skill) => skill.source).filter((source) => source !== undefined)).size}
  />;

  return <Box flexDirection="column" width={width} paddingLeft={gutter} paddingRight={gutter}>
    {/* Settled transcript → native scrollback.

        The panel cannot sit beside this. Ink writes Static output straight to
        the terminal, outside the layout, which is exactly what puts settled
        turns in real scrollback — so it is full width by construction. The
        panel sits beside the live region instead. OpenCode splits the whole
        view because its transcript is an in-layout scrollbox; the trade there
        is that its history is not in the terminal's own scrollback. */}
    <Static key={staticKey} items={lines}>
      {(line, index) => <TranscriptEntry
        key={index}
        line={line}
        width={contentWidth}
        fallbackModel={engine.state.activeModel}
        // A run of one-line notes (the help list) is one block. A blank line
        // before every note turned a list into a column of paragraphs.
        gap={index === 0 || lines[index - 1]?.role !== 'tool'}
      />}
    </Static>

    {sideMode === 'replace' && <Box marginBottom={1}>{panel}</Box>}

    <Box flexDirection="row" alignItems="flex-start">
    <Box flexDirection="column" width={sideMode === 'split' ? convoWidth : undefined} flexGrow={sideMode === 'split' ? 0 : 1}>
      {view.showHero && <Hero
        width={contentWidth + 2}
        endpoint={engine.client.endpoint ?? 'omniroute'}
        model={engine.state.activeModel}
        mode={mode}
        perm={permMode}
        workspace={engine.state.workspace.root}
        sessions={recentSessions}
        skills={engine.skills.length}
        plugins={new Set(engine.skills.map((skill) => skill.source).filter((source) => source !== undefined)).size}
        mcpTools={engine.mcpTools.length}
      />}

      {liveThink !== '' && <Box flexDirection="column" marginTop={1}>
        <Text dimColor>thinking</Text>
        {liveThinkView.map((segments, index) => <SegmentText key={index} segments={segments} dim />)}
      </Box>}
      {liveAnswer !== '' && <Box flexDirection="column" marginTop={1}>
        <Text dimColor>{engine.state.activeModel}</Text>
        {liveAnswerView.map((segments, index) => <SegmentText key={index} segments={segments} />)}
      </Box>}

      {(view.toolCards > 0 ? toolCards.slice(-view.toolCards) : []).map((card, cardIndex, shown) => {
        const expanded = expandedTool === card.id;
        // The newest finished call keeps three folded rows: its head, the
        // count of what is hidden, and its last line. Older cards collapse to
        // the head alone, so a run of twenty calls cannot fill the screen.
        const showBody = expanded || (approval === null && cardIndex === shown.length - 1 && card.status !== 'running' && card.trail !== undefined);
        const status: ToolStatus = card.status === 'running' ? 'running' : card.status === 'error' ? 'error' : 'done';
        const row = toolRow(
          card.name,
          // The `$` is the icon for a command, so the row does not say it twice.
          card.name === 'run_command' ? '' : toolVerb(card.name),
          card.target,
          status,
          contentWidth,
        );
        return <Box key={card.id} flexDirection="column">
          {/* One row: icon, verb, argument, state at the right edge. No card,
              no border — the indent under it is what groups the output with
              the call that produced it. */}
          <Text>
            <Text dimColor>{row.icon} </Text>
            <Text>{row.verb}</Text>
            {row.arg ? <Text dimColor>{row.verb ? ` ${row.arg}` : row.arg}</Text> : null}
            <Text>{row.pad}</Text>
            <Text color={status === 'error' ? PALETTE.error : undefined} dimColor={status !== 'error'}>{row.state}</Text>
          </Text>
          {showBody && <Box flexDirection="column" paddingLeft={4}>
            {renderToolBody(card, Math.max(10, contentWidth - 4), expanded ? 12 : 3)}
            {expanded ? <Text dimColor>Ctrl+T collapse</Text> : null}
          </Box>}
        </Box>;
      })}

      {sideMode === 'hidden' && agents.length > 0 && approval === null && <Box flexDirection="column" marginTop={1}>
        <Text><Text color={PALETTE.accent}>swarm</Text><Text dimColor>{` · ${doneAgents}/${agents.length} lanes done`}</Text></Text>
        {agents.map((lane) => {
          const glyph = lane.status === 'done' ? 'ok' : lane.status === 'error' ? 'FAIL' : lane.status === 'working' ? '..' : '--';
          const detail = lane.note ?? (lane.label !== lane.id ? lane.label : lane.status);
          return <Text key={lane.id}>
            <Text color={lane.status === 'error' ? PALETTE.error : undefined} dimColor={lane.status !== 'error'}>{glyph} </Text>
            <Text>{lane.id}</Text><Text dimColor>{`  ${clip(detail, Math.max(12, contentWidth - 8))}`}</Text>
          </Text>;
        })}
      </Box>}

      {sideMode === 'hidden' && taskQueue.length > 0 && approval === null && <Box flexDirection="column" marginTop={1}>
        <Text><Text color={PALETTE.accent}>plan</Text><Text dimColor>{` · ${taskQueue.filter((item) => item.status === 'done').length}/${taskQueue.length} done`}</Text></Text>
        {taskQueue.slice(-6).map((item) => {
          // Two wide, matching the sidebar, so the titles start in one column.
          const marker = item.status === 'done' ? 'ok' : item.status === 'active' ? '> ' : '- ';
          return <Text key={item.id} dimColor={item.status !== 'active'} color={item.status === 'active' ? PALETTE.accent : undefined}>{marker} {clip(item.title, contentWidth - 4)}</Text>;
        })}
      </Box>}

      {engine.state.preview && <Text><Text color={PALETTE.accent}>preview</Text><Text dimColor> live · {engine.state.preview.url}</Text></Text>}

      {sessionsOpen && <Box flexDirection="column" marginTop={1}>
        <Text><Text color={PALETTE.accent}>saved sessions</Text><Text dimColor> · up/down · enter resume · esc close</Text></Text>
        {savedRows.map((row, index) => (
          <Text key={row.name} dimColor={index !== sessionsIndex} color={index === sessionsIndex ? PALETTE.accent : undefined}>
            {index === sessionsIndex ? '> ' : '  '}{row.name.padEnd(savedNameWidth)}
            {/* The facts are facts, in every row: only the selection is the accent. */}
            {row.when ? <Text color={PALETTE.muted}>{`  ${row.when}`}</Text> : null}
            {row.state ? <Text color={PALETTE.muted}>{` · ${row.state}`}</Text> : null}
            {row.cost ? <Text color={PALETTE.muted}>{` · ${row.cost}`}</Text> : null}
          </Text>
        ))}
        {savedRows[sessionsIndex] ? <Text dimColor>{clip(resumeHint(savedRows[sessionsIndex]!.name), Math.max(16, contentWidth - 6))}</Text> : null}
      </Box>}

      {pickerOpen && <Box flexDirection="column" marginTop={1}>
        <Text><Text color={PALETTE.accent}>models</Text><Text dimColor> · up/down · enter select · esc close</Text></Text>
        {pickerError && <Text color={PALETTE.error}>{clip(pickerError, contentWidth)}</Text>}
        {pickerItems.length === 0 && !pickerError && <Text dimColor>no models returned by OmniRoute.</Text>}
        {pickerItems.map((item, index) => {
          const header = index === 0 || pickerItems[index - 1]!.group !== item.group
            ? <Text key={`h-${item.group}`} dimColor>{item.group === 'combos' ? 'your combos' : 'auto engine'}</Text>
            : null;
          return <Box key={item.id} flexDirection="column">{header}
            <Text dimColor={index !== pickerIndex} color={index === pickerIndex ? PALETTE.accent : undefined}>
              {index === pickerIndex ? '> ' : '  '}{item.id}
              {item.strategy ? <Text>{` · ${item.strategy}`}</Text> : null}
              {item.id === engine.state.activeModel ? '  *' : ''}
            </Text>
          </Box>;
        })}
      </Box>}

      {/* The approval panel says what will run, why it is being asked, and
          what a file write would change. The old panel printed the raw JSON
          arguments: enough to reconstruct the call if you knew the tool, and
          not enough for anyone else. */}
      {approval && <Box flexDirection="column" marginTop={1}>
        <Text><Text color={PALETTE.warn}>waiting for approval</Text><Text dimColor>{` · ${approval.tool}`}</Text></Text>
        <Text><Text dimColor>{'  why   '}</Text>{clip(approval.reason, Math.max(12, contentWidth - 8))}</Text>
        <Text><Text dimColor>{'  what  '}</Text>{clip(approvalSubject(approval), Math.max(12, contentWidth - 8))}</Text>
        {approvalPreview && <Box flexDirection="column">
          <Text dimColor>{clip(`  ${approvalPreview.path} · ${approvalPreview.change}`, Math.max(12, contentWidth - 4))}</Text>
          <Box flexDirection="column" paddingLeft={4}>
            {approvalPreview.tooLarge
              ? <Text dimColor>the new content is too large to diff — this write replaces the file</Text>
              : <>
                <SegmentText segments={approvalPreview.rows[0] ?? []} dim />
                {approvalPreview.hidden > 0 ? <Text dimColor>{FOLD_MARK(approvalPreview.hidden)}</Text> : null}
                {approvalPreview.rows.slice(1).map((segments, index) => <SegmentText key={`ap-${index}`} segments={segments} dim />)}
              </>}
          </Box>
        </Box>}
        {approval.scopes.map((scope, index) => <Text key={scope.id} dimColor>    {index + 1} · {clip(scope.label, Math.max(12, contentWidth - 6))}</Text>)}
        <Text dimColor>{fitKeys([
          'y approve once', 'a approve for this session', 'n or esc deny', `1–${approval.scopes.length} trust`,
        ], Math.max(20, contentWidth - 4))}</Text>
      </Box>}

      {layoutDebug && <Box flexDirection="column" marginTop={1}>
        <Text dimColor>layout · {width}×{terminalRows} · Ctrl+L to hide</Text>
        <Text dimColor>static entries {lines.length} · live budget {liveBudget} · think {liveThinkLines.length} · answer {liveAnswerLines.length}</Text>
        <Text dimColor>plan {taskQueue.length} · swarm {agents.length} · tool rows {toolCards.length} · editor rows {editorLayout.lines.length}</Text>
      </Box>}

      {queued && <Text color={PALETTE.warn}>queued · {clip(queued, Math.max(12, contentWidth - 12))}</Text>}

      {/* A rule, not a box: the input is a line you write on, and a frame
          around it made the emptiest part of the screen the loudest. */}
      <Box flexDirection="column" marginTop={1}>
        <Text dimColor>{'─'.repeat(Math.max(8, contentWidth))}</Text>
        {edit.value === ''
          ? <Text><Text color={error ? PALETTE.error : modeAccent}>{'>'}</Text> <Text dimColor>{busy ? 'type to queue the next task' : 'describe the work and press enter'}</Text></Text>
          : editorLayout.lines.map((text, index) => <Text key={index}>{index === 0 ? <Text color={modeAccent}>{'> '}</Text> : '  '}{text}</Text>)}
      </Box>

      {/* One short line, not a wrapped paragraph: this hint used to be two
          rows at 80 columns and pushed the footer off the screen. */}
      {kitty !== null && <Text dimColor>{clip(kitty ? 'Shift+Enter inserts a newline' : 'Ctrl+J inserts a newline', contentWidth)}</Text>}

      {/* One live line while working, one quiet line when it stops. The verb
          says what is happening now and the clock says it is still happening;
          mode, permissions and spend are not news during a run, so they come
          back when it ends. */}
      <Box flexDirection="column" marginTop={1}>
        {live
          ? <Text>
            <Text color={PALETTE.accent}><Spinner type="line" /></Text>
            <Text>{` ${detail || stateWord}`}</Text>
            {elapsed ? <Text dimColor>{` · ${elapsed}`}</Text> : null}
            {liveFacts ? <Text dimColor>{` · ${liveFacts}`}</Text> : null}
          </Text>
          : <Text>
            <Text color={stateColor}>{stateWord}</Text>
            {idleFacts ? <Text dimColor>{` · ${idleFacts}`}</Text> : null}
          </Text>}
        <Text dimColor>{legend}</Text>
      </Box>
    </Box>
    {sideMode === 'split' && <Box marginLeft={1}>{panel}</Box>}
    </Box>
  </Box>;
}
