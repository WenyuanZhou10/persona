package persona.spacepro.state

import persona.core.contracts.AgentState
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.MetricSample
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.api.ComputerOs
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubExtension
import persona.core.contracts.api.ItemsErrorKind
import persona.core.contracts.api.SessionFileEntry
import persona.core.contracts.api.UsageDay
import persona.core.contracts.parseTime
import persona.spacepro.photo.PendingPhoto
import persona.spacepro.photo.PhotoFailure
import persona.spacepro.photo.PhotoMessage
import persona.spacepro.remote.ScreenPhase
import persona.spacepro.voice.VoiceOrbState as RecognitionState

/** Super Rule 3: Assistant and Agents are the only primary home destinations. */
enum class PrimaryDestination {
    Assistant,
    Agents,
}

enum class SettingsSection {
    Connection,
    Language,
    SpatialHooks,
    About,
}

enum class AgentQuickFilter {
    All,
    NeedsYou,
    Working,
}

enum class SubwindowTab {
    Terminal,
    Chat,
    Approvals,
}

/** Curated Hub web UI destinations for 1:1 full-parity embedded views. */
enum class HubWebDestination(val routePath: String) {
    Inbox("/inbox"),
    Todos("/todos"),
    Knowledge("/kb"),
    Machines("/machines"),
    Extensions("/settings?tab=extensions"),
    TokenUsage("/overview"),
    Settings("/settings"),
}

sealed interface SubwindowMode {
    data object None : SubwindowMode
    data class AgentInspector(val sessionKey: SessionKey, val tab: SubwindowTab = SubwindowTab.Terminal) : SubwindowMode
    data class NeedsYouReviewer(val interactionId: String? = null) : SubwindowMode
    data object PicoHooks : SubwindowMode
}

sealed interface WorkspaceMode {
    data object Unpaired : WorkspaceMode
    data object Demo : WorkspaceMode
    data class Live(
        val hubAddress: String,
        val hubId: String,
        val connectionState: ConnectionState,
    ) : WorkspaceMode
}

enum class OptimisticStatus {
    Processing,
    Held,
    Delivered,
    Failed,
}

data class OptimisticMessage(
    val clientMessageId: String,
    val text: String,
    val status: OptimisticStatus,
    val error: String? = null,
    /** The photos this message carries, as paths on the computer; the bubble counts them. */
    val photoPaths: List<String> = emptyList(),
)

data class RemoteScreenTarget(
    val machineId: String,
    val machineName: String,
    val hubUrl: String? = null,
    val bearerToken: String? = null,
    val hubFingerprint: String? = null,
    val systemTrusted: Boolean = false,
    val demoMode: Boolean = false,
    val viewOnly: Boolean = true,
    /** Where the hub's `/screen` page stands, as the page last said; [ScreenPhase.Unknown] until it says. */
    val phase: ScreenPhase = ScreenPhase.Unknown,
    /** The computer's system as its node reported it; picks ⌘ or Ctrl for the copy / paste buttons. Null when unknown. */
    val os: ComputerOs? = null,
) {
    override fun toString(): String =
        "RemoteScreenTarget(machineId=$machineId, machineName=$machineName, hubUrl=$hubUrl, demoMode=$demoMode, " +
            "viewOnly=$viewOnly, phase=$phase, os=$os, bearerToken=<redacted>)"
}

/** Authenticated Hub web access for full-parity embedded views; token stays redacted in logs. */
data class HubWebAccess(
    val hubUrl: String,
    val bearerToken: String,
    val hubFingerprint: String? = null,
    val systemTrusted: Boolean = false,
    val loopbackPreferred: Boolean = false,
) {
    override fun toString(): String =
        "HubWebAccess(hubUrl=$hubUrl, systemTrusted=$systemTrusted, loopbackPreferred=$loopbackPreferred, token=<redacted>)"
}

/** Result of cold-start loopback probe against `http://127.0.0.1:18660/api/v1/health`. */
data class LocalHubProbeState(
    val probing: Boolean = false,
    val detected: Boolean = false,
    val endpoint: String = "http://127.0.0.1:18660",
    val hubId: String? = null,
    val hubName: String? = null,
    val version: String? = null,
    val tlsPort: Int? = null,
    val fingerprint: String? = null,
    val lastError: String? = null,
)

