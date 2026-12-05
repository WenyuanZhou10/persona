package persona.feature.agents

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasScrollToKeyAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.performScrollToKey
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.nio.ByteBuffer
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.TODO_IMAGES_FEATURE
import persona.core.contracts.Todo
import persona.core.contracts.TodoCausalTraceEvent
import persona.core.contracts.TodoCausalTraceResponse
import persona.core.contracts.TodoDue
import persona.core.contracts.TodoImage
import persona.core.contracts.TodoImageUpload
import persona.core.contracts.TodoImagesNotSavedException
import persona.core.designsystem.PersonaTheme
import persona.core.domain.tasks.TodoCausalTraceSource
import persona.core.domain.tasks.TodoImagesSource

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp")
class TodoDetailExtrasUiTest {
    @get:Rule val rule = createComposeRule()

    private fun validPng(): ByteArray {
        val out = ByteArray(64)
        byteArrayOf(0x89.toByte(), 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A).copyInto(out, 0)
        out[12] = 'I'.code.toByte()
        out[13] = 'H'.code.toByte()
        out[14] = 'D'.code.toByte()
        out[15] = 'R'.code.toByte()
        ByteBuffer.wrap(out, 16, 4).putInt(4)
        ByteBuffer.wrap(out, 20, 4).putInt(4)
        return out
    }

