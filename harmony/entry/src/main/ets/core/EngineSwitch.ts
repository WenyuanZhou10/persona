// Pure logic for Agent Engine Switch (`pending_switch`, `apply_switch`, `engine_history`),
// `<persona-context kind="engine-switch" ...>` divider parsing, read-only stretch slicing,
// and `ModelChangeDivider` exchange boundary analysis. Strict ArkTS compatible.
import type { TranscriptItem } from './Domain';
import { legacyContextTag } from './WireCompatibility';

export const LAUNCHER_SWITCH_FEATURE: string = 'launcher_switch';
export const ENGINE_SWITCH_FEATURE: string = 'engine_switch';
export const ENGINE_SWITCH_KIND: string = 'engine-switch';
export const SWITCH_SEND_WAIT_MS: number = 510000;

const LEADING_CONTEXT_TAG_RE: RegExp = new RegExp(
  '^<(persona-context|' + legacyContextTag + ')\\b([^>]*)>([\\s\\S]*?)<\\/(persona-context|' + legacyContextTag + ')>'
);

const SUPPORTED_ENGINES: readonly string[] = ['claude', 'codex', 'agy'];

export interface PendingSwitchInfo {
  launcher: string;
  model: string;
  effort: string;
  agent: string;
  at: string;
}

export interface EngineLegInfo {
  sessionId: string;
  agent: string;
  until: string;
}

export interface EngineSwitchContext {
  from: string;
  to: string;
  model: string;
  resumed: boolean;
  text: string;
}

export interface ParsedEngineSwitchText {
  engineSwitch?: EngineSwitchContext;
  remainingText: string;
}

export interface StretchSlice {
  legIndex: number;
  sessionId: string;
  agent: string;
  until: string;
  afterMs: number | undefined;
  beforeMs: number | undefined;
}

export interface ModelChangePoint {
  lineIndex: number;
  before: boolean;
  id: string;
  from: string;
  to: string;
  fromLabel: string;
  toLabel: string;
}

export interface ModelChangeCandidateLine {
  id: string;
  role: string;
  startsExchange: boolean;
  inFoldedRound: boolean;
  isSupervisionOrRecap: boolean;
  isUserNoticeOrImages: boolean;
  replyModel: string;
  replySeq: number;
}

export interface SessionHistoryLookupRow {
  group: string;
  manager: string;
  machine: string;
  sessionId: string;
  engineHistory: EngineLegInfo[];
}

export function atMs(stamp: string | undefined): number | undefined {
  if (!stamp) return undefined;
  const parsed = Date.parse(stamp);
  return Number.isFinite(parsed) ? parsed : undefined;
}

export function parsePendingSwitch(data: Record<string, Object>): PendingSwitchInfo | undefined {
  const raw = data['pending_switch'];
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  const rec = raw as Record<string, Object>;
  const launcher = typeof rec['launcher'] === 'string' ? (rec['launcher'] as string).trim() : '';
  if (!launcher) return undefined;
  return {
    launcher,
    model: typeof rec['model'] === 'string' ? (rec['model'] as string).trim() : '',
    effort: typeof rec['effort'] === 'string' ? (rec['effort'] as string).trim() : '',
    agent: typeof rec['agent'] === 'string' ? (rec['agent'] as string).trim() : '',
    at: typeof rec['at'] === 'string' ? (rec['at'] as string).trim() : ''
  };
}

export function parseEngineHistory(data: Record<string, Object>): EngineLegInfo[] {
  const raw = data['engine_history'];
  if (!Array.isArray(raw)) return [];
  const out: EngineLegInfo[] = [];
  for (const entry of raw as Object[]) {
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;
    const rec = entry as Record<string, Object>;
    const sessionId = typeof rec['session_id'] === 'string' ? (rec['session_id'] as string).trim() : '';
    const agent = typeof rec['agent'] === 'string' ? (rec['agent'] as string).trim() : '';
    const until = typeof rec['until'] === 'string' ? (rec['until'] as string).trim() : '';
    if (!sessionId) continue;
    out.push({ sessionId, agent, until });
  }
  return out;
}

export function stretchesKey(history: readonly EngineLegInfo[]): string {
  return history.filter((l: EngineLegInfo) => !!l.sessionId).map((l: EngineLegInfo) => l.sessionId + '@' + l.until).join('|');
}

export function engineSessionKey(machine: string, sessionId: string, group: string = '', manager: string = ''): string {
  return JSON.stringify([group, manager, machine, sessionId]);
}

/** Collects historical leg session identities referenced by another listed row's `engine_history` so list views hide them. */
export function historicalEngineSessionKeys(rows: readonly SessionHistoryLookupRow[]): Set<string> {
  const hidden = new Set<string>();
  for (const row of rows) {
    if (!row.engineHistory.length) continue;
    for (const leg of row.engineHistory) {
      if (!leg.sessionId || leg.sessionId === row.sessionId) continue;
      hidden.add(engineSessionKey(row.machine, leg.sessionId, row.group, row.manager));
      hidden.add(engineSessionKey(row.machine, leg.sessionId, '', ''));
    }
  }
  return hidden;
}

