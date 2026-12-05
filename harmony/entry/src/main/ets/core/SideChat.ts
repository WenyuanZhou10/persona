// Pure logic for Assistant read-only side chats (#21873) and Agent side chats (#19005).
// Kept ArkTS-compatible and host-testable without OHOS UI dependencies.

export const SIDE_CHAT_FEATURE: string = 'session_side';
export const ASSISTANT_ASIDE_FEATURE: string = 'assistant_aside';
export const ASIDE_ORIGIN: string = 'aside';
export const SIDE_TEXT_MAX: number = 32000;

export interface SideChatEligibility {
  assistant: boolean;
  archived?: boolean;
  deleted?: boolean;
  starting?: boolean;
  guest?: boolean;
  space?: string;
  origin?: string;
  meeting?: boolean;
  isSubagent?: boolean;
  isBackgroundSupervisor?: boolean;
  sourceKind?: string;
  agent?: string;
  launcher?: string;
  sessionId: string;
  machineId?: string;
  foldedUnder?: string;
  viewerRole?: string;
}

export interface SideChatTarget {
  assistant: boolean;
  sessionId: string;
  machineId: string;
  foldedUnder?: string;
}

export interface SideChatResult {
  sessionId: string;
  sendError: string;
}

export interface SidePromptValidation {
  valid: boolean;
  trimmed: string;
  errorKey: string;
}

export function isAside(assistant: boolean | undefined, origin: string | undefined): boolean {
  return assistant !== false && (origin || '').trim() === ASIDE_ORIGIN;
}

export function isSupportedAsideEngine(agent: string = '', launcher: string = '', sourceKind: string = ''): boolean {
  if ((sourceKind || '').trim() === 'runtime') return false;
  const rawAgent = (agent || '').trim().toLowerCase().replace(/[\s._-]+/g, '');
  const rawLauncher = (launcher || '').trim().toLowerCase().replace(/[\s._-]+/g, '');
  const candidate = rawAgent || rawLauncher;
  if (!candidate) return true;
  if (candidate === 'claude' || candidate === 'claudecode') return true;
  if (candidate === 'codex' || candidate === 'codexapp' || candidate === 'codexcli') return true;
  if (candidate.startsWith('claude') || candidate.startsWith('codex')) return true;
  return false;
}

export function canAskOnTheSide(input: SideChatEligibility | undefined, features: readonly string[]): boolean {
  if (!input || !input.sessionId) return false;
  if (input.archived || input.deleted || input.starting) return false;
  const role = (input.viewerRole || '').trim().toLowerCase();
  if (role === 'answer_only' || role === 'read_only') return false;

  if (input.assistant) {
    if (!features.includes(ASSISTANT_ASIDE_FEATURE)) return false;
    if (input.guest) return false;
    if ((input.space || '').trim().length > 0) return false;
    if (input.meeting) return false;
    if (input.isBackgroundSupervisor) return false;
    const origin = (input.origin || '').trim();
    if (origin === 'inbox' || origin === ASIDE_ORIGIN || origin === 'task' || origin === 'meeting') return false;
    return isSupportedAsideEngine(input.agent, input.launcher, input.sourceKind);
  }

  if (!features.includes(SIDE_CHAT_FEATURE)) return false;
  if (input.isSubagent) return false;
  if (input.sessionId.includes('@')) return false;
  return (input.machineId || '').trim().length > 0;
}

export function sideChatPath(target: SideChatTarget): string {
  if (target.assistant) {
    return '/api/v1/assistant/conversations/' + encodeURIComponent(target.sessionId) + '/aside';
  }
  return '/api/v1/sessions/' + encodeURIComponent(target.machineId) + '/' + encodeURIComponent(target.sessionId) + '/fork';
}

export function validateSidePrompt(rawText: string): SidePromptValidation {
  const trimmed = (rawText || '').trim();
  if (!trimmed) return { valid: false, trimmed: '', errorKey: 'side_chat_text_required' };
  const runeCount = Array.from(trimmed).length;
  if (runeCount > SIDE_TEXT_MAX) return { valid: false, trimmed, errorKey: 'side_chat_text_too_long' };
  return { valid: true, trimmed, errorKey: '' };
}

export function buildSideChatPayload(
  assistant: boolean,
  text: string,
  lang: string,
  clientMsgId: string,
  machineId: string = ''
): Record<string, Object> {
  const payload: Record<string, Object> = {};
  if (!assistant) payload['side'] = true;
  payload['text'] = text.trim();
  if (lang.trim()) payload['lang'] = lang.trim();
  if (clientMsgId.trim()) payload['client_msg_id'] = clientMsgId.trim();
  if (assistant && machineId.trim()) payload['machine_id'] = machineId.trim();
  return payload;
}

export function parseSideChatResult(raw: Record<string, Object>): SideChatResult {
  const sid = typeof raw['session_id'] === 'string' ? (raw['session_id'] as string).trim() : '';
  const sendError = typeof raw['send_error'] === 'string' ? (raw['send_error'] as string).trim() : '';
  return { sessionId: sid, sendError };
}

export function sideParentOf(target: SideChatTarget): string {
  return (target.foldedUnder || '').trim() || target.sessionId;
}

export function mapSideChatError(status: number, code: string, userMessage: string, assistant: boolean): string {
  const normalizedCode = (code || '').trim().toLowerCase();
  if (normalizedCode === 'aside_text_required') return 'side_chat_text_required';
  if (normalizedCode === 'aside_text_too_long' || normalizedCode === 'side_text_too_long') return 'side_chat_text_too_long';
  if (normalizedCode === 'aside_unsupported') return 'side_chat_aside_unsupported';
  if (normalizedCode === 'side_unsupported') return 'side_chat_side_unsupported';
  if (status === 409) return assistant ? 'side_chat_aside_unsupported' : 'side_chat_side_unsupported';
  if (status === 403) return 'permission_denied';
  if (userMessage && userMessage.trim()) return userMessage.trim();
  return 'side_chat_failed';
}

export function buildSideQuoteContextJson(
  sideTitle: string,
  sideSessionId: string,
  sideMachineId: string,
  replyText: string,
  prefixLabel: string
): string {
  const title = sideTitle.trim() ? prefixLabel + ' · ' + sideTitle.trim() : prefixLabel;
  const ref: Record<string, Object> = {};
  ref['kind'] = 'quote';
  ref['title'] = title;
  ref['url'] = '';
  ref['msg'] = sideSessionId;
  ref['part'] = 'selection';
  ref['text'] = replyText.trim();
  if (sideMachineId) ref['machine_id'] = sideMachineId;
  const envelope: Record<string, Object> = {};
  envelope['contexts'] = [ref];
  return JSON.stringify(envelope);
}
