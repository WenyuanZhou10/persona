package persona.spacepro.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.annotation.StringRes
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.Icon
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.foundation.hover.spatialHoverEffect
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ConnectionState
import persona.core.domain.sort.canSend
import persona.spacepro.R
import persona.spacepro.photo.PendingPhoto
import persona.spacepro.photo.PhotoFailure
import persona.spacepro.photo.PhotoMessage
import persona.spacepro.photo.PhotoSizingPolicy
import persona.spacepro.photo.PhotoState
import persona.spacepro.photo.SendGate
import persona.spacepro.state.OptimisticStatus
import persona.spacepro.state.PairingStatus
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.WorkspaceMode
import persona.spacepro.state.TranscriptRow
import persona.spacepro.state.projectTranscriptRows

/**
 * Everyday-first Assistant experience (Super Rule 4):
 * - Plain language, zero developer jargon or debug controls.
 * - Zero-friction Mac Hub auto-discovery & auto-pair progress instead of an intimidating pairing form.
 * - Collapsed-by-default tool execution (Super Rule 2) with smooth manual expand/collapse.
 * - Immediate local Processing feedback (Super Rule 5) & preserved drafts.
 * - Seamless 1-pinch Voice Orb summon directly inside the composer.
 */
@Composable
fun AssistantPane(
    state: SpatialUiState,
    onOpenVoiceOrb: () -> Unit,
    onUpdateDraft: (SessionKey, String) -> Unit,
    onSendMessage: (SessionKey, String) -> Unit,
    onToggleToolGroup: (String) -> Unit,
    onRetryItems: ((SessionKey) -> Unit)? = null,
    photoActions: PhotoComposerActions? = null,
) {
    val activeSession = state.activeAssistantSession
    if (activeSession == null) {
        Box(modifier = Modifier.fillMaxSize().padding(32.dp), contentAlignment = Alignment.Center) {
            Text(
                text = stringResource(R.string.spacepro_empty_chat),
                style = spatialBodyStyle(),
                color = PicoTheme.colorScheme.labelSecondary,
            )
        }
        return
    }

    ConversationPane(
        session = activeSession,
        state = state,
        composerPlaceholder = stringResource(R.string.spacepro_composer_placeholder),
        onOpenVoiceOrb = onOpenVoiceOrb,
        onUpdateDraft = onUpdateDraft,
        onSendMessage = onSendMessage,
        onToggleToolGroup = onToggleToolGroup,
        onRetryItems = onRetryItems,
        photoActions = photoActions,
    )
}

/**
 * The composer's photo controls (#21529): take a photo for a conversation, remove it, or retry a failed one. Null
 * hides the camera; Demo mode hides it too, since there is no computer to send a photo to.
 */
class PhotoComposerActions(
    val onAttach: (SessionKey) -> Unit,
    val onRemove: (SessionKey, String) -> Unit,
    val onRetry: (SessionKey, String) -> Unit,
)

/** Plain words for a photo problem, in the tile and in the notice strip. */
@StringRes
fun photoFailureTextRes(reason: PhotoFailure): Int = when (reason) {
    PhotoFailure.NoCamera -> R.string.spacepro_photo_no_camera
    PhotoFailure.NoCameraApp -> R.string.spacepro_photo_no_camera_app
    PhotoFailure.PermissionDenied -> R.string.spacepro_photo_permission_denied
    PhotoFailure.Cancelled, PhotoFailure.CaptureFailed -> R.string.spacepro_photo_capture_failed
    PhotoFailure.Offline -> R.string.spacepro_photo_offline
    PhotoFailure.UploadOffline -> R.string.spacepro_photo_upload_offline
    PhotoFailure.UploadTooLarge -> R.string.spacepro_photo_upload_too_large
    PhotoFailure.UploadUnsupported -> R.string.spacepro_photo_upload_unsupported
    PhotoFailure.UploadFailed -> R.string.spacepro_photo_upload_failed
    PhotoFailure.DemoMode -> R.string.spacepro_photo_demo_unavailable
}

