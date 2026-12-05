/**
 * Pure TypeScript helpers for `#21333` External Claude Fork / Takeover:
 * - Reads `Session.capabilities.claude_takeover` (`{ running, can_resume, reason? }`)
 * - Prepare (`GET /api/v1/machines/{mid}/claude/{sid}/takeover`)
 * - Commit (`POST /api/v1/machines/{mid}/claude/{sid}/takeover` with `{ token, confirm_stop }`)
 * - Refusal handling (`claude_takeover_fork_only`, `claude_takeover_expired`, `claude_takeover_changed`,
 *   `claude_takeover_confirmation_required`, `claude_takeover_unsupported`)
 * - Fallback fork (`POST /api/v1/sessions/{mid}/{sid}/fork` with `{ at?, side? }`)
 *
 * Zero ArkUI imports so Node host tests and ArkTS can import directly.
 */

export type ClaudeTakeoverReason = 'desktop' | 'writer_busy' | 'unavailable' | string;

export type ClaudeTakeoverRefusalKind =
  | 'fork_only'
  | 'expired'
  | 'changed'
  | 'confirmation_required'
  | 'unsupported'
  | 'forbidden'
  | 'failed';

export interface ClaudeTakeoverCapability {
  readonly running: boolean;
  readonly can_resume: boolean;
  readonly reason: string;
}

export interface ClaudeTakeoverPlan {
  readonly running: boolean;
  readonly can_resume: boolean;
  readonly reason: string;
  readonly token: string;
}

export interface ClaudeTakeoverErrorInfo {
  readonly kind: ClaudeTakeoverRefusalKind;
  readonly code: string;
  readonly messageKey: string;
  readonly offerForkFallback: boolean;
  readonly retryPrepare: boolean;
}

export const CLAUDE_TAKEOVER_CODE_FORK_ONLY: string = 'claude_takeover_fork_only';
export const CLAUDE_TAKEOVER_CODE_EXPIRED: string = 'claude_takeover_expired';
export const CLAUDE_TAKEOVER_CODE_CHANGED: string = 'claude_takeover_changed';
export const CLAUDE_TAKEOVER_CODE_CONFIRM_REQUIRED: string = 'claude_takeover_confirmation_required';
export const CLAUDE_TAKEOVER_CODE_UNSUPPORTED: string = 'claude_takeover_unsupported';
export const CLAUDE_TAKEOVER_CODE_USER_ONLY: string = 'user_confirmation_required';

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function str(rec: Record<string, Object>, key: string, fallback: string = ''): string {
  const value = rec[key];
  return typeof value === 'string' ? value : fallback;
}

function bool(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const value = rec[key];
  return typeof value === 'boolean' ? value : fallback;
}

export function extractClaudeTakeoverCapability(
  sessionData: Record<string, Object> | undefined
): ClaudeTakeoverCapability | null {
  if (!sessionData) return null;
  const caps = asRecord(sessionData['capabilities']);
  const raw = asRecord(caps['claude_takeover']);
  if (Object.keys(raw).length === 0) return null;
  if (typeof raw['running'] !== 'boolean' && typeof raw['can_resume'] !== 'boolean') return null;
  return {
    running: bool(raw, 'running', false),
    can_resume: bool(raw, 'can_resume', false),
    reason: str(raw, 'reason').trim()
  };
}

export function isClaudeTakeoverOffered(
  connected: boolean,
  rowKind: string,
  machineId: string,
  canSend: boolean,
  sessionData: Record<string, Object> | undefined
): boolean {
  if (!connected || rowKind !== 'session' || !machineId || canSend || !sessionData) return false;
  if (bool(sessionData, 'assistant', false) || bool(sessionData, 'archived', false) || bool(sessionData, 'deleted', false)) {
    return false;
  }
  return extractClaudeTakeoverCapability(sessionData) !== null;
}

export function canForkFallbackForClaudeTakeover(
  sessionData: Record<string, Object> | undefined
): boolean {
  if (!sessionData) return false;
  return bool(sessionData, 'can_fork', false);
}