    @Test
    fun todoDetailRendersImagesGraphAndLazyCausalTraceWithInteractions() {
        val png = validPng()
        val imageCalls = mutableListOf<String>()
        var failFirstImage = true
        val imagesSource = object : TodoImagesSource {
            override val todoImagesSupported: Boolean = true
            override suspend fun todoImageBytes(todoId: String, imageId: String, manager: String?): ByteArray {
                imageCalls += "$todoId:$imageId:$manager"
                if (imageId == "img-2" && failFirstImage) error("network blip")
                return png
            }

            override suspend fun createTodoWithImages(
                title: String,
                notes: String,
                due: TodoDue?,
                images: List<TodoImageUpload>,
                operationId: String?,
            ): Todo = error("unused")
        }

        val traceCalls = mutableListOf<String>()
        val traceSource = object : TodoCausalTraceSource {
            override suspend fun causalTrace(todoId: String, manager: String?): TodoCausalTraceResponse {
                traceCalls += "$todoId:$manager"
                return TodoCausalTraceResponse(
                    todoId = todoId,
                    title = "Detail UI",
                    count = 3,
                    events = listOf(
                        TodoCausalTraceEvent(
                            id = "lifecycle:created",
                            at = "2026-12-03T10:00:00Z",
                            category = "lifecycle",
                            kind = "created",
                            summary = "To-do created",
                        ),
                        TodoCausalTraceEvent(
                            id = "pr:unsafe",
                            at = "2026-12-03T10:30:00Z",
                            category = "pr",
                            kind = "pr_observed",
                            summary = "Unsafe link filtered",
                            ref = "#bad",
                            url = "https://user:pass@evil.example/pull/1",
                        ),
                        TodoCausalTraceEvent(
                            id = "pr:safe",
                            at = "2026-12-03T11:00:00Z",
                            category = "pr",
                            kind = "pr_merged",
                            summary = "PR merged: Android B2",
                            ref = "#21799",
                            url = "https://github.com/nwverse/persona/pull/21799",
                        ),
                    ),
                )
            }
        }

        val root = Todo(id = "req-1", title = "Wave 1 Parent", manager = "mgr-work")
        val donePiece = Todo(
            id = "p-1",
            title = "Core contracts",
            partOf = "req-1",
            doneAt = "2026-12-03T09:00:00Z",
            doneBy = "user",
            manager = "mgr-work",
        )
        val currentPiece = Todo(
            id = "p-2",
            title = "Detail extras UI",
            partOf = "req-1",
            after = listOf("p-1"),
            manager = "mgr-work",
            images = listOf(
                TodoImage("img-1", MIME_PNG, 4, 4, "/api/v1/todos/p-2/images/img-1", name = "mock.png"),
                TodoImage("img-2", MIME_PNG, 4, 4, "/api/v1/todos/p-2/images/img-2", name = "spec.png"),
            ),
        )
        val queuedPiece = Todo(
            id = "p-3",
            title = "Final QA verification",
            partOf = "req-1",
            after = listOf("p-2"),
            manager = "mgr-work",
        )

        var openedTodoId: String? = null
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                TodoDetailScreen(
                    todoId = "p-2",
                    todos = listOf(root, donePiece, currentPiece, queuedPiece),
                    machines = emptyList(),
                    sessions = emptyList(),
                    tasks = null,
                    onBack = {},
                    onOpenSession = {},
                    onHandOff = {},
                    onOpenTodo = { openedTodoId = it },
                    imagesSource = imagesSource,
                    causalTraceSource = traceSource,
                )
            }
        }
        rule.waitForIdle()

        // 1. Persisted images loaded with X-Persona-Manager scope; img-2 failed and shows Retry button.
        rule.onNodeWithTag("todo-images-section").assertIsDisplayed()
        assertTrue(imageCalls.contains("p-2:img-1:mgr-work"))
        assertTrue(imageCalls.contains("p-2:img-2:mgr-work"))
        rule.onNodeWithTag("todo-image-retry-img-2").assertIsDisplayed()
        failFirstImage = false
        rule.onNodeWithTag("todo-image-retry-img-2").performClick()
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodes(hasTestTag("todo-image-retry-img-2")).fetchSemanticsNodes().size)
        // The retry button leaves as soon as the read is queued; the picture decodes on Dispatchers.IO, outside the
        // compose clock. Opening the viewer before it is Ready leaves it with one picture and no "n / m" counter.
        rule.waitUntil(20_000) {
            rule.onAllNodesWithContentDescription("Open spec.png").fetchSemanticsNodes().isNotEmpty()
        }

        // Tapping a ready thumbnail opens full-screen ImageViewer; closing returns to detail.
        rule.onNodeWithTag("todo-image-thumb-img-1").performClick()
        rule.waitForIdle()
        // The full-screen viewer's pager indicator is composed after the image dialog opens; under the loaded
        // lint0 module run (1100+ Robolectric tests in one JVM, ~25 min) the first frame can be starved well past
        // the isolated-run budget, so use the repository's heavy-module wait bound (issue #22164 follow-up to #22171).
        rule.waitUntil(20_000) {
            runCatching { rule.onNodeWithText("1 / 2").assertIsDisplayed() }.isSuccess
        }
        rule.onNodeWithText("1 / 2").assertIsDisplayed()
        rule.onNodeWithContentDescription("Close").performClick()
        rule.waitForIdle()

        // 2. Request graph shows root + pieces (with horizontal scrolling) and clicking another node navigates to it.
        rule.onNodeWithTag("todo-request-graph-section").performScrollTo().assertIsDisplayed()
        rule.onNodeWithTag("todo-graph-node-p-2").performScrollTo().assertIsDisplayed()
        rule.onNodeWithTag("todo-graph-root").performScrollTo().assertIsDisplayed()
        rule.onNodeWithTag("todo-graph-node-p-3").performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals("p-3", openedTodoId)

        // 3. Causal trace starts collapsed with zero requests, loads lazily on expand, filters unsafe links.
        assertTrue(traceCalls.isEmpty())
        rule.onNode(hasScrollToKeyAction()).performScrollToKey("todo-causal-trace")
        rule.onNodeWithTag("todo-causal-trace-toggle").performClick()
        rule.waitForIdle()
        assertEquals(listOf("p-2:mgr-work"), traceCalls)
        rule.onNodeWithText("To-do created").assertIsDisplayed()
        rule.onNodeWithText("PR merged: Android B2").performScrollTo().assertIsDisplayed()
        assertEquals(0, rule.onAllNodes(hasTestTag("todo-causal-trace-link-pr:unsafe")).fetchSemanticsNodes().size)
        rule.onNodeWithTag("todo-causal-trace-link-pr:safe").performScrollTo().assertIsDisplayed()

        // Tapping an event expands its detail block; Refresh re-fetches.
        rule.onNodeWithTag("todo-causal-trace-event-lifecycle:created").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("todo-causal-trace-details-lifecycle:created", useUnmergedTree = true).performScrollTo().assertIsDisplayed()
        rule.onNodeWithText("Event: created", substring = true).performScrollTo().assertIsDisplayed()

        rule.onNodeWithTag("todo-causal-trace-refresh").performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals(2, traceCalls.size)
    }

    @Test
    fun causalTraceGracefullyDegradesOnOlderHub404() {
        val traceSource = object : TodoCausalTraceSource {
            override suspend fun causalTrace(todoId: String, manager: String?): TodoCausalTraceResponse? = null
        }
        val todo = Todo(id = "t-old", title = "Older hub task")
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                TodoDetailScreen(
                    todoId = "t-old",
                    todos = listOf(todo),
                    machines = emptyList(),
                    sessions = emptyList(),
                    tasks = null,
                    onBack = {},
                    onOpenSession = {},
                    onHandOff = {},
                    causalTraceSource = traceSource,
                )
            }
        }
        rule.waitForIdle()
        rule.onNode(hasScrollToKeyAction()).performScrollToKey("todo-causal-trace")
        rule.onNodeWithTag("todo-causal-trace-toggle").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("todo-causal-trace-unavailable").assertIsDisplayed()
    }

    @Test
    fun newTodoSheetConfirmsStagedImageRemovalAndRetainsDraftOnUploadFailure() {
        val png = validPng()
        val imagesState = NewTodoImagesState(idFactory = { "staged-1" })
        imagesState.addStaged(TodoImagePrepResult.Ready(png, MIME_PNG, 4, 4, "wireframe.png"))

        var submittedCount = 0
        var failSubmit = true
        var dismissed = false
        val source = object : TodoImagesSource {
            override val todoImageFeatures = MutableStateFlow(setOf(TODO_IMAGES_FEATURE))
            override val todoImagesSupported: Boolean = true
            override suspend fun todoImageBytes(todoId: String, imageId: String, manager: String?) = png
            override suspend fun createTodoWithImages(
                title: String,
                notes: String,
                due: TodoDue?,
                images: List<TodoImageUpload>,
                operationId: String?,
            ): Todo {
                submittedCount++
                if (failSubmit) throw TodoImagesNotSavedException(cleanupFailed = false, message = "not saved")
                return Todo(id = "created-1", title = title)
            }
        }

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                NewTodoSheet(
                    tasks = null,
                    onDismiss = { dismissed = true },
                    onError = {},
                    imagesSource = source,
                    imagesState = imagesState,
                    onPickImagesOverride = {
                        imagesState.addStaged(TodoImagePrepResult.Ready(png, MIME_PNG, 4, 4, "extra.png"))
                    },
                )
            }
        }
        rule.waitForIdle()

        // Staged thumbnail visible; clicking remove opens confirmation dialog and shows removal feedback.
        rule.onNodeWithTag("new-todo-staged-thumb-staged-1").assertIsDisplayed()
        rule.onNodeWithTag("new-todo-staged-remove-staged-1").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Remove image?").assertIsDisplayed()
        rule.onNodeWithText("Remove").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("new-todo-image-status").assertIsDisplayed()
        assertTrue(imagesState.staged.isEmpty())

        // Add another image via picker trigger, type title, fail submit -> draft survives with clear error.
        rule.onNodeWithTag("new-todo-add-images").performClick()
        rule.waitForIdle()
        assertEquals(1, imagesState.staged.size)

        rule.onAllNodes(hasSetTextAction() and hasAnyAncestor(isDialog())).onFirst().performTextInput("Design review")
        rule.onNodeWithTag("new-todo-create").performClick()
        rule.waitForIdle()
        // The submit runs in a coroutine through the fake source; on a loaded lint0 JVM
        // (1100+ Robolectric tests, 35+ min) waitForIdle can return before the source's
        // suspend createTodoWithImages increments the counter. Bound the effect instead of
        // asserting the bare count immediately (r91/r94 full chains failed at this line).
        rule.waitUntil(20_000) { submittedCount == 1 }
        assertEquals(1, submittedCount)
        assertTrue(!dismissed)
        rule.onNodeWithTag("new-todo-image-error").assertIsDisplayed()

        // Retry succeeds and dismisses sheet.
        failSubmit = false
        rule.onNodeWithTag("new-todo-create").performClick()
        rule.waitForIdle()
        rule.waitUntil(20_000) { submittedCount == 2 }
        assertEquals(2, submittedCount)
        assertTrue(dismissed)
    }
}