@Composable
fun ConnectionWelcome(
    state: SpatialUiState,
    onConnect: () -> Unit,
    onRetry: () -> Unit,
    onOtherMethods: () -> Unit,
) {
    val busy = state.autoPairingInProgress || state.pairingStatus is PairingStatus.Connecting
    val probe = state.localHubProbe
    val title = when {
        busy -> R.string.spacepro_connecting_mac_hub_title
        probe.detected -> R.string.spacepro_local_hub_detected_title
        probe.probing -> R.string.spacepro_checking_local_hub
        else -> R.string.spacepro_connect_computer
    }
    Box(Modifier.fillMaxSize().padding(SpatialTokens.GapRelaxed), contentAlignment = Alignment.Center) {
        Column(
            modifier = Modifier.widthIn(max = 480.dp),
            verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
        ) {
            Text(stringResource(R.string.spacepro_app_name), style = spatialMetaStyle(), color = PicoTheme.colorScheme.labelSecondary)
            Text(stringResource(title), style = spatialHeroTitleStyle(), color = PicoTheme.colorScheme.labelPrimary)
            Text(probe.hubName?.takeIf { probe.detected && it.isNotBlank() } ?: stringResource(R.string.spacepro_welcome_subtitle),
                style = spatialBodyStyle(), color = PicoTheme.colorScheme.labelSecondary)
            if (state.pairingStatus is PairingStatus.Failed) {
                Text(localizedPairingError(state.pairingStatus.message), style = spatialMetaStyle(), color = SpatialAccents.DangerRed)
            }
            Row(horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
                if (!busy && !probe.probing) {
                    Button(onClick = if (probe.detected) onConnect else onRetry, modifier = Modifier.spatialHitTarget()) {
                        Text(stringResource(if (probe.detected) R.string.spacepro_connect_mac_hub else R.string.spacepro_retry_discovery),
                            style = spatialBodyStyle(), maxLines = 1)
                    }
                }
                Button(onClick = onOtherMethods, modifier = Modifier.spatialHitTarget(), colors = ButtonDefaults.buttonColors(
                    containerColor = PicoTheme.colorScheme.fillSecondary, contentColor = PicoTheme.colorScheme.labelPrimary,
                )) { Text(stringResource(R.string.spacepro_other_connect_ways), style = spatialBodyStyle(), maxLines = 1) }
            }
        }
    }
}

