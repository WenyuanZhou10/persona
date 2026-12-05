import Foundation
import Testing
@testable import Persona
import PersonaWire

@MainActor
struct OutboundSenderApprovalTests {
    private let botOption = SenderOption(
        key: "larkcli:bot",
        label: "Alpha Bot",
        detail: "Workspace bot account",
        connector: "larkcli",
        identity: "bot",
        chatScope: "group"
    )
    private let disabledBotOption = SenderOption(
        key: "larkcli:bot",
        label: "Alpha Bot",
        detail: "Workspace bot account",
        connector: "larkcli",
        identity: "bot",
        chatScope: "group",
        disabled: true,
        unavailableReason: "Bot is not in this group"
    )
    private let userOption = SenderOption(
        key: "lark:user",
        label: "Personal Account",
        detail: "Direct account",
        connector: "lark",
        identity: "user",
        chatScope: "owner_dm",
        hint: "Recipients will see this as sent by you."
    )
    private let disabledUserOption = SenderOption(
        key: "lark:user",
        label: "Personal Account",
        detail: "Direct account",
        connector: "lark",
        identity: "user",
        chatScope: "owner_dm",
        disabled: true,
        unavailableReason: "Account is signed out"
    )

    @Test func interactionSenderOptionsAndEditableTextRoundTrip() throws {
        let json = """
        {
          "id": "ix_sender_1",
          "machine_id": "m1",
          "session_id": "s1",
          "kind": "permission",
          "tool_name": "message_send",
          "summary": "Send update to sample chat",
          "editable_text": "Original draft text",
          "default_sender": "larkcli:bot",
          "sender_options": [
            {
              "key": "larkcli:bot",
              "label": "Alpha Bot",
              "detail": "Workspace bot",
              "connector": "larkcli",
              "identity": "bot",
              "chat_scope": "group",
              "disabled": false
            },
            {
              "key": "lark:user",
              "label": "Personal Account",
              "connector": "lark",
              "identity": "user",
              "chat_scope": "owner_dm",
              "disabled": true,
              "unavailable_reason": "Signed out",
              "hint": "Sends as you"
            }
          ]
        }
        """
        let decoded = try JSON.decoder.decode(Interaction.self, from: Data(json.utf8))
        #expect(decoded.hasSenderOptions)
        #expect(decoded.hasEditableText)
        #expect(decoded.requiresInteractiveApproval)
        #expect(decoded.requiresInput)
        #expect(!decoded.requiresFieldInput)
        #expect(decoded.defaultSender == "larkcli:bot")
        #expect(decoded.editableText == "Original draft text")
        #expect(decoded.senderOptions?.count == 2)
        #expect(decoded.senderOptions?[0].isAvailable == true)
        #expect(decoded.senderOptions?[1].isDisabled == true)
        #expect(decoded.senderOptions?[1].unavailableReason == "Signed out")
        #expect(decoded.senderOptions?[1].chatScope == "owner_dm")
        #expect(decoded.senderOptions?[1].isUserIdentity == true)

        let reencoded = try JSON.encoder.encode(decoded)
        let reparsed = try JSON.decoder.decode(Interaction.self, from: reencoded)
        #expect(reparsed.senderOptions == decoded.senderOptions)
        #expect(reparsed.defaultSender == decoded.defaultSender)
        #expect(reparsed.editableText == decoded.editableText)
    }

