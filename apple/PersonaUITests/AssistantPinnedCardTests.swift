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
        let conversation = conversationLines()
        toggle.tap()
        let panel = app.descendants(matching: .any)["pinned-card-panel"]
        XCTAssertTrue(app.otherElements["assistant-view-card"].waitForExistence(timeout: 10), "the bar did not open to the card")
        XCTAssertTrue(panel.exists)
        XCTAssertEqual(panel.staticTexts.matching(NSPredicate(format: "label == %@", title)).count, 0, "the open card repeats the bar's title")
        let window = app.windows.firstMatch.frame
        XCTAssertLessThanOrEqual(panel.frame.height, window.height * 0.62, "the open card takes more than about 60% of the page")
        assertOverTheConversation(panel, conversation, "open (top)")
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

    /// A card longer than its share of the page (the mock's long card): open, it scrolls inside, over the conversation,
    /// its lower edge plain while more of it is below, and its last line can be scrolled into it.
    @MainActor func testALongPinnedCardScrollsInsideUnderAPlainEdge() async throws {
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

        XCTAssertTrue(app.otherElements["assistant-view-card"].waitForExistence(timeout: 30), "the live card was not shown")
        try await waitForSocket(at: hub)
        try await post("mock/views/pin-long", at: hub)
        let toggle = app.buttons["pinned-card-toggle"]
        XCTAssertTrue(toggle.waitForExistence(timeout: 10), "the pinned card's bar did not appear")
        let conversation = conversationLines()
        toggle.tap()
        let panel = app.descendants(matching: .any)["pinned-card-panel"]
        XCTAssertTrue(panel.waitForExistence(timeout: 10), "the bar did not open")
        let window = app.windows.firstMatch.frame
        XCTAssertLessThanOrEqual(settled(panel).height, window.height * 0.62, "the open card takes more than about 60% of the page")
        XCTAssertTrue(moreBelow(panel), "the long card fits: nothing here scrolls")
        assertOverTheConversation(panel, conversation, "long, open (top)")
        shot("long, open (top)", look)

        for _ in 0..<6 where moreBelow(panel) { panel.swipeUp() }
        XCTAssertFalse(moreBelow(panel), "the long card's last line cannot be scrolled into the panel")
    }

    /// The conversation's lines on screen, outside the pinned card's bar: taken folded, so the open card's check knows
    /// what lies under it even when the open card takes the conversation out of the accessibility tree.
    @MainActor private func conversationLines() -> [(label: String, frame: CGRect)] {
        guard let root = try? app.windows.firstMatch.snapshot() else { return [] }
        var lines: [(label: String, frame: CGRect)] = []
        func walk(_ e: XCUIElementSnapshot) {
            if e.identifier == "pinned-card-bar" { return }
            if e.elementType == .staticText, !e.label.isEmpty, e.frame.width > 1, e.frame.height > 1 { lines.append((e.label, e.frame)) }
            e.children.forEach(walk)
        }
        walk(root)
        return lines
    }

    /// The panel's frame once it stops moving (it opens with an animation).
    @MainActor private func settled(_ panel: XCUIElement) -> CGRect {
        var frame = panel.frame
        for _ in 0..<20 {
            Thread.sleep(forTimeInterval: 0.1)
            let now = panel.frame
            if now == frame { break }
            frame = now
        }
        return frame
    }

    /// Whether a line of the open card is past the panel's lower edge: more of it to scroll to.
    @MainActor private func moreBelow(_ panel: XCUIElement) -> Bool {
        let edge = panel.frame.maxY
        return panel.staticTexts.allElementsBoundByIndex.contains { $0.frame.maxY > edge + 1 }
    }

    /// The open card is over the conversation (the owner's look at the shots, 12-05): inside the panel's frame no line of
    /// the conversation under it answers a hit test (an accessibility hit test, VoiceOver's touch exploration), while the
    /// card's own lines do, so the check tells the two apart; and while more of the card is below, the panel's last
    /// points are its plain surface, so no row is cut against the conversation under its edge
    /// (`edgeFade(.vertical, clear:)`). `conversation`: `conversationLines()`, taken folded.
    @MainActor private func assertOverTheConversation(_ panel: XCUIElement, _ conversation: [(label: String, frame: CGRect)], _ step: String) {
        let frame = settled(panel)
        let under = conversation.filter { frame.contains(CGPoint(x: $0.frame.midX, y: $0.frame.midY)) }
        let drawnOver = under.filter { line in
            app.staticTexts.matching(NSPredicate(format: "label == %@", line.label)).allElementsBoundByIndex.contains {
                abs($0.frame.midX - line.frame.midX) < 2 && abs($0.frame.midY - line.frame.midY) < 2 && $0.isHittable
            }
        }.map(\.label)
        let own = panel.staticTexts.allElementsBoundByIndex.filter { frame.contains(CGPoint(x: $0.frame.midX, y: $0.frame.midY)) }
        let ownHit = own.filter(\.isHittable).count
        print("PINNED-OVER \(step): under \(under.map(\.label)) drawn over \(drawnOver); the card's own lines \(ownHit) of \(own.count) hit")
        XCTAssertFalse(under.isEmpty, "no line of the conversation is under the open card (\(step)): nothing to check")
        XCTAssertEqual(drawnOver, [], "lines of the conversation answer a hit test inside the open card (\(step))")
        XCTAssertGreaterThan(ownHit, 0, "none of the open card's own lines answers a hit test (\(step)): the check tells nothing apart")
        guard moreBelow(panel) else { return }
        let shot = app.windows.firstMatch.screenshot()
        guard let image = shot.image.cgImage else { return XCTFail("no screenshot (\(step))") }
        let window = app.windows.firstMatch.frame
        let scale = CGFloat(image.width) / window.width
        // the panel's last points, above the bar's hairline under it
        let edge = CGRect(x: frame.minX - window.minX, y: frame.maxY - window.minY - 10, width: frame.width, height: 9)
        let spread = Self.spread(image, CGRect(x: edge.minX * scale, y: edge.minY * scale, width: edge.width * scale, height: edge.height * scale))
        print("PINNED-EDGE \(step): \(String(format: "%.3f", spread))")
        XCTAssertLessThan(spread, 0.08, "a row of the open card is cut by its lower edge, against the conversation under it (\(step))")
    }

    /// Lightest minus darkest luminance in `rect` (pixels).
    private static func spread(_ image: CGImage, _ rect: CGRect) -> Double {
        let bounds = rect.integral.intersection(CGRect(x: 0, y: 0, width: image.width, height: image.height))
        guard let crop = image.cropping(to: bounds) else { return 0 }
        let w = crop.width, h = crop.height
        var pixels = [UInt8](repeating: 0, count: w * h * 4)
        guard let ctx = CGContext(data: &pixels, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4,
                                  space: CGColorSpaceCreateDeviceRGB(),
                                  bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return 0 }
        ctx.draw(crop, in: CGRect(x: 0, y: 0, width: w, height: h))
        var lo = 1.0, hi = 0.0
        for i in stride(from: 0, to: pixels.count, by: 4) {
            let l = (0.299 * Double(pixels[i]) + 0.587 * Double(pixels[i + 1]) + 0.114 * Double(pixels[i + 2])) / 255
            lo = min(lo, l)
            hi = max(hi, l)
        }
        return hi - lo
    }
}