export function claudeTakeoverPath(machineId: string, sessionId: string): string {
  return '/api/v1/machines/' + encodeURIComponent((machineId || '').trim()) +
    '/claude/' + encodeURIComponent((sessionId || '').trim()) + '/takeover';
}

export function claudeForkFallbackPath(machineId: string, sessionId: string): string {
  return '/api/v1/sessions/' + encodeURIComponent((machineId || '').trim()) +
    '/' + encodeURIComponent((sessionId || '').trim()) + '/fork';
}

export function parseClaudeTakeoverPlan(raw: Record<string, Object> | undefined): ClaudeTakeoverPlan | null {
  if (!raw) return null;
  if (typeof raw['running'] !== 'boolean' || typeof raw['can_resume'] !== 'boolean') return null;
  const canResume = bool(raw, 'can_resume', false);
  const token = str(raw, 'token').trim();
  if (canResume && !token) return null;
  return {
    running: bool(raw, 'running', false),
    can_resume: canResume,
    reason: str(raw, 'reason').trim(),
    token
  };
}

export function buildClaudeTakeoverCommitPayload(
  token: string,
  confirmStop: boolean
): Record<string, Object> {
  const body: Record<string, Object> = {};
  body['token'] = (token || '').trim();
  body['confirm_stop'] = confirmStop;
  return body;
}

export function buildClaudeForkFallbackPayload(
  at?: string,
  side?: boolean
): Record<string, Object> {
  const body: Record<string, Object> = {};
  const cleanAt = (at || '').trim();
  if (cleanAt) body['at'] = cleanAt;
  if (side === true) body['side'] = true;
  return body;
}

export function claudeTakeoverReasonMessageKey(reason: string): string {
  const clean = (reason || '').trim();
  if (clean === 'desktop') return 'claude_takeover_reason_desktop';
  if (clean === 'writer_busy') return 'claude_takeover_reason_writer_busy';
  return 'claude_takeover_reason_unavailable';
}

export function classifyClaudeTakeoverError(status: number, code: string): ClaudeTakeoverErrorInfo {
  const clean = (code || '').trim();
  if (clean === CLAUDE_TAKEOVER_CODE_FORK_ONLY) {
    return {
      kind: 'fork_only',
      code: clean,
      messageKey: 'claude_takeover_err_fork_only',
      offerForkFallback: true,
      retryPrepare: false
    };
  }
  if (clean === CLAUDE_TAKEOVER_CODE_EXPIRED) {
    return {
      kind: 'expired',
      code: clean,
      messageKey: 'claude_takeover_err_expired',
      offerForkFallback: false,
      retryPrepare: true
    };
  }
  if (clean === CLAUDE_TAKEOVER_CODE_CHANGED) {
    return {
      kind: 'changed',
      code: clean,
      messageKey: 'claude_takeover_err_changed',
      offerForkFallback: true,
      retryPrepare: true
    };
  }
  if (clean === CLAUDE_TAKEOVER_CODE_CONFIRM_REQUIRED) {
    return {
      kind: 'confirmation_required',
      code: clean,
      messageKey: 'claude_takeover_err_confirmation_required',
      offerForkFallback: false,
      retryPrepare: true
    };
  }
  if (clean === CLAUDE_TAKEOVER_CODE_UNSUPPORTED) {
    return {
      kind: 'unsupported',
      code: clean,
      messageKey: 'claude_takeover_err_unsupported',
      offerForkFallback: true,
      retryPrepare: false
    };
  }
  if (status === 403 || clean === CLAUDE_TAKEOVER_CODE_USER_ONLY) {
    return {
      kind: 'forbidden',
      code: clean || CLAUDE_TAKEOVER_CODE_USER_ONLY,
      messageKey: 'claude_takeover_err_user_only',
      offerForkFallback: false,
      retryPrepare: false
    };
  }
  return {
    kind: 'failed',
    code: clean,
    messageKey: 'failed',
    offerForkFallback: false,
    retryPrepare: true
  };
}
