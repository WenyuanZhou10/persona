package persona.feature.chat

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Interaction
import persona.core.contracts.Resolution
import persona.core.contracts.SenderOption
import persona.core.contracts.Session
import persona.core.domain.answer.AnswerDraft
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class PermissionSenderAndReceiptTest {
    private val res get() = ApplicationProvider.getApplicationContext<Context>().resources

    private val botOption = SenderOption(key = "bot:1", label = "Assistant Bot", connector = "larkcli", identity = "bot")
    private val userOption = SenderOption(key = "user:1", label = "Personal Account", connector = "lark", identity = "user")
    private val senderPermission = Interaction(
        id = "ix-sender",
        machineId = "m1",
        sessionId = "s1",
        kind = "permission",
        toolName = "lark_send",
        summary = "Send message to Group A",
        senderOptions = listOf(botOption, userOption),
        defaultSender = "bot:1",
        editableText = "Original message",
    )

    @Config(qualifiers = "en")
    @Test
    fun answeredTextAndReceiptEchoSelectedSenderEditedStateAndDenyReasonInEnglish() {
        assertEquals(
            "Allowed · Personal Account",
            AnsweredText.summary(res, senderPermission, Resolution(allow = true, selectedSender = "user:1")),
        )
        assertEquals(
            "Allowed (edited) · Assistant Bot",
            AnsweredText.summary(res, senderPermission, Resolution(allow = true, selectedSender = "bot:1", editedText = "Edited body")),
        )
        assertEquals(
            "Denied: wrong chat",
            AnsweredText.summary(res, senderPermission, Resolution(allow = false, message = "wrong chat")),
        )
        val receipt = AnswerReceipt(
            senderPermission,
            Resolution(allow = true, selectedSender = "user:1", editedText = "Edited body"),
        ).text(res)!!
        assertTrue(receipt.contains("Allowed (edited)"))
        assertTrue(receipt.contains("Personal Account"))
    }

    @Config(qualifiers = "zh")
    @Test
    fun answeredTextAndFriendly400RefusalLocalizeInChinese() {
        assertEquals(
            "已允许（已编辑） · Personal Account",
            AnsweredText.summary(res, senderPermission, Resolution(allow = true, selectedSender = "user:1", editedText = "修改后")),
        )
        val sender400 = classifyInteractionFailure(
            HubFailure(HubError.Server, "selected_sender is invalid or unavailable for this card", status = 400),
        )
        assertEquals(InteractionSubmission.Refused, sender400.submission)
        val senderNotice = sender400.notice(res, senderPermission)
        assertFalse("Must never leak raw English hub error", senderNotice.contains("selected_sender"))
        assertTrue(senderNotice.contains("发送身份"))

        val edited400 = classifyInteractionFailure(
            HubFailure(HubError.Server, "edited_text requires an editable permission card and a plain allow", status = 400),
        )
        assertEquals(InteractionSubmission.Refused, edited400.submission)
        val editedNotice = edited400.notice(res, senderPermission)
        assertFalse("Must never leak raw English hub error", editedNotice.contains("edited_text"))
        assertTrue(editedNotice.contains("正文"))
    }

    @Config(qualifiers = "en")
    @Test
    fun trayApprovalRejectsSenderOptionPermissionCard() {
        val liveSession = Session(machineId = "m1", sessionId = "s1", status = "blocked")
        assertNull("Sender-option cards must never allow blind 1-tap tray approval", trayApproval(senderPermission, liveSession))
    }

    @Test
    fun requestDraftJournalRoundTripsSelectedSenderAndEditedText() {
        val store = mutableMapOf<String, String>()
        val journal = RequestDraftJournal(read = store::get, write = { k, v -> if (v == null) store.remove(k) else store[k] = v })
        val saved = AnswerDraft(message = "", selectedSender = "user:1", editedText = "Revised copy")
        journal.save("hub/gen", senderPermission, saved)
        val loaded = journal.load("hub/gen", senderPermission)
        assertEquals("user:1", loaded.selectedSender)
        assertEquals("Revised copy", loaded.editedText)
    }
}