    @Test func resolutionEncodingStripsSenderAndEditedTextOnDenyAndAlways() throws {
        let allow = Resolution.permissionAllow(always: false, selectedSender: "larkcli:bot", editedText: "Revised text")
        let allowObj = try #require(try JSONSerialization.jsonObject(with: JSON.encoder.encode(allow)) as? [String: Any])
        #expect(allowObj["allow"] as? Bool == true)
        #expect(allowObj["selected_sender"] as? String == "larkcli:bot")
        #expect(allowObj["edited_text"] as? String == "Revised text")
        #expect(allowObj["always"] == nil)

        // Even if constructed directly with polluted fields, deny/always/dismiss/cancel must never emit them on the wire.
        let pollutedDeny = Resolution(allow: false, message: "Not now", selectedSender: "lark:user", editedText: "Should drop")
        let denyObj = try #require(try JSONSerialization.jsonObject(with: JSON.encoder.encode(pollutedDeny)) as? [String: Any])
        #expect(denyObj["allow"] as? Bool == false)
        #expect(denyObj["message"] as? String == "Not now")
        #expect(denyObj["selected_sender"] == nil)
        #expect(denyObj["edited_text"] == nil)

        let pollutedAlways = Resolution(allow: true, always: true, selectedSender: "larkcli:bot", editedText: "Should drop")
        let alwaysObj = try #require(try JSONSerialization.jsonObject(with: JSON.encoder.encode(pollutedAlways)) as? [String: Any])
        #expect(alwaysObj["always"] as? Bool == true)
        #expect(alwaysObj["selected_sender"] == nil)
        #expect(alwaysObj["edited_text"] == nil)

        let blankEdited = Resolution(allow: true, selectedSender: "  ", editedText: "   ")
        let blankObj = try #require(try JSONSerialization.jsonObject(with: JSON.encoder.encode(blankEdited)) as? [String: Any])
        #expect(blankObj["selected_sender"] == nil)
        #expect(blankObj["edited_text"] == nil)
    }

    @Test func nonAutoPromotionNeverPromotesPersonalIdentityWhenDefaultEmptyOrDisabled() {
        // Case 1: empty default with available bot + personal option -> must NOT silently select either.
        var emptyDefault = OutboundSenderSelectionState(
            scopeKey: "ix_1",
            options: [botOption, userOption],
            defaultSender: nil
        )
        #expect(emptyDefault.selected == nil)
        #expect(!emptyDefault.canSend)
        #expect(emptyDefault.needsExplicitPick)
        #expect(emptyDefault.effectiveSelected == nil)
        #expect(!emptyDefault.showsPersonalSendCue)
        #expect(emptyDefault.blockingHint(forApproval: true) == String(localized: "Choose an available sender before allowing."))

        // Explicit pick of personal account enables send and turns on personal-send cue.
        emptyDefault.select("lark:user")
        #expect(emptyDefault.canSend)
        #expect(emptyDefault.effectiveSelected == "lark:user")
        #expect(emptyDefault.showsPersonalSendCue)

        // Case 2: disabled default bot with available personal account -> NEVER auto-promotes personal account!
        var disabledDefault = OutboundSenderSelectionState(
            scopeKey: "ix_2",
            options: [disabledBotOption, userOption],
            defaultSender: "larkcli:bot"
        )
        #expect(disabledDefault.selectedKey == "larkcli:bot")
        #expect(disabledDefault.isSelectedDisabled)
        #expect(!disabledDefault.canSend)
        #expect(disabledDefault.effectiveSelected == nil)
        #expect(!disabledDefault.showsPersonalSendCue)
        #expect(disabledDefault.blockingHint(forApproval: true) == String(localized: "Choose another available sender to allow."))

        // Trying to select a disabled option is ignored.
        disabledDefault.select("larkcli:bot")
        #expect(!disabledDefault.canSend)

        // Explicit user selection succeeds.
        disabledDefault.select("lark:user")
        #expect(disabledDefault.canSend)
        #expect(disabledDefault.effectiveSelected == "lark:user")
        #expect(disabledDefault.showsPersonalSendCue)

        // Case 3: all options disabled -> blocks allow with clear explanation.
        let allDisabled = OutboundSenderSelectionState(
            scopeKey: "ix_3",
            options: [disabledBotOption, disabledUserOption],
            defaultSender: "larkcli:bot"
        )
        #expect(allDisabled.allDisabled)
        #expect(!allDisabled.canSend)
        #expect(allDisabled.blockingHint(forApproval: true) == String(localized: "No sender is currently available. You can deny this request."))
    }

