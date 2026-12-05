package persona.core.contracts

import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SenderOptionsAndFallbackWireTest {
    @Test
    fun interactionDecodesSenderOptionsDefaultSenderAndEditableText() {
        val raw = """
            {
              "id": "ix-1",
              "machine_id": "m1",
              "session_id": "s1",
              "kind": "permission",
              "tool_name": "lark_send",
              "editable_text": "Original draft text",
              "default_sender": "bot:main",
              "sender_options": [
                {
                  "key": "bot:main",
                  "label": "Assistant Bot",
                  "detail": "Group bot",
                  "connector": "larkcli",
                  "identity": "bot",
                  "chat_scope": "group",
                  "disabled": false
                },
                {
                  "key": "user:self",
                  "label": "Personal Account",
                  "detail": "Sends as you",
                  "connector": "lark",
                  "identity": "user",
                  "chat_scope": "owner_dm",
                  "disabled": true,
                  "unavailable_reason": "Signed out on hub",
                  "hint": "This will send as you."
                }
              ]
            }
        """.trimIndent()
        val ix = JsonCodec.decodeFromString<Interaction>(raw)
        assertEquals("Original draft text", ix.editableText)
        assertEquals("bot:main", ix.defaultSender)
        val options = ix.senderOptions!!
        assertEquals(2, options.size)
        assertEquals("bot:main", options[0].key)
        assertEquals("Assistant Bot", options[0].label)
        assertEquals("larkcli", options[0].connector)
        assertEquals("bot", options[0].identity)
        assertEquals("group", options[0].chatScope)
        assertFalse(options[0].disabled)
        assertTrue(options[0].available)
        assertTrue(options[0].isBotIdentity)
        assertFalse(options[0].isUserIdentity)

        assertEquals("user:self", options[1].key)
        assertTrue(options[1].disabled)
        assertFalse(options[1].available)
        assertTrue(options[1].isUserIdentity)
        assertEquals("Signed out on hub", options[1].unavailableReason)
        assertEquals("This will send as you.", options[1].hint)
    }

    @Test
    fun resolutionEncodesSelectedSenderAndEditedTextOnlyWhenPresent() {
        val allow = Resolution(allow = true, selectedSender = "user:self", editedText = "Updated text")
        val allowJson = JsonCodec.parseToJsonElement(JsonCodec.encodeToString(allow)).jsonObject
        assertEquals("user:self", allowJson["selected_sender"]?.jsonPrimitive?.content)
        assertEquals("Updated text", allowJson["edited_text"]?.jsonPrimitive?.content)

        val deny = Resolution(allow = false, message = "Not now")
        val denyJson = JsonCodec.parseToJsonElement(JsonCodec.encodeToString(deny)).jsonObject
        assertNull(denyJson["selected_sender"])
        assertNull(denyJson["edited_text"])
        assertEquals("Not now", denyJson["message"]?.jsonPrimitive?.content)
    }

    @Test
    fun itemsResponseAndItemsEventDecodeFallbackFlag() {
        val fallbackPage = JsonCodec.decodeFromString<ItemsResponse>("""{"items":[],"has_more":true,"fallback":true}""")
        assertTrue(fallbackPage.fallback)
        assertTrue(fallbackPage.hasMore)

        val normalPage = JsonCodec.decodeFromString<ItemsResponse>("""{"items":[],"has_more":false}""")
        assertFalse(normalPage.fallback)

        val fallbackEvent = ServerEvent.decode("""{"type":"items","machine_id":"m1","session_id":"s1","items":[],"backlog":true,"fallback":true}""") as ItemsEvent
        assertTrue(fallbackEvent.fallback)
        assertTrue(fallbackEvent.backlog)

        val normalEvent = ServerEvent.decode("""{"type":"items","machine_id":"m1","session_id":"s1","items":[]}""") as ItemsEvent
        assertFalse(normalEvent.fallback)
    }

    @Test
    fun outboundSendersResponseAndMessagingOutboundRequestRoundTrip() {
        val raw = """{"options":[{"key":"bot:1","label":"Bot","connector":"larkcli","identity":"bot","disabled":false}],"default_sender":"bot:1"}"""
        val parsed = JsonCodec.decodeFromString<OutboundSendersResponse>(raw)
        assertEquals("bot:1", parsed.defaultSender)
        assertEquals(1, parsed.options.size)

        val req = MessagingOutboundRequest(
            selectedSender = "bot:1",
            text = "Hello",
            clientId = "cid-1",
            replyTo = "msg-9",
            thread = true,
            mentions = listOf(OutboundMention(ref = "u1", name = "Alice")),
        )
        val encoded = JsonCodec.parseToJsonElement(JsonCodec.encodeToString(req)).jsonObject
        assertEquals("bot:1", encoded["selected_sender"]?.jsonPrimitive?.content)
        assertEquals("cid-1", encoded["client_id"]?.jsonPrimitive?.content)
        assertEquals("msg-9", encoded["reply_to"]?.jsonPrimitive?.content)
    }
}
