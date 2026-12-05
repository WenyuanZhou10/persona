package persona.spacepro.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.Divider
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.design.TitleBar
import persona.core.contracts.AgentState
import persona.spacepro.R
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.i18n.SpatialLocale
import persona.spacepro.state.DetachedWindowBinding
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.TerminalPanelRole

/**
 * Independent pop-out spatial WindowContainer (`persona_agent_window`) for a single live Agent:
 * pairs the agent conversation + approval deck on the left with its live VT terminal on the right,
 * wrapped with consistent SpacePro localization and 1-pinch Interrupt support.
 */
@Composable
fun DetachedAgentWindow(
    controller: SpatialAppController,
    bundleMachineId: String?,
    bundleSessionId: String?,
    modifier: Modifier = Modifier,
) {
    val state by controller.state.collectAsState()
    // Resolved once per window: later pop-outs or selection changes must never retarget this window (#21529).
    val binding = remember(controller, bundleMachineId, bundleSessionId) {
        DetachedWindowBinding.resolve(bundleMachineId, bundleSessionId, controller.state.value.poppedAgentWindowKey)
    }
    val targetKey = binding.key
    val baseContext = LocalContext.current
    val localizedContext = remember(baseContext, state.selectedLanguageTag) {
        SpatialLocale.wrapContext(baseContext, state.selectedLanguageTag)
    }

    CompositionLocalProvider(LocalContext provides localizedContext) {
        val context = LocalContext.current
        val photoActions = remember(controller, context) {
            PhotoComposerActions(
                onAttach = { key -> controller.attachPhoto(context, key) },
                onRemove = controller::removePendingPhoto,
                onRetry = { key, id -> controller.retryPendingPhoto(context, key, id) },
            )
        }
        val session = targetKey?.let { key -> state.sessions.firstOrNull { it.key == key } }
        val machine = session?.let { s -> state.machines.firstOrNull { it.id == s.machineId } }

        DisposableEffect(targetKey) {
            if (targetKey != null) {
                controller.attachDetachedAgentWindow(targetKey)
            }
            onDispose {
                if (targetKey != null) {
                    controller.detachAgentWindow(targetKey)
                }
            }
        }

        Column(modifier = modifier.fillMaxSize().glassCardSurface(SpatialGlass.Window, SpatialTokens.WindowRadius)) {
            TitleBar(
                title = {
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(
                            text = session?.displayTitle ?: stringResource(R.string.spacepro_nav_agents),
                            style = spatialTitleStyle(),
                            maxLines = 1,
                        )
                        val meta = listOfNotNull(
                            machine?.displayName,
                            session?.agentLabel?.takeIf(String::isNotBlank),
                            session?.branch?.takeIf(String::isNotBlank),
                        ).joinToString(" · ")
                        if (meta.isNotEmpty()) {
                            Text(
                                text = meta,
                                style = spatialMetaStyle(),
                                color = PicoTheme.colorScheme.labelTertiary,
                                maxLines = 1,
                            )
                        }
                    }
                },
                trailingActions = {
                    session?.let { s ->
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(14.dp),
                        ) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                StatusDot(
                                    color = agentStateColor(s.foldedState),
                                    size = 9.dp,
                                )
                                Text(
                                    text = stringResource(agentStateLabelRes(s.foldedState)),
                                    style = spatialMetaStyle(),
                                    color = agentStateColor(s.foldedState),
                                    maxLines = 1,
                                )
                            }
                            if (s.foldedState == AgentState.Working) {
                                Button(
                                    onClick = { controller.interruptSession(s.key) },
                                    size = ButtonDefaults.Regular,
                                    modifier = Modifier.spatialCompactHitTarget(),
                                    colors = ButtonDefaults.buttonColors(
                                        containerColor = SpatialAccents.DangerContainer,
                                        contentColor = SpatialAccents.DangerRed,
                                    ),
                                    leadingIcon = {
                                        SpatialLeadingIcon(R.drawable.ic_spacepro_stop, tint = SpatialAccents.DangerRed)
                                    },
                                ) {
                                    Text(
                                        text = stringResource(R.string.spacepro_interrupt),
                                        style = spatialMetaStyle(),
                                        maxLines = 1,
                                    )
                                }
                            }
                        }
                    }
                },
            )

            if (session == null) {
                Box(modifier = Modifier.weight(1f).fillMaxWidth().padding(32.dp), contentAlignment = Alignment.Center) {
                    Text(
                        text = stringResource(
                            if (binding is DetachedWindowBinding.Binding.Unbound) R.string.spacepro_detached_window_unbound
                            else R.string.spacepro_no_agents,
                        ),
                        style = spatialBodyStyle(),
                        color = PicoTheme.colorScheme.labelSecondary,
                    )
                }
                return@CompositionLocalProvider
            }

            val detachedNotice = state.bannerNotice?.let { localizedNotice(it) }
                ?: state.approvalReceipt?.takeIf { it.sessionKey == session.key }?.let { formatApprovalReceipt(it) }
            if (detachedNotice != null) {
                NoticeStrip(
                    notice = detachedNotice,
                    onDismiss = {
                        if (state.bannerNotice != null) controller.dismissBannerNotice()
                        else controller.dismissApprovalReceipt()
                    },
                )
            }

            val pendingForSession = state.actionableInteractions.filter { it.sessionKey == session.key }
            Row(
                modifier = Modifier.weight(1f).fillMaxWidth().padding(SpatialTokens.CardInset).readingSurface(),
                horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
            ) {
                Column(modifier = Modifier.weight(1f).fillMaxHeight()) {
                    if (pendingForSession.isNotEmpty()) {
                        Box(modifier = Modifier.weight(0.45f).fillMaxWidth()) {
                            PendingApprovalList(
                                interactions = pendingForSession,
                                reviewedPlanIds = state.reviewedPlanIds,
                                onMarkPlanRead = controller::markPlanReviewed,
                                onResolve = controller::resolveInteraction,
                                onQuickReply = controller::sendMessage,
                            )
                        }
                        Divider(modifier = Modifier.fillMaxWidth())
                    }
                    Box(modifier = Modifier.weight(1f).fillMaxWidth()) {
                        ConversationPane(
                            session = session,
                            state = state,
                            composerPlaceholder = stringResource(R.string.spacepro_agent_composer_placeholder),
                            onOpenVoiceOrb = { PicoOsHooks.openVoiceOrbWindow(context) },
                            onUpdateDraft = controller::updateDraft,
                            onSendMessage = controller::sendMessage,
                            onToggleToolGroup = controller::toggleToolGroupExpanded,
                            onRetryItems = controller::retrySessionItems,
                            photoActions = photoActions,
                        )
                    }
                }

                Box(modifier = Modifier.weight(0.95f).fillMaxHeight()) {
                    LiveTerminalPanel(
                        sessionKey = session.key,
                        role = TerminalPanelRole.Detached,
                        state = state,
                        onSendTerminalKeys = controller::sendTerminalKeys,
                        onTerminalViewport = controller::setTerminalViewport,
                        onTerminalPanelGone = controller::releaseTerminalViewport,
                    )
                }
            }
        }
    }
}