enum class VoiceCaptureStatus {
    Idle,
    PermissionRequired,
    Listening,
    Processing,
    Error,
}

/** Real-time AudioRecord + speech dictation state powering the 3D Voice Orb. */
data class VoiceOrbState(
    val status: VoiceCaptureStatus = VoiceCaptureStatus.Idle,
    val isListening: Boolean = false,
    val rmsAmplitude: Float = 0f,
    val waveformBands: List<Float> = List(16) { 0f },
    val aecAttached: Boolean = false,
    val isSpeechDetected: Boolean = false,
    val speechRecognizerAvailable: Boolean = true,
    val permissionRequired: Boolean = false,
    val partialTranscript: String = "",
    val finalTranscript: String = "",
    val errorMessage: String? = null,
) {
    val activeTranscript: String
        get() = listOf(finalTranscript.trim(), partialTranscript.trim())
            .filter(String::isNotEmpty)
            .joinToString(" ")
}

private fun VoiceOrbState.recognitionState(): RecognitionState = when {
    status == VoiceCaptureStatus.PermissionRequired -> RecognitionState.Unavailable(RecognitionState.Reason.Permission)
    !speechRecognizerAvailable -> RecognitionState.Unavailable(RecognitionState.Reason.Recognizer)
    status == VoiceCaptureStatus.Error -> RecognitionState.Error(android.speech.SpeechRecognizer.ERROR_CLIENT)
    isListening -> RecognitionState.Listening(activeTranscript)
    status == VoiceCaptureStatus.Processing -> RecognitionState.Dispatching(activeTranscript)
    else -> RecognitionState.Idle
}

internal fun SpatialUiState.withVoiceCapture(capture: VoiceOrbState): SpatialUiState = copy(
    voiceState = capture,
    voiceOrb = capture.recognitionState(),
    voiceListening = capture.isListening,
)

data class InboxItemSummary(
    val id: String,
    val title: String,
    val preview: String,
    val source: String,
    val sender: String? = null,
    val updatedAt: String? = null,
    val unread: Boolean = false,
    val done: Boolean = false,
    val manager: String? = null,
)

data class DirectionSummary(
    val id: String,
    val name: String,
    val secretary: Boolean = false,
    val running: Boolean = false,
    val needsYouCount: Int = 0,
    val workingCount: Int = 0,
    val totalTasks: Int = 0,
)

data class TokenUsageSummary(
    val todayTokens: Long = 0L,
    val last7DaysTokens: Long = 0L,
    val last30DaysTokens: Long = 0L,
    val todayRequests: Int = 0,
    val recentDays: List<UsageDay> = emptyList(),
    val activeWindowsCount: Int = 0,
)

data class HubParitySnapshot(
    val inboxItems: List<InboxItemSummary> = emptyList(),
    val todos: List<Todo> = emptyList(),
    val directions: List<DirectionSummary> = emptyList(),
    val tokenUsage: TokenUsageSummary = TokenUsageSummary(),
    val extensions: List<HubExtension> = emptyList(),
    /** Each computer's latest load sample by machine id (`/metrics`, the web Overview's Computers section); empty from a hub without it. */
    val machineLoads: Map<String, MetricSample> = emptyMap(),
    val loading: Boolean = false,
    val lastSyncedAtMs: Long = 0L,
) {
    val openInboxCount: Int
        get() = inboxItems.count { !it.done }

    val unreadInboxCount: Int
        get() = inboxItems.count { !it.done && it.unread }

    val openTodosCount: Int
        get() = todos.count { it.doneAt.isNullOrBlank() }

    val enabledExtensionsCount: Int
        get() = extensions.count { it.enabled == true || (it.enabled == null && it.status == "running") }
}

data class RemoteFileBrowserState(
    val machineId: String? = null,
    val cwd: String = "~",
    val path: String = "",
    val entries: List<SessionFileEntry> = emptyList(),
    val loading: Boolean = false,
    val error: String? = null,
)

data class AgentWorktreeGroup(
    val worktreeLabel: String,
    val cwd: String,
    val sessions: List<Session>,
)

data class AgentRepoGroup(
    val repoLabel: String,
    val worktrees: List<AgentWorktreeGroup>,
)

