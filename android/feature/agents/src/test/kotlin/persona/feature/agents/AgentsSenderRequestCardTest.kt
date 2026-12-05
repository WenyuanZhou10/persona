package persona.feature.agents

import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Interaction
import persona.core.contracts.SenderOption
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerDraft
import java.time.Instant

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1400dp")
class AgentsSenderRequestCardTest {
    @get:Rule val rule = createComposeRule()
    private val now = Instant.parse("2026-11-20T08:00:00Z")
    private val senderCard = Interaction(
        id = "ix_sender_card",
        machineId = "m1",
        sessionId = "s1",
        sessionTitle = "Team Update",
        kind = "permission",
        toolName = "send_message",
        alwaysLabel = "this chat",
        senderOptions = listOf(
            SenderOption(key = "bot:a", label = "Assistant Bot", identity = "bot"),
            SenderOption(key = "user:me", label = "Personal Account", identity = "user"),
        ),
        defaultSender = "bot:a",
    )

    @Test fun requestCardBlocksQuickAllowAndAlwaysForSenderOptions() {
        val answers = mutableListOf<Pair<AnswerAction, AnswerDraft>>()
        var opened = 0
        rule.setContent {
            PersonaTheme(style = AppStyle.Board, darkTheme = false, reduceMotion = true) {
                RequestCard(
                    request = senderCard,
                    machine = "Workstation",
                    metadata = AgentsMetadata(),
                    now = now,
                    online = true,
                    delivery = null,
                    onOpen = { opened++ },
                    onAnswer = { _, action, draft, _ -> answers += action to draft },
                )
            }
        }
        rule.onAllNodesWithText("Allow").assertCountEquals(0)
        rule.onAllNodesWithText("Always allow").assertCountEquals(0)
        rule.onNodeWithText("View request").performClick()
        assertEquals(1, opened)
        assertTrue(answers.isEmpty())
    }

    @Test fun glassNeedsYouCardBlocksQuickAllowForSenderOptions() {
        val answers = mutableListOf<Pair<AnswerAction, AnswerDraft>>()
        var opened = 0
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                GlassNeedsYouCardRow(
                    request = senderCard,
                    machine = "Workstation",
                    now = now,
                    online = true,
                    delivery = null,
                    showsPlace = true,
                    onOpen = { opened++ },
                    onAnswer = { _, action, draft, _ -> answers += action to draft },
                )
            }
        }
        rule.onAllNodesWithText("Allow").assertCountEquals(0)
        rule.onAllNodesWithText("Always allow").assertCountEquals(0)
        rule.onNodeWithText("View request").performClick()
        assertEquals(1, opened)
        assertTrue(answers.isEmpty())
    }
}