export function engineSwitchHome(
  rows: readonly SessionHistoryLookupRow[],
  machine: string,
  sessionId: string
): SessionHistoryLookupRow | undefined {
  if (!machine || !sessionId) return undefined;
  if (rows.some((r: SessionHistoryLookupRow) => r.machine === machine && r.sessionId === sessionId)) return undefined;
  return rows.find((r: SessionHistoryLookupRow) =>
    r.machine === machine && r.engineHistory.some((leg: EngineLegInfo) => leg.sessionId === sessionId)
  );
}

function unescapeXmlAttr(value: string): string {
  return value
    .replace(/&quot;/g, '"')
    .replace(/&apos;/g, '\'')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&amp;/g, '&');
}

function readXmlAttr(attrsRaw: string, attrName: string): string {
  const re = new RegExp('\\b' + attrName + '="([^"]*)"');
  const m = re.exec(attrsRaw);
  return m ? unescapeXmlAttr(m[1]).trim() : '';
}

export function engineSwitchOf(kind: string, attrsRaw: string, innerBody: string): EngineSwitchContext | undefined {
  if (kind !== ENGINE_SWITCH_KIND) return undefined;
  const from = readXmlAttr(attrsRaw, 'from').toLowerCase();
  const to = readXmlAttr(attrsRaw, 'to').toLowerCase();
  if (!from || !to || from === to) return undefined;
  if (!SUPPORTED_ENGINES.includes(from) || !SUPPORTED_ENGINES.includes(to)) return undefined;
  const model = readXmlAttr(attrsRaw, 'model');
  const resumed = readXmlAttr(attrsRaw, 'resumed') === '1';
  return { from, to, model, resumed, text: innerBody.trim() };
}

/**
 * Extracts leading `<persona-context kind="engine-switch" ...>...</persona-context>` blocks from user prompt text
 * while preserving non-engine `<persona-context>` blocks (forwards/quotes/workspaces) verbatim for Compatibility.ts.
 */
export function parseEngineSwitchText(input: string): ParsedEngineSwitchText {
  let remaining = input || '';
  let captured: EngineSwitchContext | undefined = undefined;
  const preservedPrefix: string[] = [];

  for (let i = 0; i < 32; i++) {
    const trimmedStart = remaining.replace(/^\s+/, '');
    const m = LEADING_CONTEXT_TAG_RE.exec(trimmedStart);
    if (!m || m[1] !== m[4]) break;
    const tag = m[1];
    const attrs = m[2];
    const body = m[3];
    const kind = readXmlAttr(attrs, 'kind');
    const sw = tag === 'persona-context' ? engineSwitchOf(kind, attrs, body) : undefined;
    if (sw && !captured) {
      captured = sw;
    } else {
      preservedPrefix.push(m[0]);
    }
    remaining = trimmedStart.slice(m[0].length).replace(/^\s+/, '');
  }

  const combinedRemaining = preservedPrefix.length
    ? preservedPrefix.join('\n') + (remaining ? '\n\n' + remaining : '')
    : (captured ? remaining : input);

  return {
    engineSwitch: captured,
    remainingText: combinedRemaining
  };
}

/** Computes `(afterMs, beforeMs]` time windows for each stretch in `engine_history` (#5054, supporting A -> B -> A). */
export function stretchWindows(history: readonly EngineLegInfo[]): StretchSlice[] {
  const windows: StretchSlice[] = [];
  for (let i = 0; i < history.length; i++) {
    const leg = history[i];
    if (!leg.sessionId) continue;
    let afterMs: number | undefined = undefined;
    for (let j = i - 1; j >= 0; j--) {
      const ts = atMs(history[j].until);
      if (ts !== undefined) {
        afterMs = ts;
        break;
      }
    }
    const beforeMs = atMs(leg.until);
    windows.push({
      legIndex: i,
      sessionId: leg.sessionId,
      agent: leg.agent,
      until: leg.until,
      afterMs,
      beforeMs
    });
  }
  return windows;
}

/** Splits an earlier session's transcript into per-stretch item groups when the same session appears in multiple stretches. */
export function splitStretches(
  items: readonly TranscriptItem[],
  history: readonly EngineLegInfo[],
  targetSessionId: string
): Map<number, TranscriptItem[]> {
  const result = new Map<number, TranscriptItem[]>();
  const allWindows = stretchWindows(history);
  const matching = allWindows.filter((w: StretchSlice) => w.sessionId === targetSessionId);
  if (!matching.length) return result;

  for (const w of matching) result.set(w.legIndex, []);
  let currentTs = items.map((item: TranscriptItem) => atMs(typeof item['ts'] === 'string' ? (item['ts'] as string) : undefined))
    .find((v: number | undefined) => v !== undefined);
  if (currentTs === undefined && matching.length === 1) {
    result.set(matching[0].legIndex, items.slice());
    return result;
  }
  for (const item of items) {
    const ts = atMs(typeof item['ts'] === 'string' ? (item['ts'] as string) : undefined);
    if (ts !== undefined) currentTs = ts;
    for (const w of matching) {
      const afterOk = w.afterMs === undefined || (currentTs !== undefined && currentTs > w.afterMs);
      const beforeOk = w.beforeMs === undefined || (currentTs !== undefined && currentTs <= w.beforeMs);
      if (afterOk && beforeOk) {
        result.get(w.legIndex)!.push(item);
        break;
      }
    }
  }
  return result;
}