    @Test func senderOptionsHideAlwaysAndEditableTextOnlySendsWhenChanged() {
        let ixWithSenders = Interaction(
            id: "ix_senders",
            machineID: "m1",
            sessionID: "s1",
            kind: .permission,
            toolName: "message_send",
            senderOptions: [botOption, userOption],
            defaultSender: "larkcli:bot",
            editableText: "Hello team"
        )
        #expect(!ixWithSenders.offersAlways)
        #expect(!BUIPermissionForm.choices(ixWithSenders).contains { $0.label == String(localized: "Always Allow in Session") })

        var draft = PermissionApprovalDraft(interaction: ixWithSenders)
        #expect(draft.canAllow)
        #expect(!draft.textChanged)
        #expect(!draft.offersAlways(for: ixWithSenders, baseOffersAlways: true))

        // Unmodified editable_text must NOT send edited_text.
        let unchangedAllow = draft.allowResolution(for: ixWithSenders)
        #expect(unchangedAllow?.allow == true)
        #expect(unchangedAllow?.selectedSender == "larkcli:bot")
        #expect(unchangedAllow?.editedText == nil)

        // Modified text sends edited_text and never allows Always.
        draft.editedText = "Updated hello team"
        #expect(draft.textChanged)
        let editedAllow = draft.allowResolution(for: ixWithSenders)
        #expect(editedAllow?.editedText == "Updated hello team")
        #expect(draft.allowResolution(always: true, for: ixWithSenders, baseOffersAlways: true) == nil)

        // Blank edited text disables Allow.
        draft.editedText = "   "
        #expect(draft.editedTextEmpty)
        #expect(!draft.canAllow)
        #expect(draft.allowResolution(for: ixWithSenders) == nil)

        // Deny with reason blocks Allow and strips selected_sender / edited_text.
        draft.editedText = "Updated hello team"
        draft.denyReason = "Wrong recipient"
        #expect(!draft.canAllow)
        let deny = draft.denyResolution()
        #expect(deny.allow == false)
        #expect(deny.message == "Wrong recipient")
        #expect(deny.selectedSender == nil)
        #expect(deny.editedText == nil)

        // Editable card without sender_options keeps Always only while text is unedited.
        let editableOnly = Interaction(
            id: "ix_edit_only",
            machineID: "m1",
            sessionID: "s1",
            kind: .permission,
            toolName: "message_send",
            editableText: "Initial body"
        )
        #expect(editableOnly.offersAlways)
        var editDraft = PermissionApprovalDraft(interaction: editableOnly)
        #expect(editDraft.offersAlways(for: editableOnly, baseOffersAlways: editableOnly.offersAlways))
        editDraft.editedText = "Modified body"
        #expect(!editDraft.offersAlways(for: editableOnly, baseOffersAlways: editableOnly.offersAlways))

        // Exact-phrase owner approval is disabled once editable_text is changed or sender deviates from default.
        let proposal = Interaction(
            id: "ix_prop",
            machineID: "m1",
            sessionID: "s1",
            kind: .permission,
            toolName: "message_send",
            senderOptions: [botOption, userOption],
            defaultSender: "larkcli:bot",
            editableText: "Original proposal",
            approvalBatchID: "batch_1",
            ownerProposal: true,
            ownerApprovalPhrases: ["Send it"]
        )
        var propDraft = PermissionApprovalDraft(interaction: proposal)
        #expect(propDraft.canUseOwnerApprovalPhrase(for: proposal))
        propDraft.editedText = "Edited proposal"
        #expect(!propDraft.canUseOwnerApprovalPhrase(for: proposal))
        propDraft.editedText = "Original proposal"
        #expect(propDraft.canUseOwnerApprovalPhrase(for: proposal))
        propDraft.senderSelection.select("lark:user")
        #expect(!propDraft.canUseOwnerApprovalPhrase(for: proposal))
    }

