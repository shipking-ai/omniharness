/**
 * Semantic colour palette + theme resolution for the TUI.
 *
 * Pure module: exposes one set of named roles (accent, muted, success, warn,
 * error, info) as Ink color values. Theme selection:
 *   - NO_COLOR (any value)  → ANSI-16 named colors, no truecolor
 *   - OMNIHARNESS_THEME     → 'light' | 'dark' (default 'dark')
 *   - COLORTERM             → truecolor (24-bit hex) when 'truecolor'|'24bit'
 * Light themes swap the hex set only; ANSI-16 fallbacks are shared so the UI
 * never depends on truecolor support and never renders unreadable text.
 *
 * The roles are still six because callers name them, but they no longer paint
 * six kinds of thing. There is one accent, used for the one thing that matters
 * on a screen; secondary text is the single muted grey, not a colour per kind;
 * and success/warn/error are reserved for verdicts — a state word, a failed
 * check, a diff mark. A role that is used as decoration is a role that has
 * stopped meaning anything.
 */

export interface Palette {
  accent: string;
  muted: string;
  success: string;
  warn: string;
  error: string;
  info: string;
}

export type ThemeName = 'dark' | 'light';

/**
 * Dark truecolor palette — one teal accent over a neutral grey, with verdict
 * colours kept low-saturation so none of them shout across the transcript.
 */
const DARK_TRUE: Palette = {
  accent: '#5ecfc0',
  muted: '#7c8493',
  success: '#8ac47c',
  warn: '#d3a94a',
  error: '#e0687c',
  // No second highlight hue: a second one competed with the accent and made
  // "your words" and "the model's words" look like two products.
  info: '#5ecfc0',
};

/** Light truecolor palette — darker text on light backgrounds, same hue roles. */
const LIGHT_TRUE: Palette = {
  accent: '#1f6f63',
  muted: '#5a616d',
  success: '#3f7d23',
  warn: '#8a5f0a',
  error: '#b3344e',
  info: '#1f6f63',
};

/** ANSI-16 fallback shared by both themes (named colors adapt per terminal). */
const ANSI_16: Palette = {
  accent: 'blue',
  muted: 'gray',
  success: 'green',
  warn: 'yellow',
  error: 'red',
  info: 'blue',
};

/** Whether the terminal supports 24-bit color per the COLORTERM convention. */
export function supportsTrueColor(env: Record<string, string | undefined> = process.env): boolean {
  const colorTerm = env.COLORTERM;
  return colorTerm === 'truecolor' || colorTerm === '24bit';
}

/** Resolve the theme name: explicit setting wins, then dark default. */
export function themeName(env: Record<string, string | undefined> = process.env): ThemeName {
  return env.OMNIHARNESS_THEME === 'light' ? 'light' : 'dark';
}

/** Resolve the semantic palette for the current terminal environment. */
export function palette(env: Record<string, string | undefined> = process.env): Palette {
  if (env.NO_COLOR !== undefined && env.NO_COLOR !== '') return { ...ANSI_16 };
  if (!supportsTrueColor(env)) return { ...ANSI_16 };
  return { ...(themeName(env) === 'light' ? LIGHT_TRUE : DARK_TRUE) };
}