@Composable
fun ConversationPane(
    session: Session,
    state: SpatialUiState,
    composerPlaceholder: String,
    onOpenVoiceOrb: (() -> Unit)? = null,
    onUpdateDraft: (SessionKey, String) -> Unit,
    onSendMessage: (SessionKey, String) -> Unit,
    onToggleToolGroup: (String) -> Unit,
    onRetryItems: ((SessionKey) -> Unit)? = null,
    photoActions: PhotoComposerActions? = null,
) {
    val rawItems = state.itemsBySession[session.key].orEmpty()
    val itemsLoad = state.itemsLoadBySession[session.key]
    val optimistic = state.optimisticMessages[session.key].orEmpty()
    val rows = remember(rawItems, optimistic) { projectTranscriptRows(rawItems, optimistic) }
    val draft = state.drafts[session.key].orEmpty()
    val photos = state.pendingPhotos[session.key].orEmpty()
    val photosSending = state.sendingPhotos[session.key].orEmpty().size
    val sendGate = PhotoMessage.canSend(draft, photos)
    // Demo mode has no computer to send a photo to: no camera button there. One photo per message (#21529).
    val camera = photoActions?.takeIf {
        state.workspaceMode is WorkspaceMode.Live &&
            photos.size + photosSending < PhotoSizingPolicy.MAX_PHOTOS_PER_MESSAGE
    }
    val speaker = if (session.assistant) stringResource(R.string.spacepro_app_name)
        else session.agentLabel.takeIf(String::isNotBlank) ?: session.displayTitle
    val computerName = state.machines.firstOrNull { it.id == session.machineId }?.displayName
    // The voice window addresses the personal assistant, never a computer agent session.
    val voiceAction = onOpenVoiceOrb?.takeIf {
        session.assistant && (state.workspaceMode as? WorkspaceMode.Live)?.connectionState ==
            ConnectionState.Online
    }
    val listState = rememberLazyListState()

    LaunchedEffect(session.key, rows.size) {
        if (rows.isNotEmpty()) {
            listState.animateScrollToItem(rows.lastIndex)
        }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .padding(start = 24.dp, end = 24.dp, bottom = 24.dp),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        val showsItemsError = itemsLoad != null && itemsLoad.errorKind != null && (rawItems.isEmpty() || !itemsLoad.anchored)
        if (showsItemsError) {
            SpatialItemsLoadErrorBanner(
                loadState = itemsLoad,
                onRetry = { onRetryItems?.invoke(session.key) },
            )
        }
        if (rows.isEmpty()) {
            Box(
                modifier = Modifier.weight(1f).fillMaxWidth(),
                contentAlignment = Alignment.Center,
            ) {
                if (!showsItemsError) {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
                    ) {
                        SessionMark(R.drawable.ic_lucide_messages_square)
                        Text(speaker, style = spatialTitleStyle(), color = PicoTheme.colorScheme.labelPrimary)
                        Text(stringResource(if (session.canSend) R.string.spacepro_empty_chat else R.string.spacepro_no_messages), style = spatialBodyStyle(),
                            color = PicoTheme.colorScheme.labelSecondary)
                    }
                }
            }
        } else {
            LazyColumn(
                state = listState,
                modifier = Modifier.weight(1f).fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
            ) {
                items(rows, key = { it.stableId }) { row ->
                    when (row) {
                        is TranscriptRow.MessageRow -> ChatBubbleRow(row)
                        is TranscriptRow.ToolGroupRow -> CollapsedToolsRow(
                            row = row,
                            expanded = row.stableId in state.expandedToolGroups,
                            onToggle = { onToggleToolGroup(row.stableId) },
                        )
                    }
                }
            }
        }

        if (session.canSend) {
            SessionComposer(
                value = draft,
                placeholder = composerPlaceholder,
                recipient = speaker,
                isAssistant = session.assistant,
                computerName = computerName?.takeUnless { session.assistant },
                voiceAction = voiceAction,
                sendGate = sendGate,
                photos = photos.takeIf { photoActions != null }.orEmpty(),
                onAttachPhoto = camera?.let { actions -> { actions.onAttach(session.key) } },
                onRemovePhoto = { id -> if (photoActions != null) photoActions.onRemove(session.key, id) },
                onRetryPhoto = { id -> if (photoActions != null) photoActions.onRetry(session.key, id) },
                onChange = { onUpdateDraft(session.key, it) },
                onSend = { onSendMessage(session.key, draft) },
            )
        } else {
            Text(stringResource(R.string.spacepro_read_only_session), style = spatialMetaStyle(),
                color = PicoTheme.colorScheme.labelSecondary, modifier = Modifier.padding(SpatialTokens.GapMin))
        }
    }
}

