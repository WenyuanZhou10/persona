import XCTest

/// A live card pinned to the top of its conversation (#23000): the local mock serves the shared progress card, then
/// pins it; the real app moves it from the transcript into the bar under the top bar, folded, and opens it in place.
/// TEST_RUNNER_PERSONA_MOCK_HUB=http://127.0.0.1:<port> xcodebuild test … -only-testing:PersonaUITests/AssistantPinnedCardTests
/// For dark, `xcrun simctl ui <udid> appearance dark` first and `TEST_RUNNER_PERSONA_LOOK=dark`.
final class AssistantPinnedCardTests: XCTestCase {
    @MainActor private var app: XCUIApplication!
    /// The simulator's look (`TEST_RUNNER_PERSONA_LOOK`, set with `simctl ui <udid> appearance` before the run): the app
    /// follows it (`-ui.scheme system`), so it keeps its icon and the system's "You have changed the icon" alert never
    /// comes up over the screenshots.
    private let look = ProcessInfo.processInfo.environment["PERSONA_LOOK"] ?? "light"

    override func setUpWithError() throws { continueAfterFailure = false }

    private func mock() throws -> URL {
        guard let raw = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"],
              let url = URL(string: raw), url.scheme == "http", url.host == "127.0.0.1" else {
            throw XCTSkip("needs the dedicated loopback assistant_views_hub.py fixture")
        }
        return url
    }

    private func post(_ path: String, at hub: URL) async throws {
        var request = URLRequest(url: hub.appendingPathComponent(path))
        request.httpMethod = "POST"
        let (_, response) = try await URLSession.shared.data(for: request)
        XCTAssertEqual((response as? HTTPURLResponse)?.statusCode, 200)
    }

    private func waitForSocket(at hub: URL) async throws {
        for _ in 0..<50 {
            let (data, _) = try await URLSession.shared.data(from: hub.appendingPathComponent("mock/views/status"))
            if let response = try JSONSerialization.jsonObject(with: data) as? [String: Int], (response["connected"] ?? 0) > 0 { return }
            try await Task.sleep(for: .milliseconds(200))
        }
        throw NSError(domain: "AssistantPinnedCardTests", code: 1, userInfo: [NSLocalizedDescriptionKey: "the local app never completed its WebSocket handshake"])
    }

    @MainActor private func shot(_ name: String, _ scheme: String) {
        let attachment = XCTAttachment(screenshot: app.screenshot())
        attachment.name = "pinned card \(name) \(scheme) \(UITestStyle.name)"
        attachment.lifetime = .keepAlways
        add(attachment)
    }

    @MainActor func testAPinnedCardIsAFoldedBarAtTheTopThatOpensInPlace() async throws {
        let scheme = look
        let hub = try mock()
        try await post("mock/views/reset", at: hub)
        app = XCUIApplication()
        let paired = "persona://pair?url=" + hub.absoluteString.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", paired, "-openAssistant", "server/b2e4d6f8-0000-4000-8000-000000000001", "-app.tab", "assistant",
                               "-ui.scheme", "system"]
        app.launchPinned()
        defer { app.terminate() }
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let allow = springboard.buttons.matching(NSPredicate(format: "label IN %@", ["Allow", "允许"])).firstMatch
        if allow.waitForExistence(timeout: 3) { allow.tap() }

        // Before: the card in the transcript, where it was shown, and no bar.
        let card = app.otherElements["assistant-view-card"]
        XCTAssertTrue(card.waitForExistence(timeout: 30), "the live card was not shown")
        XCTAssertFalse(app.otherElements["pinned-card-bar"].exists)
        try await waitForSocket(at: hub)
        shot("before (in the transcript)", scheme)

        // Pinned: one folded bar under the top bar, and the card leaves the transcript.
        try await post("mock/views/pin", at: hub)
        let toggle = app.buttons["pinned-card-toggle"]
        XCTAssertTrue(toggle.waitForExistence(timeout: 10), "the pinned card's bar did not appear")
        XCTAssertEqual(app.otherElements.matching(identifier: "assistant-view-card").count, 0, "the pinned card stayed in the transcript")
        XCTAssertLessThan(toggle.frame.minY, app.windows.firstMatch.frame.height / 3, "the bar is not at the top")
        shot("folded", scheme)

        // Open: the card itself, in place under the bar.
        toggle.tap()
        XCTAssertTrue(app.otherElements["assistant-view-card"].waitForExistence(timeout: 10), "the bar did not open to the card")
        XCTAssertTrue(app.descendants(matching: .any)["pinned-card-panel"].exists)
        shot("open", scheme)
        toggle.tap()
        let gone = expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: app.descendants(matching: .any)["pinned-card-panel"])
        await fulfillment(of: [gone], timeout: 5)
    }
}
