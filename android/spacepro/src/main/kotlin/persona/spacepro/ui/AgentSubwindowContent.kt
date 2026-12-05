package persona.spacepro.ui

import androidx.compose.animation.Crossfade
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.focusable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import kotlinx.coroutines.delay
import persona.core.contracts.api.TerminalSize
import persona.spacepro.state.TerminalGeometry
import persona.spacepro.state.TerminalPanelRole
import persona.spacepro.state.TerminalKeyMapper
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.Icon
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.design.TextField
import com.pico.spatial.ui.design.TitleBar
import persona.core.contracts.AgentState
import persona.core.contracts.Interaction
import persona.core.contracts.SessionKey
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerDraft
import persona.spacepro.R
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.SubwindowMode
import persona.spacepro.state.SubwindowTab
import persona.spacepro.state.WorkspaceMode

/**
 * Attached right-hand companion `Subwindow` content (360dp wide, matching owner height,
 * native `Material.Regular` glass — do not double-wrap glass per PICO Subwindow guide / CE-001).
 * Enforces >=60dp hit targets, >=16dp gaps, >=24dp separation between Approve and Deny,
 * and crisp 6DoF tactile confirmation on explicit approval/answer submission.
 */
@Composable
fun CompanionSubwindowContent(
    state: SpatialUiState,
    mode: SubwindowMode,
    onClose: () -> Unit,
    onSwitchTab: (SubwindowTab) -> Unit,
    onPopOutAgent: (SessionKey) -> Unit,
    onInterruptSession: (SessionKey) -> Unit,
    onSendTerminalKeys: (SessionKey, List<String>, String) -> Unit,
    onTerminalViewport: (SessionKey, TerminalPanelRole, TerminalSize) -> Unit = { _, _, _ -> },
    onTerminalPanelGone: (SessionKey, TerminalPanelRole) -> Unit = { _, _ -> },
    onUpdateDraft: (SessionKey, String) -> Unit,
    onSendMessage: (SessionKey, String) -> Unit,
    onToggleToolGroup: (String) -> Unit,
    photoActions: PhotoComposerActions? = null,
    onMarkPlanRead: (String) -> Unit,
    onResolveInteraction: (Interaction, AnswerAction, AnswerDraft) -> Unit,
    onRetryItems: ((SessionKey) -> Unit)? = null,
    onLaunchSystemQr: () -> Unit,
    onOpenVoiceOrb: () -> Unit,
) {
    Column(
        modifier = Modifier.fillMaxSize().readingSurface(),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        if (mode == SubwindowMode.None) return
        val inspectedSession = (mode as? SubwindowMode.AgentInspector)?.let { inspector ->
            state.sessions.firstOrNull { it.key == inspector.sessionKey }
        }
        val headerTitle = when (mode) {
            SubwindowMode.None -> ""
            is SubwindowMode.AgentInspector -> {
                inspectedSession?.displayTitle ?: stringResource(R.string.spacepro_computer_sessions)
            }
            is SubwindowMode.NeedsYouReviewer -> stringResource(R.string.spacepro_pending_requests_title)
            SubwindowMode.PicoHooks -> stringResource(R.string.spacepro_settings_spatial_hooks)
        }
        TitleBar(
            title = { Text(text = headerTitle, style = spatialSubtitleStyle(), maxLines = 1) },
            leadingActions = {
                SpatialSecondaryIconButton(onClick = onClose, modifier = Modifier.spatialIconTarget()) {
                    Icon(
                        painter = painterResource(if (mode is SubwindowMode.AgentInspector) R.drawable.ic_spacepro_back else R.drawable.ic_spacepro_close),
                        contentDescription = stringResource(if (mode is SubwindowMode.AgentInspector) R.string.spacepro_web_back else R.string.spacepro_close),
                        modifier = Modifier.size(22.dp),
                    )
                }
            },
            trailingActions = if (mode is SubwindowMode.AgentInspector) {
                {
                    Row(horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
                        if (inspectedSession?.foldedState == AgentState.Working) {
                            SpatialSecondaryIconButton(
                                onClick = { onInterruptSession(mode.sessionKey) },
                                modifier = Modifier.spatialIconTarget(),
                            ) {
                                Icon(
                                    painter = painterResource(R.drawable.ic_spacepro_stop),
                                    contentDescription = stringResource(R.string.spacepro_interrupt),
                                    tint = SpatialAccents.DangerRed,
                                    modifier = Modifier.size(20.dp),
                                )
                            }
                        }
                        SpatialSecondaryIconButton(onClick = { onPopOutAgent(mode.sessionKey) }, modifier = Modifier.spatialIconTarget()) {
                            Icon(
                                painter = painterResource(R.drawable.ic_spacepro_popout),
                                contentDescription = stringResource(R.string.spacepro_popout_window),
                                modifier = Modifier.size(22.dp),
                            )
                        }
                    }
                }
            } else null,
        )
        when (mode) {
            SubwindowMode.None -> Unit
            is SubwindowMode.AgentInspector -> AgentInspectorSubwindow(
                state = state,
                mode = mode,
                onSwitchTab = onSwitchTab,
                onSendTerminalKeys = onSendTerminalKeys,
                onTerminalViewport = onTerminalViewport,
                onTerminalPanelGone = onTerminalPanelGone,
                onUpdateDraft = onUpdateDraft,
                onSendMessage = onSendMessage,
                onToggleToolGroup = onToggleToolGroup,
                photoActions = photoActions,
                onMarkPlanRead = onMarkPlanRead,
                onResolveInteraction = onResolveInteraction,
                onRetryItems = onRetryItems,
            )
            is SubwindowMode.NeedsYouReviewer -> NeedsYouSubwindow(
                state = state,
                focusedId = mode.interactionId,
                onMarkPlanRead = onMarkPlanRead,
                onResolveInteraction = onResolveInteraction,
                onSendMessage = onSendMessage,
            )
            SubwindowMode.PicoHooks -> PicoHooksSubwindow(
                onLaunchSystemQr = onLaunchSystemQr,
                onOpenVoiceOrb = onOpenVoiceOrb,
            )
        }
    }
}