    @Test func quickApprovalGuardsBlockOneTapAllowAcrossAllSurfaces() {
        let folder = FileManager.default.temporaryDirectory.appending(path: "sender-quick-" + UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let ix = Interaction(
            id: "ix_quick",
            machineID: "m1",
            sessionID: "s1",
            kind: .permission,
            toolName: "message_send",
            senderOptions: [disabledBotOption, userOption],
            defaultSender: "larkcli:bot",
            editableText: "Draft"
        )
        #expect(ix.requiresInput)
        #expect(!ix.requiresFieldInput)
        // Siri / Action button refuses one-tap approval.
        #expect(ApproveFirstIntent.resolution(for: ix) == nil)
        // Notification Allow is blocked for this card while Deny remains allowed.
        #expect(!NotificationActions.answerable(ix.id, action: NotificationActions.allow, among: [ix]))
        #expect(NotificationActions.answerable(ix.id, action: NotificationActions.deny, among: [ix]))
        // Watch projection retains requiresInput so Watch hides Allow.
        let model = AppModel(stateFolder: folder, readHubRegistry: { .registry(HubRegistry()) })
        model.replaceInteractions("", [ix])
        let watchCard = model.watchSummary().interactions.first { $0.id == ix.id }
        #expect(watchCard?.requiresInput == true)
    }

    @Test func answeredLinesEchoSelectedSenderAndEditedTagAndDenyReason() {
        let ix = Interaction(
            id: "ix_ans",
            machineID: "m1",
            sessionID: "s1",
            kind: .permission,
            senderOptions: [botOption, userOption],
            defaultSender: "larkcli:bot",
            editableText: "Draft"
        )
        let allowedBot = Answered.answerLines(ix, Resolution.permissionAllow(selectedSender: "larkcli:bot"))
        #expect(allowedBot == [AnswerLine(label: "", answer: "\(String(localized: "Allow [Notification Actions ce7ef2]")) · Alpha Bot")])

        let allowedEditedUser = Answered.answerLines(ix, Resolution.permissionAllow(selectedSender: "lark:user", editedText: "Edited"))
        #expect(allowedEditedUser == [AnswerLine(label: "", answer: "\(String(localized: "Allowed (edited)")) · Personal Account")])

        let fallbackDefault = Answered.answerLines(ix, Resolution(allow: true))
        #expect(fallbackDefault == [AnswerLine(label: "", answer: "\(String(localized: "Allow [Notification Actions ce7ef2]")) · Alpha Bot")])

        let deniedWithReason = Answered.answerLines(ix, Resolution.permissionDeny(message: "Wait for review"))
        #expect(deniedWithReason == [AnswerLine(label: "", answer: String(localized: "Denied: \("Wait for review")"))])
    }

    @Test func localizedErrorMappingReplacesRawServerValidationErrors() {
        let invalidSender = APIError(status: 400, message: "selected_sender is invalid or unavailable for this card")
        let senderText = OutboundSenderError.localizedMessage(for: invalidSender)
        #expect(senderText == String(localized: "That sender is no longer available. Choose an available sender and try again."))
        #expect(invalidSender.businessMessage == senderText)
        #expect(IntentFailure.sentence(for: invalidSender) == senderText)
        #expect(OutboundSenderError.isSenderInvalidationError(invalidSender))

        let invalidEdit = APIError(status: 400, message: "edited_text requires an editable permission card and a plain allow")
        let editText = OutboundSenderError.localizedMessage(for: invalidEdit)
        #expect(editText == String(localized: "The edited message couldn't be accepted. Check the text and try allowing again."))
        #expect(invalidEdit.businessMessage == editText)

        let botNotInChat = APIError(status: 400, message: "bot not in chat", fields: ["code": "inbox_bot_not_in_chat"])
        #expect(OutboundSenderError.isSenderInvalidationError(botNotInChat))
        #expect(OutboundSenderError.localizedMessage(for: botNotInChat) == String(localized: "The bot isn't in this chat, so it can't send here. Choose another available sender."))
    }
}
