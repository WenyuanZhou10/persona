package persona.platform.notify

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.FleetItem
import persona.core.contracts.FleetState
import persona.core.contracts.Interaction
import persona.core.contracts.SenderOption
import persona.core.contracts.api.ConnectionState

class SenderPermissionQuickAllowGuardTest {
    private val senderPermission = Interaction(
        id = "ix-sender-1",
        machineId = "m1",
        sessionId = "s1",
        kind = "permission",
        toolName = "lark_send",
        senderOptions = listOf(
            SenderOption(key = "bot:1", label = "Bot", connector = "larkcli", identity = "bot", disabled = false),
            SenderOption(key = "user:1", label = "Me", connector = "lark", identity = "user", disabled = false),
        ),
        defaultSender = "bot:1",
    )

    @Test
    fun notificationPolicyBlocksQuickAllowForSenderOptionPermission() {
        val actions = NotificationPolicy.actions(senderPermission)
        assertEquals(listOf("deny"), actions.map { it.key })
        assertNull(NotificationPolicy.resolution(senderPermission, "allow", null))
        assertEquals(false, NotificationPolicy.resolution(senderPermission, "deny", null)?.allow)
    }

    @Test
    fun ongoingStatusOmitsQuickAllowForSenderOptionPermission() {
        val fleet = FleetState(
            phase = "needsYou",
            needsYou = 1,
            items = listOf(
                FleetItem(
                    id = "m1/s1",
                    title = "Session",
                    kind = "permission",
                    interaction = senderPermission.id,
                ),
            ),
        )
        val status = OngoingStatus.from(
            state = ConnectionState.Online,
            fleet = fleet,
            pending = listOf(senderPermission),
        )
        val keys = status.action?.buttons?.mapNotNull { it.key }.orEmpty()
        assertEquals(listOf("deny"), keys)
        assertTrue("allow" !in keys)
    }
}