@Composable
private fun ColumnScope.AgentInspectorSubwindow(
    state: SpatialUiState,
    mode: SubwindowMode.AgentInspector,
    onSwitchTab: (SubwindowTab) -> Unit,
    onSendTerminalKeys: (SessionKey, List<String>, String) -> Unit,
    onTerminalViewport: (SessionKey, TerminalPanelRole, TerminalSize) -> Unit = { _, _, _ -> },
    onTerminalPanelGone: (SessionKey, TerminalPanelRole) -> Unit = { _, _ -> },
    onUpdateDraft: (SessionKey, String) -> Unit,
    onSendMessage: (SessionKey, String) -> Unit,
    onToggleToolGroup: (String) -> Unit,
    photoActions: PhotoComposerActions?,
    onMarkPlanRead: (String) -> Unit,
    onResolveInteraction: (Interaction, AnswerAction, AnswerDraft) -> Unit,
    onRetryItems: ((SessionKey) -> Unit)? = null,
) {
    val session = state.sessions.firstOrNull { it.key == mode.sessionKey }

    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 20.dp),
        horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
    ) {
        Row(modifier = Modifier.glassCardSurface(radius = SpatialTokens.PillRadius).padding(3.dp)) {
            SpatialSegment(stringResource(R.string.spacepro_subwindow_chat_tab), mode.tab == SubwindowTab.Chat) {
                onSwitchTab(SubwindowTab.Chat)
            }
            SpatialSegment(stringResource(R.string.spacepro_subwindow_terminal_tab), mode.tab == SubwindowTab.Terminal) {
                onSwitchTab(SubwindowTab.Terminal)
            }
            SpatialSegment(stringResource(R.string.spacepro_subwindow_approvals_tab), mode.tab == SubwindowTab.Approvals) {
                onSwitchTab(SubwindowTab.Approvals)
            }
        }
    }

    Spacer(modifier = Modifier.height(4.dp))
    Box(modifier = Modifier.weight(1f).fillMaxWidth()) {
        Crossfade(
            targetState = mode.tab,
            animationSpec = tween(durationMillis = 180),
            label = "subwindow_tab_crossfade",
        ) { activeTab ->
            when (activeTab) {
                SubwindowTab.Terminal -> LiveTerminalPanel(
                    sessionKey = mode.sessionKey,
                    role = TerminalPanelRole.Inspector,
                    state = state,
                    onSendTerminalKeys = onSendTerminalKeys,
                    onTerminalViewport = onTerminalViewport,
                    onTerminalPanelGone = onTerminalPanelGone,
                )
                SubwindowTab.Chat -> if (session != null) {
                    ConversationPane(
                        session = session,
                        state = state,
                        composerPlaceholder = stringResource(R.string.spacepro_agent_composer_placeholder),
                        onUpdateDraft = onUpdateDraft,
                        onSendMessage = onSendMessage,
                        onToggleToolGroup = onToggleToolGroup,
                        onRetryItems = onRetryItems,
                        photoActions = photoActions,
                    )
                } else {
                    Text(
                        text = stringResource(R.string.spacepro_session_unavailable),
                        style = spatialBodyStyle(),
                        modifier = Modifier.padding(SpatialTokens.GapRelaxed),
                    )
                }
                SubwindowTab.Approvals -> {
                    val sessionCards = state.actionableInteractions.filter { it.sessionKey == mode.sessionKey }
                    PendingApprovalList(
                        interactions = sessionCards,
                        reviewedPlanIds = state.reviewedPlanIds,
                        onMarkPlanRead = onMarkPlanRead,
                        onResolve = onResolveInteraction,
                        onQuickReply = onSendMessage,
                    )
                }
            }
        }
    }
}