data class MachineAgentTree(
    val machineId: String,
    val machineName: String,
    val online: Boolean,
    val repos: List<AgentRepoGroup>,
    val totalSessions: Int,
    val needsYouCount: Int,
    val workingCount: Int,
)

data class TerminalSnapshot(
    val cols: Int = TerminalGeometry.DEFAULT_COLS,
    val rows: Int = TerminalGeometry.DEFAULT_ROWS,
    val lines: List<String> = emptyList(),
    val isLive: Boolean = false,
)

sealed interface PairingStatus {
    data object Idle : PairingStatus
    data class Connecting(val stageLabel: String) : PairingStatus
    data class Failed(val message: String) : PairingStatus
}

/**
 * Transcript projection enforcing Super Rule 2:
 * consecutive tool_use / tool_result / thinking / fold items collapse by default into a single expandable summary line.
 */
sealed interface TranscriptRow {
    val stableId: String

    data class MessageRow(
        override val stableId: String,
        val isUser: Boolean,
        val text: String,
        val timestamp: String?,
        val optimisticStatus: OptimisticStatus? = null,
        /** Photos the message carried in its `<attached_images>` block, shown as a count, never as the raw block. */
        val imageCount: Int = 0,
    ) : TranscriptRow

    data class ToolGroupRow(
        override val stableId: String,
        val steps: List<ToolStepSummary>,
    ) : TranscriptRow
}

data class ToolStepSummary(
    val id: String,
    val name: String,
    val detail: String,
    val isError: Boolean = false,
)

/** Per-session `/items` tail-load recovery state (#22336). */
data class SessionItemsLoadState(
    val anchored: Boolean = false,
    val partial: Boolean = false,
    val errorKind: ItemsErrorKind? = null,
    val errorMessage: String? = null,
    val retrying: Boolean = false,
    val autoRetryPending: Boolean = false,
)

