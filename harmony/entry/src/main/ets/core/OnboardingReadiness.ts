/**
 * Pure TypeScript post-pairing onboarding readiness & ShellNeedsYou triage engine.
 * Computes every step strictly from real ClientModel & Hub readiness state (zero fake progress)
 * and persists dismissal/completion per scoped Hub in LocalStore.
 */

export type OnboardingStepId = 'hub_connected' | 'computer_online' | 'notifications' | 'first_chat';

export type OnboardingStepStatus = 'done' | 'todo' | 'problem' | 'checking';

export type OnboardingStepAction = 'hub' | 'devices' | 'notifications' | 'first_chat' | 'models';

export interface HubReadinessStepInput {
  readonly id: string;
  readonly state: string;
  readonly code?: string;
  readonly title?: string;
  readonly detail?: string;
  readonly machine?: string;
  readonly machineName?: string;
}

/**
 * Resolves a human-friendly machine display name for a Hub readiness step,
 * never falling back to a raw machine ID (e.g. "node_...") or numeric count.
 */
export function resolveHubReadinessMachineName(
  stepMachineId: string,
  topMachineId: string,
  topMachineName: string,
  lookupMachineName?: (id: string) => string,
  fallbackName: string = ''
): string {
  const cleanStepId = (stepMachineId || '').trim();
  const cleanTopId = (topMachineId || '').trim();
  const cleanTopName = (topMachineName || '').trim();
  if (cleanStepId && cleanTopId && cleanStepId === cleanTopId && cleanTopName) {
    return cleanTopName;
  }
  if (cleanStepId && typeof lookupMachineName === 'function') {
    const resolved = (lookupMachineName(cleanStepId) || '').trim();
    if (resolved && resolved !== cleanStepId) return resolved;
  }
  if (cleanTopName) return cleanTopName;
  return (fallbackName || '').trim();
}

export interface OnboardingReadinessSnapshot {
  readonly connected: boolean;
  readonly demo: boolean;
  readonly profileId: string;
  readonly onlineMachineCount: number;
  readonly totalMachineCount: number;
  readonly firstMachineName: string;
  readonly alertsEnabled: boolean;
  readonly pushRegistered: boolean;
  readonly conversationCount: number;
  readonly sessionCount: number;
  readonly hasSentMessage: boolean;
  readonly hubSteps?: readonly HubReadinessStepInput[];
}

export interface OnboardingPersistenceState {
  readonly dismissed: boolean;
  readonly completedAt: number;
  readonly acknowledgedNotificationStep: boolean;
}

export interface OnboardingChecklistStep {
  readonly id: OnboardingStepId;
  readonly titleKey: string;
  readonly detailKey: string;
  readonly customDetail: string;
  readonly detailArg: string;
  readonly status: OnboardingStepStatus;
  readonly blocking: boolean;
  readonly action: OnboardingStepAction | null;
  readonly actionLabelKey: string;
}

export interface OnboardingReadinessState {
  readonly steps: readonly OnboardingChecklistStep[];
  readonly completedCount: number;
  readonly totalCount: number;
  readonly remainingCount: number;
  readonly blockingRemainingCount: number;
  readonly allDone: boolean;
  readonly dismissed: boolean;
  readonly showHomeCard: boolean;
  readonly showSettingsRow: boolean;
  readonly primaryNextStep: OnboardingChecklistStep | null;
}

export type ShellNeedsYouKind = 'agent' | 'inbox';

export interface ShellNeedsYouInputItem {
  readonly id: string;
  readonly kind: ShellNeedsYouKind;
  readonly title: string;
  readonly summary: string;
  readonly updatedAtMs: number;
  readonly muted?: boolean;
  readonly done?: boolean;
  readonly triage?: string;
  readonly source?: string;
  readonly requestKind?: string;
}

export interface ShellNeedsYouSummary {
  readonly visible: readonly ShellNeedsYouInputItem[];
  readonly totalCount: number;
  readonly hiddenCount: number;
  readonly overflowTarget: 'agents' | 'inbox';
  readonly overflowUsesNeedsYouCopy: boolean;
}

export const ONBOARDING_VIEW_STORAGE_KEY: string = 'onboarding.readiness';

export function defaultOnboardingPersistence(): OnboardingPersistenceState {
  return {
    dismissed: false,
    completedAt: 0,
    acknowledgedNotificationStep: false
  };
}