private val TerminalPanelPadding = 16.dp
private val TerminalLineSpacing = 6.dp
private const val TerminalResizeDebounceMs = 150L

@Composable
fun LiveTerminalPanel(
    sessionKey: SessionKey,
    role: TerminalPanelRole,
    state: SpatialUiState,
    onSendTerminalKeys: (SessionKey, List<String>, String) -> Unit,
    onTerminalViewport: (SessionKey, TerminalPanelRole, TerminalSize) -> Unit = { _, _, _ -> },
    onTerminalPanelGone: (SessionKey, TerminalPanelRole) -> Unit = { _, _ -> },
) {
    val snapshot = state.terminalSnapshots[sessionKey]
    val canType = snapshot?.isLive == true || state.workspaceMode == WorkspaceMode.Demo
    var cmdInput by remember(sessionKey) { mutableStateOf("") }
    val density = LocalDensity.current
    val focusRequester = remember(sessionKey) { FocusRequester() }
    var fitted by remember(sessionKey) { mutableStateOf<TerminalSize?>(null) }
    // Fit the grid to the panel (#21529); re-sent when the hub's frames come back at another size (reconnect).
    LaunchedEffect(sessionKey, fitted, snapshot?.cols, snapshot?.rows) {
        val size = fitted ?: return@LaunchedEffect
        // Debounce: a window being dragged to a new size settles before the hub resizes the terminal.
        delay(TerminalResizeDebounceMs)
        onTerminalViewport(sessionKey, role, size)
    }
    // Leaving the screen hands the terminal size to the session's other panel, if one is still shown.
    DisposableEffect(sessionKey, role) {
        onDispose { onTerminalPanelGone(sessionKey, role) }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .padding(start = 20.dp, end = 20.dp, bottom = 20.dp),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            StatusDot(
                color = if (snapshot?.isLive == true) SpatialAccents.WorkingGreen else SpatialAccents.UnreadBlue,
                size = 8.dp,
            )
            Text(
                text = stringResource(
                    when {
                        snapshot?.isLive == true -> R.string.spacepro_terminal_live
                        state.workspaceMode == WorkspaceMode.Demo -> R.string.spacepro_terminal_demo
                        else -> R.string.spacepro_terminal_disconnected
                    },
                ),
                style = spatialMetaStyle(),
                color = if (snapshot?.isLive == true) SpatialAccents.WorkingGreen else SpatialAccents.UnreadBlue,
            )
        }

        Text(
            text = stringResource(
                R.string.spacepro_terminal_size_hint,
                snapshot?.cols ?: TerminalGeometry.DEFAULT_COLS,
                snapshot?.rows ?: TerminalGeometry.DEFAULT_ROWS,
            ),
            style = spatialMetaStyle(),
            color = PicoTheme.colorScheme.labelSecondary,
            maxLines = 1,
        )

        LazyColumn(
            modifier = Modifier
                .weight(1f)
                .fillMaxWidth()
                .readingSurface(fill = SpatialAccents.TerminalSurface)
                .spatialControlFocus()
                .onSizeChanged { px ->
                    val inner = TerminalPanelPadding.value * 2
                    val cell = TerminalGeometry.estimateCell(
                        fontSp = SpatialTokens.MetaFontSize.value,
                        lineSpacingDp = TerminalLineSpacing.value,
                        fontScale = density.fontScale,
                    )
                    fitted = TerminalGeometry.fit(
                        widthDp = px.width / density.density - inner,
                        heightDp = px.height / density.density - inner,
                        cell = cell,
                    )
                }
                // A hardware keyboard types into the terminal once it is focused (tap the output).
                .focusRequester(focusRequester)
                .onPreviewKeyEvent { event ->
                    if (!canType || event.type != KeyEventType.KeyDown) return@onPreviewKeyEvent false
                    val native = event.nativeKeyEvent
                    val plainMeta = native.metaState and
                        android.view.KeyEvent.META_CTRL_MASK.inv() and
                        android.view.KeyEvent.META_ALT_MASK.inv()
                    if (TerminalKeyMapper.isModifierOnly(native.keyCode)) return@onPreviewKeyEvent true
                    when (
                        val input = TerminalKeyMapper.map(
                            keyCode = native.keyCode,
                            unicodeChar = native.getUnicodeChar(plainMeta),
                            ctrl = native.isCtrlPressed,
                            alt = native.isAltPressed,
                            shift = native.isShiftPressed,
                        )
                    ) {
                        is TerminalKeyMapper.Input.Named -> {
                            onSendTerminalKeys(sessionKey, listOf(input.name), "")
                            true
                        }
                        is TerminalKeyMapper.Input.Text -> {
                            onSendTerminalKeys(sessionKey, emptyList(), input.text)
                            true
                        }
                        null -> false
                    }
                }
                .focusable(enabled = canType)
                .clickable(
                    enabled = canType,
                    onClickLabel = stringResource(R.string.spacepro_terminal_keyboard_hint),
                ) { focusRequester.requestFocus() }
                .padding(TerminalPanelPadding),
            verticalArrangement = Arrangement.spacedBy(TerminalLineSpacing),
        ) {
            val lines = snapshot?.lines.orEmpty()
            items(lines.indices.toList()) { idx ->
                val line = lines[idx]
                Text(
                    text = line,
                    style = spatialMetaStyle().copy(fontFamily = FontFamily.Monospace),
                    color = if (line.startsWith("$")) SpatialAccents.TerminalPrompt else SpatialAccents.TerminalText,
                )
            }
        }

        Row(horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
            Button(
                onClick = { onSendTerminalKeys(sessionKey, listOf("enter"), "") },
                enabled = canType,
                size = ButtonDefaults.Regular,
                modifier = Modifier.spatialCompactHitTarget(),
            ) { Text(text = stringResource(R.string.spacepro_key_enter), style = spatialMetaStyle(), maxLines = 1) }
            Button(
                onClick = { onSendTerminalKeys(sessionKey, listOf("tab"), "") },
                enabled = canType,
                size = ButtonDefaults.Regular,
                modifier = Modifier.spatialCompactHitTarget(),
            ) { Text(text = stringResource(R.string.spacepro_key_tab), style = spatialMetaStyle(), maxLines = 1) }
            Button(
                onClick = { onSendTerminalKeys(sessionKey, listOf("esc"), "") },
                enabled = canType,
                size = ButtonDefaults.Regular,
                modifier = Modifier.spatialCompactHitTarget(),
            ) { Text(text = stringResource(R.string.spacepro_key_esc), style = spatialMetaStyle(), maxLines = 1) }
            Button(
                onClick = { onSendTerminalKeys(sessionKey, listOf("ctrl+c"), "") },
                enabled = canType,
                size = ButtonDefaults.Regular,
                modifier = Modifier.spatialCompactHitTarget(),
            ) { Text(text = stringResource(R.string.spacepro_key_ctrl_c), style = spatialMetaStyle(), maxLines = 1) }
        }

        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
        ) {
            TextField(
                value = cmdInput,
                enabled = canType,
                onValueChange = { cmdInput = it },
                modifier = Modifier.weight(1f).defaultMinSize(minHeight = SpatialTokens.HitMin),
                placeholder = { Text(text = stringResource(R.string.spacepro_terminal_send_hint), style = spatialMetaStyle()) },
                singleLine = true,
            )
            Button(
                onClick = {
                    val trimmed = cmdInput.trim()
                    if (trimmed.isNotEmpty()) {
                        onSendTerminalKeys(sessionKey, listOf("enter"), trimmed)
                        cmdInput = ""
                    }
                },
                enabled = canType && cmdInput.isNotBlank(),
                size = ButtonDefaults.Regular,
                modifier = Modifier.spatialHitTarget(),
                colors = ButtonDefaults.buttonColors(
                    containerColor = PicoTheme.colorScheme.fillPrimary,
                    contentColor = PicoTheme.colorScheme.labelPrimaryLight,
                ),
            ) {
                Text(text = stringResource(R.string.spacepro_send), style = spatialBodyStyle(), maxLines = 1)
            }
        }
    }
}