@Composable
private fun SessionComposer(
    value: String,
    placeholder: String,
    recipient: String,
    isAssistant: Boolean,
    computerName: String?,
    voiceAction: (() -> Unit)?,
    sendGate: SendGate,
    photos: List<PendingPhoto>,
    onAttachPhoto: (() -> Unit)?,
    onRemovePhoto: (String) -> Unit,
    onRetryPhoto: (String) -> Unit,
    onChange: (String) -> Unit,
    onSend: () -> Unit,
) {
    // Words or a ready photo can be sent; a photo still capturing or uploading (or failed) holds Send (#21529).
    val canSend = sendGate == SendGate.Ready
    // The microphone only replaces Send while the composer is truly empty: no words and no photos.
    val voice = sendGate == SendGate.Empty && voiceAction != null
    val action = if (voiceAction != null && voice) voiceAction else onSend
    val enabled = canSend || voice
    val ink = PicoTheme.colorScheme.labelPrimary
    val secondary = PicoTheme.colorScheme.labelSecondary
    val description = stringResource(if (voice) R.string.spacepro_voice_button_desc else R.string.spacepro_send)
    Box(modifier = Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
        Column(
            modifier = Modifier.widthIn(max = SpatialTokens.ReadingWidth).fillMaxWidth()
                .glassCardSurface(SpatialGlass.Floating, radius = SpatialTokens.WindowRadius)
                .padding(horizontal = SpatialTokens.GapMin, vertical = SpatialTokens.ComposerInset),
        ) {
            if (photos.isNotEmpty()) {
                LazyRow(
                    modifier = Modifier.fillMaxWidth().padding(top = SpatialTokens.ComposerInset),
                    horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
                ) {
                    items(photos, key = { it.id }) { photo ->
                        PendingPhotoTile(
                            photo = photo,
                            onRemove = { onRemovePhoto(photo.id) },
                            onRetry = { onRetryPhoto(photo.id) },
                        )
                    }
                }
            }
            BasicTextField(
                value = value,
                onValueChange = onChange,
                modifier = Modifier.fillMaxWidth().heightIn(min = SpatialTokens.CompactHitMin)
                    .spatialControlFocus()
                    .semantics { contentDescription = placeholder },
                textStyle = spatialBodyStyle().copy(color = ink),
                cursorBrush = SolidColor(ink),
                maxLines = 4,
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Send),
                keyboardActions = KeyboardActions(onSend = { if (canSend) onSend() }),
                decorationBox = { field ->
                    Box(modifier = Modifier.padding(horizontal = SpatialTokens.ComposerInset, vertical = SpatialTokens.GapCozy),
                        contentAlignment = Alignment.CenterStart) {
                        if (value.isEmpty()) Text(placeholder, style = spatialBodyStyle(), color = secondary)
                        field()
                    }
                },
            )
            Row(
                modifier = Modifier.fillMaxWidth().padding(start = SpatialTokens.ComposerInset),
                horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                SpatialLeadingIcon(
                    if (isAssistant) R.drawable.ic_lucide_message_circle else R.drawable.ic_lucide_terminal,
                    tint = secondary,
                )
                val context = listOfNotNull(recipient, computerName).joinToString(" · ")
                Text(context, style = spatialMetaStyle(), color = secondary, modifier = Modifier.weight(1f),
                    maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (onAttachPhoto != null) {
                    SpatialSecondaryIconButton(onClick = onAttachPhoto, modifier = Modifier.spatialIconTarget()) {
                        SpatialLeadingIcon(
                            R.drawable.ic_spacepro_camera,
                            contentDescription = stringResource(R.string.spacepro_attach_photo),
                            tint = secondary,
                        )
                    }
                }
                Box(
                    modifier = Modifier.spatialIconTarget().clip(CircleShape)
                        .background(if (canSend) PicoTheme.colorScheme.fillPrimary else PicoTheme.colorScheme.fillSecondary)
                        .spatialControlFocus(SpatialTokens.PillRadius)
                        .spatialHoverEffect()
                        .clickable(enabled = enabled, role = Role.Button, onClick = action)
                        .semantics { contentDescription = description },
                    contentAlignment = Alignment.Center,
                ) {
                    SpatialLeadingIcon(
                        if (voice) R.drawable.ic_lucide_mic else R.drawable.ic_lucide_arrow_up,
                        tint = if (canSend) PicoTheme.colorScheme.labelPrimaryLight else secondary,
                    )
                }
            }
        }
    }
}