/** Extracts live-stretch items when the currently active session ID also ran an earlier stretch (A -> B -> A). */
export function liveStretch(
  items: readonly TranscriptItem[],
  history: readonly EngineLegInfo[],
  liveSessionId: string
): TranscriptItem[] | undefined {
  const legs = history.filter((l: EngineLegInfo) => !!l.sessionId);
  if (!legs.length || !legs.some((l: EngineLegInfo) => l.sessionId === liveSessionId)) return undefined;
  const after = atMs(legs[legs.length - 1].until);
  let at = items.map((i: TranscriptItem) => atMs(typeof i['ts'] === 'string' ? (i['ts'] as string) : undefined))
    .find((v: number | undefined) => v !== undefined);
  return items.filter((i: TranscriptItem) => {
    const parsed = atMs(typeof i['ts'] === 'string' ? (i['ts'] as string) : undefined);
    if (parsed !== undefined) at = parsed;
    return at !== undefined && (after === undefined || at > after);
  });
}

export function bareModel(raw: string): string {
  const id = (raw || '').trim();
  const slash = id.lastIndexOf('/');
  const withoutProvider = slash >= 0 ? id.slice(slash + 1) : id;
  return withoutProvider.replace(/-\d{8}$/, '').replace(/\[1m\]$/i, '');
}

export function replyModelName(raw: string): string {
  const id = (raw || '').trim();
  if (!id || id === '<synthetic>') return '';
  const base = bareModel(id);
  const claude = /^claude-([a-z]+)-(\d+)(?:-(\d+))?/i.exec(base);
  if (claude) {
    const family = claude[1].charAt(0).toUpperCase() + claude[1].slice(1).toLowerCase();
    const version = claude[3] ? claude[2] + '.' + claude[3] : claude[2];
    const suffix = /\[1m\]$/i.test(id) ? ' (1M)' : '';
    return family + ' ' + version + suffix;
  }
  if (/^gpt-/i.test(base)) {
    return 'GPT-' + base.slice(4);
  }
  const gemini = /^gemini-([0-9.]+)-([a-z0-9-]+)/i.exec(base);
  if (gemini) {
    const variant = gemini[2].split('-').map((p: string) => p.charAt(0).toUpperCase() + p.slice(1)).join(' ');
    return 'Gemini ' + gemini[1] + ' ' + variant;
  }
  return base;
}

export function normalizeReplyModel(raw: string): string {
  const trimmed = (raw || '').trim();
  return !trimmed || trimmed === '<synthetic>' ? '' : trimmed;
}

function modelEquals(aId: string, bId: string): boolean {
  const aCanonical = bareModel(aId).toLowerCase();
  const bCanonical = bareModel(bId).toLowerCase();
  if (aCanonical === bCanonical) return true;
  return replyModelName(aId) === replyModelName(bId);
}

/** Identifies exchange boundaries where consecutive assistant replies use different canonical models (`ModelChangeDivider`). */
export function markModelChanges(lines: readonly ModelChangeCandidateLine[]): ModelChangePoint[] {
  let previousId = '';
  const marks: ModelChangePoint[] = [];
  let start = 0;
  let boundary = -1;
  let before = false;

  const finish = (end: number): void => {
    if (end <= start) {
      start = end;
      return;
    }
    let latestModel = '';
    let latestSeq = -1;
    for (let i = start; i < end; i++) {
      const line = lines[i];
      if (line.inFoldedRound || line.isSupervisionOrRecap) continue;
      const modelId = normalizeReplyModel(line.replyModel);
      if (!modelId) continue;
      if (!latestModel || line.replySeq >= latestSeq) {
        latestModel = modelId;
        latestSeq = line.replySeq;
      }
    }
    start = end;
    if (!latestModel) return;
    const prev = previousId;
    previousId = latestModel;
    if (!prev || modelEquals(prev, latestModel) || boundary < 0) return;
    marks.push({
      lineIndex: boundary,
      before,
      id: 'mc-' + lines[boundary].id,
      from: prev,
      to: latestModel,
      fromLabel: replyModelName(prev),
      toLabel: replyModelName(latestModel)
    });
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (line.inFoldedRound) continue;
    const opening = line.role === 'user';
    if (opening || line.startsExchange) {
      finish(i);
      boundary = i;
      before = opening ? false : !line.isUserNoticeOrImages;
    }
  }
  finish(lines.length);
  return marks;
}
