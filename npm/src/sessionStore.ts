import { mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import type { HarnessMessage, TodoItem } from './types/index.js';

/**
 * What a session cost, as the gateway measured it when it was saved.
 *
 * Every field is optional, and an absent one is left out rather than
exported as zero: a snapshot with no cost must not read as a free session.
 */
export interface StoredUsage {
  tokensIn?: number;
  tokensOut?: number;
  costUSD?: number;
}

export interface StoredSession {
  messages: HarnessMessage[];
  taskQueue: TodoItem[];
  savedAt: string;
  /**
   * Read-only facts about how the session ended. Both were added after the
   * first snapshots were written, so both are optional: an old file has
   * neither, and the session list shows nothing for them rather than guessing.
   */
  usage?: StoredUsage;
  state?: string;
}

const SESSION_FILE = 'session.json';

function sessionPath(root: string): string {
  return join(root, '.omniharness', SESSION_FILE);
}

/** Load the previous session; null when none exists or the file is unreadable/corrupt. */
export async function loadSession(root: string): Promise<StoredSession | null> {
  try {
    const raw = await readFile(sessionPath(root), 'utf8');
    const data: unknown = JSON.parse(raw);
    if (typeof data !== 'object' || data === null) return null;
    const messages = (data as { messages?: unknown }).messages;
    if (!Array.isArray(messages)) return null;
    const clean: HarnessMessage[] = [];
    for (const message of messages) {
      const candidate = message as Partial<HarnessMessage>;
      if (
        typeof candidate?.role === 'string' &&
        typeof candidate?.content === 'string' &&
        typeof candidate?.createdAt === 'string'
      ) {
        const base: HarnessMessage = { role: candidate.role as HarnessMessage['role'], content: candidate.content, createdAt: candidate.createdAt };
        if (typeof candidate.model === 'string') base.model = candidate.model;
        if (typeof candidate.toolName === 'string') base.toolName = candidate.toolName;
        clean.push(base);
      }
    }
    const queueRaw = (data as { taskQueue?: unknown }).taskQueue;
    const taskQueue: TodoItem[] = Array.isArray(queueRaw)
      ? queueRaw
          .filter((item): item is TodoItem =>
            typeof (item as TodoItem)?.id === 'string' &&
            typeof (item as TodoItem).title === 'string' &&
            typeof (item as TodoItem).status === 'string')
          .map((item) => ({ id: item.id, title: item.title, status: item.status }))
      : [];
    const session: StoredSession = { messages: clean, taskQueue, savedAt: String((data as { savedAt?: unknown }).savedAt ?? '') };
    // Copied across only when present and well-formed; a snapshot written
    // before these existed loads exactly as it did.
    const state = (data as { state?: unknown }).state;
    if (typeof state === 'string' && state !== '') session.state = state;
    const usageRaw = (data as { usage?: unknown }).usage;
    if (typeof usageRaw === 'object' && usageRaw !== null) {
      const usage: StoredUsage = {};
      for (const key of ['tokensIn', 'tokensOut', 'costUSD'] as const) {
        const value = (usageRaw as Record<string, unknown>)[key];
        if (typeof value === 'number' && Number.isFinite(value) && value >= 0) usage[key] = value;
      }
      if (Object.keys(usage).length > 0) session.usage = usage;
    }
    return session;
  } catch {
    return null;
  }
}

/** Persist the current session (callers treat failures as best-effort). */
export async function saveSession(root: string, session: StoredSession): Promise<void> {
  await mkdir(join(root, '.omniharness'), { recursive: true });
  await writeFile(sessionPath(root), JSON.stringify(session, null, 2), 'utf8');
}

/** Remove the persisted session (used by /clear). */
export async function clearSession(root: string): Promise<void> {
  try {
    await rm(sessionPath(root), { force: true });
  } catch { /* best-effort: no session file to remove */ }
}
