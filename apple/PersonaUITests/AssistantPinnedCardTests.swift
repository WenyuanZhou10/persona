import XCTest

/// A live card pinned to the top of its conversation (#23000): the local mock serves the shared progress card, then
/// pins it; the real app moves it from the transcript into the bar under the top bar, folded, and opens it over the
/// conversation without the title the bar says, scrolling to its end inside; a tap outside or the chevron folds it.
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

        // Open: the card itself under the bar, without the title the bar already says, at most about 60% of the page.
        let title = toggle.label
        toggle.tap()
        let panel = app.descendants(matching: .any)["pinned-card-panel"]
        XCTAssertTrue(app.otherElements["assistant-view-card"].waitForExistence(timeout: 10), "the bar did not open to the card")
        XCTAssertTrue(panel.exists)
        XCTAssertEqual(panel.staticTexts.matching(NSPredicate(format: "label == %@", title)).count, 0, "the open card repeats the bar's title")
        let window = app.windows.firstMatch.frame
        XCTAssertLessThanOrEqual(panel.frame.height, window.height * 0.62, "the open card takes more than about 60% of the page")
        shot("open (top)", scheme)

        // Its own scroll reaches the card's end: the last line sits inside the panel.
        for _ in 0..<4 { panel.swipeUp() }
        let lines = panel.staticTexts.allElementsBoundByIndex
        let last = try XCTUnwrap(lines.max { $0.frame.maxY < $1.frame.maxY }, "the open card has no lines")
        XCTAssertLessThanOrEqual(last.frame.maxY, panel.frame.maxY + 1, "the card's last line (\(last.label)) cannot be scrolled into the panel")
        XCTAssertGreaterThanOrEqual(last.frame.minY, panel.frame.minY - 1, "the card's last line (\(last.label)) is above the panel")
        shot("open (bottom)", scheme)

        // A tap outside folds it, and so does the chevron.
        app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: window.midX, dy: min(panel.frame.maxY + 60, window.maxY - 120))).tap()
        let folded = expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: panel)
        await fulfillment(of: [folded], timeout: 5)
        toggle.tap()
        XCTAssertTrue(panel.waitForExistence(timeout: 5), "the bar did not open again")
        toggle.tap()
        let gone = expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: panel)
        await fulfillment(of: [gone], timeout: 5)
    }
}