@Composable
private fun ChatBubbleRow(row: TranscriptRow.MessageRow) {
    val alignment = if (row.isUser) Alignment.End else Alignment.Start
    val surfaceColor = if (row.isUser) SpatialAccents.UserBubbleSurface else Color.Transparent

    Column(
        modifier = Modifier.fillMaxWidth(),
        horizontalAlignment = alignment,
    ) {
        Column(
            modifier = Modifier
                .widthIn(max = 680.dp)
                .readingSurface(fill = surfaceColor)
                .padding(horizontal = 18.dp, vertical = 14.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (row.text.isNotEmpty()) {
                Text(
                    text = row.text,
                    style = spatialBodyStyle(),
                    color = PicoTheme.colorScheme.labelPrimary,
                )
            }
            if (row.imageCount > 0) {
                Text(
                    text = pluralStringResource(R.plurals.spacepro_photo_count, row.imageCount, row.imageCount),
                    style = spatialMetaStyle(),
                    color = PicoTheme.colorScheme.labelSecondary,
                )
            }
            row.optimisticStatus?.let { status ->
                val statusRes = when (status) {
                    OptimisticStatus.Processing -> R.string.spacepro_processing
                    OptimisticStatus.Held -> R.string.spacepro_held
                    OptimisticStatus.Delivered -> R.string.spacepro_delivered
                    OptimisticStatus.Failed -> R.string.spacepro_failed_to_send
                }
                val statusColor = when (status) {
                    OptimisticStatus.Processing -> SpatialAccents.AttentionAmber
                    OptimisticStatus.Held -> SpatialAccents.UnreadBlue
                    OptimisticStatus.Delivered -> PicoTheme.colorScheme.labelTertiary
                    OptimisticStatus.Failed -> SpatialAccents.DangerRed
                }
                Text(
                    text = stringResource(statusRes),
                    style = spatialMetaStyle(),
                    color = statusColor,
                )
            }
        }
    }
}

/** One photo waiting in the composer: what it is doing in plain words, Remove, and Retry when that can help. */
@Composable
private fun PendingPhotoTile(
    photo: PendingPhoto,
    onRemove: () -> Unit,
    onRetry: () -> Unit,
) {
    val state = photo.state
    val (label, color) = when (state) {
        PhotoState.Capturing -> stringResource(R.string.spacepro_photo_capturing) to SpatialAccents.AttentionAmber
        PhotoState.Staging, PhotoState.Uploading ->
            stringResource(R.string.spacepro_photo_uploading) to SpatialAccents.AttentionAmber
        is PhotoState.Ready -> stringResource(R.string.spacepro_photo_ready) to SpatialAccents.WorkingGreen
        is PhotoState.Failed -> stringResource(photoFailureTextRes(state.reason)) to SpatialAccents.DangerRed
    }
    Row(
        modifier = Modifier
            .widthIn(max = SpatialTokens.PhotoTileMaxWidth)
            .readingSurface(fill = SpatialAccents.ReadingInset)
            .padding(SpatialTokens.CardInset),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(SpatialTokens.CardInset),
    ) {
        SpatialLeadingIcon(R.drawable.ic_spacepro_camera)
        Text(
            text = label,
            style = spatialMetaStyle(),
            color = color,
            maxLines = 3,
            modifier = Modifier.weight(1f, fill = false),
        )
        val secondaryColors = ButtonDefaults.buttonColors(
            containerColor = PicoTheme.colorScheme.fillSecondary,
            contentColor = PicoTheme.colorScheme.labelPrimary,
        )
        if (state is PhotoState.Failed && state.retryable) {
            Button(
                onClick = onRetry,
                size = ButtonDefaults.Regular,
                modifier = Modifier.spatialHitTarget(),
                colors = secondaryColors,
            ) {
                Text(text = stringResource(R.string.spacepro_retry), style = spatialMetaStyle(), maxLines = 1)
            }
        }
        Button(
            onClick = onRemove,
            size = ButtonDefaults.Regular,
            modifier = Modifier.spatialHitTarget(),
            colors = secondaryColors,
            leadingIcon = { SpatialLeadingIcon(R.drawable.ic_spacepro_close) },
        ) {
            Text(text = stringResource(R.string.spacepro_photo_remove), style = spatialMetaStyle(), maxLines = 1)
        }
    }
}

/** Super Rule 2: collapsed by default into one expandable summary line; manual inspection always available. */
@Composable
private fun CollapsedToolsRow(
    row: TranscriptRow.ToolGroupRow,
    expanded: Boolean,
    onToggle: () -> Unit,
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .defaultMinSize(minHeight = SpatialTokens.CompactHitMin)
            .readingSurface(fill = SpatialAccents.ReadingInset)
            .spatialControlFocus()
            .spatialHoverEffect()
            .clickable(onClick = onToggle)
            .padding(horizontal = 18.dp, vertical = 14.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        val label = if (expanded) {
            stringResource(R.string.spacepro_tools_summary_expanded, row.steps.size)
        } else {
            stringResource(R.string.spacepro_tools_summary_collapsed, row.steps.size)
        }
        Text(
            text = label,
            style = spatialBodyStyle(),
            color = PicoTheme.colorScheme.labelSecondary,
        )
        AnimatedVisibility(
            visible = expanded,
            enter = expandVertically() + fadeIn(),
            exit = shrinkVertically() + fadeOut(),
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                row.steps.forEach { step ->
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text(
                            text = step.name,
                            style = spatialMetaStyle(),
                            color = if (step.isError) SpatialAccents.DangerRed else PicoTheme.colorScheme.labelPrimary,
                        )
                        if (step.detail.isNotBlank()) {
                            Text(
                                text = step.detail,
                                style = spatialMetaStyle(),
                                color = PicoTheme.colorScheme.labelSecondary,
                            )
                        }
                    }
                }
            }
        }
    }
}