data class SpatialUiState(
    val workspaceMode: WorkspaceMode = WorkspaceMode.Unpaired,
    val primaryDestination: PrimaryDestination = PrimaryDestination.Assistant,
    val settingsOpen: Boolean = false,
    val settingsSection: SettingsSection = SettingsSection.Connection,
    val machines: List<Machine> = emptyList(),
    val sessions: List<Session> = emptyList(),
    val mainAssistantSessionId: String? = null,
    val selectedAssistantSessionKey: SessionKey? = null,
    val selectedAgentSessionKey: SessionKey? = null,
    val selectedMachineFilterId: String? = null,
    val agentFilter: AgentQuickFilter = AgentQuickFilter.All,
    val itemsBySession: Map<SessionKey, List<Item>> = emptyMap(),
    val itemsLoadBySession: Map<SessionKey, SessionItemsLoadState> = emptyMap(),
    val pendingInteractions: List<Interaction> = emptyList(),
    val reviewedPlanIds: Set<String> = emptySet(),
    val subwindowMode: SubwindowMode = SubwindowMode.None,
    val poppedAgentWindowKey: SessionKey? = null,
    val remoteScreenTargets: Map<String, RemoteScreenTarget> = emptyMap(),
    /** Recorded when the workspace connects, so Remote Screen windows can hydrate from [machines] (#21529). */
    val remoteScreenCredentials: RemoteScreenCredentials? = null,
    val activeRemoteScreenMachineId: String? = null,
    val hubWebAccess: HubWebAccess? = null,
    val activeWebDestination: HubWebDestination? = null,
    val localHubProbe: LocalHubProbeState = LocalHubProbeState(),
    val autoPairingInProgress: Boolean = false,
    val passwordLoginInProgress: Boolean = false,
    val startingQuickAgent: Boolean = false,
    val hubParity: HubParitySnapshot = HubParitySnapshot(),
    val remoteFiles: RemoteFileBrowserState = RemoteFileBrowserState(),
    val drafts: Map<SessionKey, String> = emptyMap(),
    val optimisticMessages: Map<SessionKey, List<OptimisticMessage>> = emptyMap(),
    /** Headset photos waiting in each conversation's composer (#21529). */
    val pendingPhotos: Map<SessionKey, List<PendingPhoto>> = emptyMap(),
    /** Photos of a message the hub has not answered yet; they keep the composer's photo slot until it does. */
    val sendingPhotos: Map<SessionKey, List<PendingPhoto>> = emptyMap(),
    /**
     * A photo problem the notice strip explains in plain words; localized by the pane. The strip shows the banner first,
     * so dismissing it clears only the banner; a new capture attempt or a captured photo clears this.
     */
    val photoNotice: PhotoFailure? = null,
    val expandedToolGroups: Set<String> = emptySet(),
    val terminalSnapshots: Map<SessionKey, TerminalSnapshot> = emptyMap(),
    val voiceState: VoiceOrbState = VoiceOrbState(),
    val voiceOrb: RecognitionState = voiceState.recognitionState(),
    val voiceListening: Boolean = voiceState.isListening || voiceOrb.isListening,
    val selectedLanguageTag: String = "",
    val pairingLinkInput: String = "",
    val pairingTokenInput: String = "",
    val pairingStatus: PairingStatus = PairingStatus.Idle,
    val pendingPairLinkConfirmation: String? = null,
    val bannerNotice: String? = null,
    /** Structured localized confirmation echo for the latest resolved permission card. */
    val approvalReceipt: SpatialApprovalReceipt? = null,
    /** Whether the Overview glance window is open now; the cockpit's button then brings it back in front instead (#21529). */
    val overviewWindowOpen: Boolean = false,
) {
    /** The state after the notice strip's dismiss: only the notice on screen goes ([bannerNotice], then [photoNotice], then [approvalReceipt]). */
    fun withShownNoticeDismissed(): SpatialUiState = when {
        bannerNotice != null -> copy(bannerNotice = null)
        photoNotice != null -> copy(photoNotice = null)
        else -> copy(approvalReceipt = null)
    }

    /** Fallback active remote screen target when a detached window opens without an explicit bundle machine_id. */
    val remoteScreenTarget: RemoteScreenTarget?
        get() = RemoteScreenTargets.resolveUnbound(this)

    /** The target for a window bound to [machineId]: explicit, else hydrated from the machine list; never another machine. */
    fun remoteScreenTargetFor(machineId: String): RemoteScreenTarget? = RemoteScreenTargets.resolve(this, machineId)

    /** Authoritative pending interactions sorted oldest-first (matching visionOS Needs You order). */
    val actionableInteractions: List<Interaction>
        get() = pendingInteractions
            .filterNot { it.isDisplayMirror || it.isSupervisorHeld }
            .sortedBy { parseTime(it.createdAt)?.toEpochMilli() ?: Long.MAX_VALUE }

    val assistantNeedsYouCount: Int
        get() {
            val assistantKeys = sessions.asSequence().filter { it.assistant }.map { it.key }.toSet()
            return actionableInteractions.count { it.sessionKey in assistantKeys }
        }

    val agentNeedsYouCount: Int
        get() {
            val assistantKeys = sessions.asSequence().filter { it.assistant }.map { it.key }.toSet()
            return actionableInteractions.count { it.sessionKey !in assistantKeys }
        }

    val needsYouCount: Int
        get() = actionableInteractions.size

    val assistantSessions: List<Session>
        get() = sessions.filter { it.assistant }.sortedByDescending { parseTime(it.updatedAt)?.toEpochMilli() ?: 0L }

    val agentSessions: List<Session>
        get() = sessions
            .filter { !it.assistant }
            .sortedWith(compareBy<Session>({ it.foldedState.priority }, { -(parseTime(it.updatedAt)?.toEpochMilli() ?: 0L) }))

    val filteredAgentSessions: List<Session>
        get() = agentSessions.filter { session ->
            val machineOk = selectedMachineFilterId == null || session.machineId == selectedMachineFilterId
            val stateOk = when (agentFilter) {
                AgentQuickFilter.All -> true
                AgentQuickFilter.NeedsYou -> session.foldedState == AgentState.NeedsYou
                AgentQuickFilter.Working -> session.foldedState == AgentState.Working
            }
            machineOk && stateOk
        }

    /** Hierarchical Computer -> Repository -> Worktree -> Live Agent sessions projection. */
    val agentTree: List<MachineAgentTree>
        get() = buildAgentTree(machines, filteredAgentSessions)

    val activeAssistantSession: Session?
        get() = selectedAssistantSessionKey?.let { key -> assistantSessions.firstOrNull { it.key == key } }
            ?: mainAssistantSessionId?.let { id -> assistantSessions.firstOrNull { it.sessionId == id } }
            ?: assistantSessions.firstOrNull()
}