@Composable
private fun NeedsYouSubwindow(
    state: SpatialUiState,
    focusedId: String?,
    onMarkPlanRead: (String) -> Unit,
    onResolveInteraction: (Interaction, AnswerAction, AnswerDraft) -> Unit,
    onSendMessage: (SessionKey, String) -> Unit,
) {
    val ordered = remember(state.actionableInteractions, focusedId) {
        if (focusedId == null) state.actionableInteractions
        else state.actionableInteractions.sortedByDescending { it.id == focusedId }
    }
    PendingApprovalList(
        interactions = ordered,
        reviewedPlanIds = state.reviewedPlanIds,
        onMarkPlanRead = onMarkPlanRead,
        onResolve = onResolveInteraction,
        onQuickReply = onSendMessage,
    )
}

@Composable
fun PendingApprovalList(
    interactions: List<Interaction>,
    reviewedPlanIds: Set<String>,
    onMarkPlanRead: (String) -> Unit,
    onResolve: (Interaction, AnswerAction, AnswerDraft) -> Unit,
    onQuickReply: ((SessionKey, String) -> Unit)? = null,
) {
    val confirmHaptic = rememberSpatialConfirmHaptic()
    if (interactions.isEmpty()) {
        Box(modifier = Modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
            Text(
                text = stringResource(R.string.spacepro_no_pending_requests),
                style = spatialBodyStyle(),
                color = PicoTheme.colorScheme.labelSecondary,
            )
        }
        return
    }
    LazyColumn(
        modifier = Modifier.fillMaxSize().padding(start = 20.dp, end = 20.dp, bottom = 20.dp),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        itemsIndexed(
            interactions,
            key = { _, it -> "${it.machineId}\u0000${it.sessionId}\u0000${it.id}\u0000${it.createdAt}" },
        ) { index, interaction ->
            ApprovalCard(
                interaction = interaction,
                planReviewed = interaction.id in reviewedPlanIds,
                isPrimaryCard = index == 0,
                onMarkPlanRead = { onMarkPlanRead(interaction.id) },
                onResolve = { action, draft ->
                    if (action != AnswerAction.Deny && action != AnswerAction.Reject) {
                        confirmHaptic()
                    }
                    onResolve(interaction, action, draft)
                },
                onQuickReply = onQuickReply?.let { reply -> { text -> reply(interaction.sessionKey, text) } },
            )
        }
    }
}