export function parseOnboardingPersistence(raw: string): OnboardingPersistenceState {
  if (!raw || !raw.trim()) return defaultOnboardingPersistence();
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return defaultOnboardingPersistence();
    }
    const dismissed = parsed['dismissed'] === true;
    const rawCompleted = parsed['completedAt'];
    const completedAt = typeof rawCompleted === 'number' && Number.isFinite(rawCompleted) && rawCompleted > 0
      ? Math.floor(rawCompleted)
      : 0;
    const acknowledgedNotificationStep = parsed['acknowledgedNotificationStep'] === true;
    return { dismissed, completedAt, acknowledgedNotificationStep };
  } catch (_) {
    return defaultOnboardingPersistence();
  }
}

export function serializeOnboardingPersistence(state: OnboardingPersistenceState): string {
  return JSON.stringify({
    dismissed: state.dismissed === true,
    completedAt: Number.isFinite(state.completedAt) && state.completedAt > 0 ? Math.floor(state.completedAt) : 0,
    acknowledgedNotificationStep: state.acknowledgedNotificationStep === true
  });
}

function findHubStep(
  steps: readonly HubReadinessStepInput[] | undefined,
  id: string
): HubReadinessStepInput | undefined {
  if (!steps || !steps.length) return undefined;
  return steps.find((item: HubReadinessStepInput) => item.id === id);
}

function normalizeHubStepStatus(state: string): OnboardingStepStatus {
  if (state === 'ok' || state === 'skipped') return 'done';
  if (state === 'checking') return 'checking';
  if (state === 'problem') return 'problem';
  return 'todo';
}

/**
 * Computes the 4-step post-pairing readiness model strictly from live ClientModel + Hub state.
 */
export function computeOnboardingReadiness(
  snapshot: OnboardingReadinessSnapshot,
  persistence: OnboardingPersistenceState = defaultOnboardingPersistence()
): OnboardingReadinessState {
  const hubComputer = findHubStep(snapshot.hubSteps, 'computer');
  const hubFirstMsg = findHubStep(snapshot.hubSteps, 'first_message');

  // 1. Hub connected
  const hubStatus: OnboardingStepStatus = snapshot.connected
    ? 'done'
    : snapshot.profileId
      ? 'problem'
      : 'todo';
  const hubStep: OnboardingChecklistStep = {
    id: 'hub_connected',
    titleKey: 'craft_onboarding_step_hub_title',
    detailKey: hubStatus === 'done'
      ? 'craft_onboarding_step_hub_done'
      : hubStatus === 'problem'
        ? 'craft_onboarding_step_hub_offline'
        : 'craft_onboarding_step_hub_todo',
    customDetail: '',
    detailArg: '',
    status: hubStatus,
    blocking: true,
    action: hubStatus === 'done' ? null : 'hub',
    actionLabelKey: hubStatus === 'problem' ? 'craft_onboarding_action_reconnect' : 'craft_onboarding_action_pair_hub'
  };

  // 2. Computer online (enriched by Hub readiness step when present)
  let computerStatus: OnboardingStepStatus;
  if (hubComputer) {
    computerStatus = normalizeHubStepStatus(hubComputer.state);
  } else if (snapshot.onlineMachineCount > 0) {
    computerStatus = 'done';
  } else if (snapshot.totalMachineCount > 0) {
    computerStatus = 'problem';
  } else {
    computerStatus = 'todo';
  }
  const machineLabel = (hubComputer?.machineName || snapshot.firstMachineName || '').trim();
  const computerDetailKey = computerStatus === 'done'
    ? (machineLabel ? 'craft_onboarding_step_computer_done' : 'craft_onboarding_step_computer_done_generic')
    : computerStatus === 'problem'
      ? (machineLabel ? 'craft_onboarding_step_computer_offline_named' : 'craft_onboarding_step_computer_offline')
      : 'craft_onboarding_step_computer_todo';
  const computerStep: OnboardingChecklistStep = {
    id: 'computer_online',
    titleKey: 'craft_onboarding_step_computer_title',
    detailKey: computerDetailKey,
    customDetail: computerStatus === 'done' ? '' : (hubComputer?.detail || hubComputer?.title || '').trim(),
    detailArg: machineLabel,
    status: computerStatus,
    blocking: true,
    action: computerStatus === 'done' ? null : 'devices',
    actionLabelKey: computerStatus === 'problem' ? 'craft_onboarding_action_check_computers' : 'craft_onboarding_action_add_computer'
  };

  // 3. Notifications / permissions
  const notifDone = snapshot.alertsEnabled || snapshot.pushRegistered || persistence.acknowledgedNotificationStep;
  const notificationsStep: OnboardingChecklistStep = {
    id: 'notifications',
    titleKey: 'craft_onboarding_step_notifications_title',
    detailKey: notifDone ? 'craft_onboarding_step_notifications_done' : 'craft_onboarding_step_notifications_todo',
    customDetail: '',
    detailArg: '',
    status: notifDone ? 'done' : 'todo',
    blocking: false,
    action: notifDone ? null : 'notifications',
    actionLabelKey: 'craft_onboarding_action_enable_notifications'
  };

  // 4. First chat / agent
  const firstChatDone = snapshot.hasSentMessage ||
    snapshot.sessionCount > 0 ||
    snapshot.conversationCount > 1 ||
    (hubFirstMsg !== undefined && normalizeHubStepStatus(hubFirstMsg.state) === 'done');
  const firstChatStep: OnboardingChecklistStep = {
    id: 'first_chat',
    titleKey: 'craft_onboarding_step_first_chat_title',
    detailKey: firstChatDone ? 'craft_onboarding_step_first_chat_done' : 'craft_onboarding_step_first_chat_todo',
    customDetail: '',
    detailArg: '',
    status: firstChatDone ? 'done' : 'todo',
    blocking: false,
    action: firstChatDone ? null : 'first_chat',
    actionLabelKey: 'craft_onboarding_action_try_chat'
  };

  const steps: OnboardingChecklistStep[] = [hubStep, computerStep, notificationsStep, firstChatStep];
  const completedCount = steps.filter((step: OnboardingChecklistStep) => step.status === 'done').length;
  const remainingSteps = steps.filter((step: OnboardingChecklistStep) => step.status !== 'done');
  const blockingRemainingCount = remainingSteps.filter((step: OnboardingChecklistStep) => step.blocking).length;
  const allDone = remainingSteps.length === 0;
  const showHomeCard = !snapshot.demo && !allDone && !persistence.dismissed;
  const showSettingsRow = !snapshot.demo && !allDone;
  const primaryNextStep = remainingSteps.length > 0 ? remainingSteps[0] : null;

  return {
    steps,
    completedCount,
    totalCount: steps.length,
    remainingCount: remainingSteps.length,
    blockingRemainingCount,
    allDone,
    dismissed: persistence.dismissed,
    showHomeCard,
    showSettingsRow,
    primaryNextStep
  };
}

