package com.moontvplus.phone.feature.search

import androidx.compose.material3.MaterialTheme
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import com.moontvplus.phone.core.network.ServerAddress
import com.moontvplus.phone.di.AppGraph
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class SearchScreenTest {
    @get:Rule
    val server = MockWebServer()

    @get:Rule
    val compose = createComposeRule()

    @Test
    fun initialQueryStreamsAResultAndPreservesPlaybackAndBackCallbacks() {
        val requests = mutableListOf<Pair<String, String?>>()
        configureServer(
            stream = {
                MockResponse().setHeader("Content-Type", "text/event-stream").setBody(
                    """
                    data: {"type":"start","totalSources":2}

                    data: {"type":"source_result","results":[{"id":"42","title":"Sample Film","source":"demo","year":"2024"}]}

                    data: {"type":"source_error","source":"broken"}

                    data: {"type":"complete","totalResults":1,"completedSources":2}

                    """.trimIndent(),
                )
            },
            fallback = { MockResponse().setResponseCode(500) },
            record = { synchronized(requests) { requests.add(it) } },
        )
        var playback: Triple<String, String, String>? = null
        var backCount = 0
        showSearch("  sample  ", { backCount++ }) { source, id, title ->
            playback = Triple(source, id, title)
        }

        awaitText("Sample Film")
        compose.onNodeWithText("Sample Film").assertIsDisplayed().performClick()
        compose.onNodeWithContentDescription("返回").performClick()

        compose.runOnIdle {
            assertEquals(Triple("demo", "42", "Sample Film"), playback)
            assertEquals(1, backCount)
        }
        synchronized(requests) {
            assertEquals(
                listOf("/api/search/ws" to "sample"),
                requests.filter { it.first.startsWith("/api/search/") || it.first == "/api/search" },
            )
        }
    }

    @Test
    fun emptyFallbackDisplaysTheStreamFailure() {
        configureServer(
            stream = { MockResponse().setResponseCode(503) },
            fallback = { jsonResponse("""{"results":[]}""") },
        )

        showSearch("missing")
        awaitText("搜索失败（HTTP 503）")
        compose.onNodeWithText("搜索失败（HTTP 503）").assertIsDisplayed()
    }

    @Test
    fun fallbackHttpFailureTakesPrecedenceOverStreamFailure() {
        configureServer(
            stream = { MockResponse().setResponseCode(503) },
            fallback = { MockResponse().setResponseCode(502) },
        )

        showSearch("unavailable")
        awaitText("搜索失败（HTTP 502）")
        compose.onNodeWithText("搜索失败（HTTP 502）").assertIsDisplayed()
    }

    private fun configureServer(
        stream: () -> MockResponse,
        fallback: () -> MockResponse,
        record: (Pair<String, String?>) -> Unit = {},
    ) {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val url = requireNotNull(request.requestUrl)
                record(url.encodedPath to url.queryParameter("q"))
                return when (url.encodedPath) {
                    "/api/search/ws" -> stream()
                    "/api/search" -> fallback()
                    "/api/searchhistory" -> jsonResponse("[]")
                    else -> MockResponse().setResponseCode(404)
                }
            }
        }
    }

    private fun showSearch(
        query: String,
        onBack: () -> Unit = {},
        onPlay: (String, String, String) -> Unit = { _, _, _ -> },
    ) {
        val graph = AppGraph()
        graph.serverProvider.set(ServerAddress(server.url("/")))
        val viewModel = SearchViewModel(graph.searchRepository, graph.imageUrlBuilder, graph.settingsStore)
        compose.setContent {
            MaterialTheme {
                SearchScreen(initialQuery = query, onBack = onBack, onPlay = onPlay, viewModel = viewModel)
            }
        }
    }

    private fun awaitText(text: String) {
        compose.waitUntil(timeoutMillis = 10_000) {
            compose.onAllNodes(hasText(text)).fetchSemanticsNodes().isNotEmpty()
        }
    }

    private fun jsonResponse(body: String): MockResponse =
        MockResponse().setHeader("Content-Type", "application/json").setBody(body)
}