@Composable
private fun ApprovalCard(
    interaction: Interaction,
    planReviewed: Boolean,
    isPrimaryCard: Boolean,
    onMarkPlanRead: () -> Unit,
    onResolve: (AnswerAction, AnswerDraft) -> Unit,
    onQuickReply: ((String) -> Unit)? = null,
) {
    val summarizeDiffText = stringResource(R.string.spacepro_quick_chip_summarize_diff)
    val runTestsText = stringResource(R.string.spacepro_quick_chip_run_tests)

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .readingSurface(fill = if (isPrimaryCard) SpatialAccents.AttentionAmberContainer else SpatialAccents.ReadingInset)
            .padding(18.dp),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = interactionKindLabel(interaction.kind),
                style = spatialMetaStyle(),
                color = SpatialAccents.AttentionAmber,
            )
            interaction.sessionTitle?.takeIf(String::isNotBlank)?.let { title ->
                Text(
                    text = title,
                    style = spatialMetaStyle(),
                    color = PicoTheme.colorScheme.labelTertiary,
                    maxLines = 1,
                )
            }
        }

        val summaryText = interaction.summary
            ?: interaction.questions?.firstOrNull()?.question
            ?: interaction.dialog?.question
            ?: interaction.toolName.orEmpty()
        if (summaryText.isNotBlank()) {
            Text(
                text = summaryText,
                style = spatialBodyStyle(),
                color = PicoTheme.colorScheme.labelPrimary,
            )
        }

        val fullPlan = interaction.plan?.takeIf(String::isNotBlank)
        if (interaction.kind == "plan" && fullPlan != null) {
            // Render the complete scrollable plan (never truncated) before unlocking ApproveAll.
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = 260.dp)
                    .clip(RoundedCornerShape(SpatialTokens.ControlRadius))
                    .background(SpatialAccents.TerminalSurface)
                    .padding(14.dp)
                    .verticalScroll(rememberScrollState()),
            ) {
                Text(
                    text = fullPlan,
                    style = spatialBodyStyle(),
                    color = PicoTheme.colorScheme.labelPrimary,
                )
            }
        }

        if (onQuickReply != null && (interaction.kind == "permission" || interaction.kind == "plan")) {
            Row(horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
                Button(
                    onClick = { onQuickReply(summarizeDiffText) },
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialHitTarget(),
                ) {
                    Text(text = summarizeDiffText, style = spatialMetaStyle(), maxLines = 1)
                }
                Button(
                    onClick = { onQuickReply(runTestsText) },
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialHitTarget(),
                ) {
                    Text(text = runTestsText, style = spatialMetaStyle(), maxLines = 1)
                }
            }
        }

        when (interaction.kind) {
            "permission" -> SpatialPermissionControls(
                interaction = interaction,
                isPrimaryCard = isPrimaryCard,
                onResolve = onResolve,
            )

            "plan" -> Column(verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
                val hasPlanBody = !interaction.plan.isNullOrBlank()
                if (hasPlanBody && !planReviewed) {
                    Button(
                        onClick = onMarkPlanRead,
                        size = ButtonDefaults.Regular,
                        modifier = Modifier.spatialHitTarget(),
                    ) { Text(text = stringResource(R.string.spacepro_plan_mark_read), style = spatialBodyStyle(), maxLines = 1) }
                }
                // Destructive Reject separated by >= 24 dp from Approve; ApproveAll stays locked if plan text is missing.
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Button(
                        onClick = { onResolve(AnswerAction.Reject, AnswerDraft()) },
                        size = ButtonDefaults.Regular,
                        modifier = Modifier.spatialHitTarget(),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = SpatialAccents.DangerContainer,
                            contentColor = SpatialAccents.DangerRed,
                        ),
                    ) { Text(text = stringResource(R.string.spacepro_deny), style = spatialBodyStyle(), maxLines = 1) }

                    Spacer(modifier = Modifier.width(SpatialTokens.DestructiveGap))
                    Spacer(modifier = Modifier.weight(1f))

                    Button(
                        onClick = { onResolve(AnswerAction.ApproveAll, AnswerDraft()) },
                        enabled = hasPlanBody && planReviewed,
                        size = ButtonDefaults.Regular,
                        modifier = Modifier.spatialHitTarget(),
                        colors = if (isPrimaryCard) {
                            ButtonDefaults.buttonColors(
                                containerColor = PicoTheme.colorScheme.fillPrimary,
                                contentColor = PicoTheme.colorScheme.labelPrimaryLight,
                            )
                        } else {
                            ButtonDefaults.buttonColors(
                                containerColor = SpatialAccents.AttentionAmberContainer,
                                contentColor = SpatialAccents.AttentionAmber,
                            )
                        },
                    ) { Text(text = stringResource(R.string.spacepro_approve), style = spatialBodyStyle(), maxLines = 1) }
                }
            }

            "question" -> {
                val question = interaction.questions?.firstOrNull()
                if (question != null) {
                    Column(verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
                        question.options.take(4).forEach { opt ->
                            Button(
                                onClick = {
                                    onResolve(
                                        AnswerAction.Submit,
                                        AnswerDraft(picks = mapOf(question.question to setOf(opt.label))),
                                    )
                                },
                                size = ButtonDefaults.Regular,
                                modifier = Modifier.spatialHitTarget(),
                            ) { Text(text = opt.label, style = spatialBodyStyle(), maxLines = 1) }
                        }
                    }
                }
            }

            "screen" -> {
                val dialog = interaction.dialog
                if (dialog != null) {
                    Column(verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
                        dialog.options.take(4).forEach { opt ->
                            Button(
                                onClick = {
                                    onResolve(
                                        AnswerAction.ScreenOption,
                                        AnswerDraft(option = opt.key),
                                    )
                                },
                                size = ButtonDefaults.Regular,
                                modifier = Modifier.spatialHitTarget(),
                            ) { Text(text = opt.label, style = spatialBodyStyle(), maxLines = 1) }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun PicoHooksSubwindow(
    onLaunchSystemQr: () -> Unit,
    onOpenVoiceOrb: () -> Unit,
) {
    LazyColumn(
        modifier = Modifier.fillMaxSize().padding(start = 20.dp, end = 20.dp, bottom = 20.dp),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        item {
            Text(
                text = stringResource(R.string.spacepro_settings_hooks_desc),
                style = spatialBodyStyle(),
                color = PicoTheme.colorScheme.labelSecondary,
            )
        }
        item {
            Column(verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
                Button(
                    onClick = onOpenVoiceOrb,
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialHitTarget(),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = PicoTheme.colorScheme.fillPrimary,
                        contentColor = PicoTheme.colorScheme.labelPrimaryLight,
                    ),
                ) {
                    Text(text = stringResource(R.string.spacepro_settings_hooks_voice_orb), style = spatialBodyStyle(), maxLines = 1)
                }
                Button(
                    onClick = onLaunchSystemQr,
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialHitTarget(),
                ) {
                    Text(text = stringResource(R.string.spacepro_settings_hooks_launch_qr), style = spatialBodyStyle(), maxLines = 1)
                }
            }
        }
        item {
            Text(
                text = stringResource(R.string.spacepro_settings_hooks_contract_title),
                style = spatialSubtitleStyle(),
                color = PicoTheme.colorScheme.labelPrimary,
            )
        }
        item { AppFunctionsStatusLine() }
        items(PicoOsHooks.declaredFunctions, key = { it.id }) { fn ->
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .readingSurface(fill = SpatialAccents.ReadingInset)
                    .padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Text(
                    text = fn.id,
                    style = spatialMetaStyle(),
                    color = PicoTheme.colorScheme.labelPrimary,
                )
                Text(
                    text = fn.action,
                    style = spatialMetaStyle(),
                    color = PicoTheme.colorScheme.labelTertiary,
                )
                Text(
                    text = appFunctionIdentifier(fn),
                    style = spatialMetaStyle(),
                    color = PicoTheme.colorScheme.labelTertiary,
                )
            }
        }
    }
}