/**
 * Determines whether the welcome canvas has enough horizontal room (wide foldable/tablet posture)
 * to dock the OnboardingChecklist side-by-side alongside the welcome column until setup is green.
 */
export function shouldDockChecklistSideBySide(
  contentWidthVp: number,
  foldPosture: string,
  showHomeCard: boolean
): boolean {
  if (!showHomeCard) return false;
  if (Number.isFinite(contentWidthVp) && contentWidthVp >= 600) return true;
  return foldPosture === 'dual_unfolded' || foldPosture === 'trifold_unfolded' || foldPosture === 'book_half_open';
}

/**
 * Selects up to `maxVisible` (1..3) urgent items for the ShellNeedsYou dock:
 * waiting unmuted agents first, then active Inbox action-tier items newest-first.
 */
export function selectShellNeedsYouItems(
  agentItems: readonly ShellNeedsYouInputItem[],
  inboxItems: readonly ShellNeedsYouInputItem[],
  maxVisible: number = 3,
  hideInbox: boolean = false
): ShellNeedsYouSummary {
  const cap = Math.max(1, Math.min(3, Math.floor(Number.isFinite(maxVisible) ? maxVisible : 3)));
  const agents = agentItems
    .filter((item: ShellNeedsYouInputItem) => !item.muted && !item.done)
    .slice()
    .sort((a: ShellNeedsYouInputItem, b: ShellNeedsYouInputItem) => b.updatedAtMs - a.updatedAtMs);
  const inbox = hideInbox
    ? []
    : inboxItems
      .filter((item: ShellNeedsYouInputItem) => !item.done && (item.triage === undefined || item.triage === 'action'))
      .slice()
      .sort((a: ShellNeedsYouInputItem, b: ShellNeedsYouInputItem) => b.updatedAtMs - a.updatedAtMs);

  const combined = agents.concat(inbox);
  const visible = combined.slice(0, cap);
  const hidden = combined.slice(cap);
  const hiddenAgents = hidden.filter((item: ShellNeedsYouInputItem) => item.kind === 'agent').length;
  const overflowTarget: 'agents' | 'inbox' = hidden.length > 0 && hiddenAgents === hidden.length ? 'agents' : 'inbox';

  return {
    visible,
    totalCount: combined.length,
    hiddenCount: hidden.length,
    overflowTarget,
    overflowUsesNeedsYouCopy: hiddenAgents > 0
  };
}