private fun pathBasename(path: String?): String {
    val trimmed = path?.trim()?.trimEnd('/', '\\').orEmpty()
    if (trimmed.isEmpty()) return ""
    val slash = maxOf(trimmed.lastIndexOf('/'), trimmed.lastIndexOf('\\'))
    return if (slash >= 0) trimmed.substring(slash + 1) else trimmed
}

internal fun buildAgentTree(
    machines: List<Machine>,
    sessions: List<Session>,
): List<MachineAgentTree> {
    if (sessions.isEmpty()) return emptyList()
    val machineLookup = machines.associateBy { it.id }
    return sessions
        .groupBy { it.machineId }
        .entries
        .map { (machineId, machineSessions) ->
            val machine = machineLookup[machineId]
            val repoGroups = machineSessions
                .groupBy { session ->
                    val rootName = pathBasename(session.repoRoot)
                    val worktreeName = pathBasename(session.worktree)
                    val folder = session.folderName.takeIf(String::isNotBlank) ?: pathBasename(session.cwd)
                    rootName.ifEmpty { worktreeName.ifEmpty { folder.ifEmpty { "Workspace" } } }
                }
                .entries
                .map { (repoLabel, repoSessions) ->
                    val worktrees = repoSessions
                        .groupBy { session ->
                            val wt = session.worktree?.takeIf(String::isNotBlank) ?: session.cwd
                            val branch = session.branch?.takeIf(String::isNotBlank)
                            val wtBase = pathBasename(wt).ifEmpty { repoLabel }
                            val label = if (branch != null) "$wtBase ($branch)" else wtBase
                            label to wt
                        }
                        .entries
                        .map { (wtKey, wtSessions) ->
                            AgentWorktreeGroup(
                                worktreeLabel = wtKey.first,
                                cwd = wtKey.second,
                                sessions = wtSessions.sortedWith(
                                    compareBy<Session>(
                                        { it.foldedState.priority },
                                        { -(parseTime(it.updatedAt)?.toEpochMilli() ?: 0L) },
                                    ),
                                ),
                            )
                        }
                        .sortedBy { it.sessions.minOfOrNull { s -> s.foldedState.priority } ?: Int.MAX_VALUE }
                    AgentRepoGroup(repoLabel = repoLabel, worktrees = worktrees)
                }
                .sortedWith(
                    compareBy<AgentRepoGroup>(
                        { repo -> repo.worktrees.minOfOrNull { wt -> wt.sessions.minOfOrNull { it.foldedState.priority } ?: Int.MAX_VALUE } ?: Int.MAX_VALUE },
                        { it.repoLabel.lowercase() },
                    ),
                )
            MachineAgentTree(
                machineId = machineId,
                machineName = machine?.displayName ?: machineId,
                online = machine?.online ?: machineSessions.any { it.isLive },
                repos = repoGroups,
                totalSessions = machineSessions.size,
                needsYouCount = machineSessions.count { it.foldedState == AgentState.NeedsYou },
                workingCount = machineSessions.count { it.foldedState == AgentState.Working },
            )
        }
        .sortedWith(
            compareByDescending<MachineAgentTree> { it.needsYouCount }
                .thenByDescending { it.workingCount }
                .thenByDescending { it.online }
                .thenBy { it.machineName.lowercase() },
        )
}

/**
 * How many photos the user's text item at [index] of [sorted] carried. The `<attached_images>` paths count, `path:`
 * lines included (what a Claude Code transcript keeps). When an agent dropped every path line but the block is still
 * there, the pictures it turned into `image` items next to the text (before or after it) count instead.
 */
private fun userPhotoCount(sorted: List<Item>, index: Int): Int {
    val raw = sorted[index].text.orEmpty()
    val paths = PhotoMessage.echoedPaths(raw)
    if (paths.isNotEmpty() || !PhotoMessage.hasImageBlock(raw)) return paths.size
    fun isUserImage(i: Int) = sorted.getOrNull(i)?.let { it.role == "user" && it.kind == "image" } == true
    var count = 0
    var before = index - 1
    while (isUserImage(before)) { count++; before-- }
    var after = index + 1
    while (isUserImage(after)) { count++; after++ }
    return count
}

/**
 * Projects raw wire items + optimistic local bubbles into UI rows while enforcing Super Rule 2:
 * tool calls, thinking, and folded runs collapse into a single summary row by default.
 */
fun projectTranscriptRows(
    items: List<Item>,
    optimistic: List<OptimisticMessage>,
): List<TranscriptRow> {
    val rows = mutableListOf<TranscriptRow>()
    val pendingSteps = mutableListOf<ToolStepSummary>()

    fun flushTools() {
        if (pendingSteps.isEmpty()) return
        val groupId = "tools-${pendingSteps.first().id}"
        rows += TranscriptRow.ToolGroupRow(stableId = groupId, steps = pendingSteps.toList())
        pendingSteps.clear()
    }

    val sorted = items.sortedBy { it.seq }
    for ((index, item) in sorted.withIndex()) {
        when (item.kind) {
            "tool_use", "tool_result", "thinking", "fold" -> {
                val count = item.fold?.let { maxOf(1, it.tools + it.thoughts + it.items) } ?: 1
                val stepName = item.toolName?.takeIf(String::isNotBlank) ?: item.kind
                val stepDetail = item.text?.trim()?.take(180).orEmpty()
                if (item.kind == "fold" && count > 1) {
                    repeat(count) { idx ->
                        pendingSteps += ToolStepSummary(
                            id = "${item.id}-$idx",
                            name = stepName,
                            detail = if (idx == 0) stepDetail else "",
                            isError = item.isError == true,
                        )
                    }
                } else {
                    pendingSteps += ToolStepSummary(
                        id = item.id,
                        name = stepName,
                        detail = stepDetail,
                        isError = item.isError == true,
                    )
                }
            }
            "text", "notice", "recap" -> {
                val isUser = item.role == "user"
                // A user's message carries its photos as an `<attached_images>` block: count them, never draw the XML.
                val shown = if (isUser && item.kind == "text") PhotoMessage.shown(item.text.orEmpty()) else null
                val body = (shown?.text ?: item.text)?.trim().orEmpty()
                val imageCount = if (shown != null) userPhotoCount(sorted, index) else 0
                if (body.isEmpty() && imageCount == 0) continue
                flushTools()
                rows += TranscriptRow.MessageRow(
                    stableId = item.id,
                    isUser = isUser,
                    text = body,
                    timestamp = item.ts,
                    imageCount = imageCount,
                )
            }
            else -> Unit
        }
    }
    flushTools()

    val echoedIds = items.mapNotNull { it.clientMsgId ?: it.id }.toSet()
    for (msg in optimistic) {
        if (msg.clientMessageId in echoedIds) continue
        rows += TranscriptRow.MessageRow(
            stableId = "opt-${msg.clientMessageId}",
            isUser = true,
            text = msg.text,
            timestamp = null,
            optimisticStatus = msg.status,
            imageCount = msg.photoPaths.size,
        )
    }
    return rows
}

/** Structured approval resolution echo surfaced by SpacePro windows in localized copy. */
data class SpatialApprovalReceipt(
    val sessionKey: SessionKey,
    val interactionId: String,
    val kind: Kind,
    val edited: Boolean = false,
    val senderLabel: String? = null,
    val denyReason: String? = null,
) {
    enum class Kind { Allowed, AlwaysAllowed, Denied }
}

/** Keep a visible review on its current request, or advance after the hub removes it. */
internal fun SpatialUiState.withPendingInteractions(pending: List<Interaction>): SpatialUiState {
    val next = copy(pendingInteractions = pending)
    val reviewer = subwindowMode as? SubwindowMode.NeedsYouReviewer ?: return next
    val actionable = next.actionableInteractions
    val current = actionable.firstOrNull { it.id == reviewer.interactionId } ?: actionable.firstOrNull()
    return next.copy(
        subwindowMode = SubwindowMode.NeedsYouReviewer(current?.id),
        selectedAgentSessionKey = current?.sessionKey ?: selectedAgentSessionKey,
    )
}
