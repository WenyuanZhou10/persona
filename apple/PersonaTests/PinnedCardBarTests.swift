import PersonaWire
import XCTest
@testable import Persona

/// Which card the pinned bar draws, and what it says folded (#23000).
@MainActor
final class PinnedCardBarTests: XCTestCase {
    private func card(_ id: String, _ at: String, pin: ExtensionAssistantViewPin? = nil) -> ExtensionAssistantView {
        ExtensionAssistantView(id: id, conversation: "main", version: 1,
            view: ExtensionView(title: "While you were away", fallback: "While you were away\nUpdated 18:38\n\nIn progress: 2"),
            createdAt: at, updatedAt: at, pin: pin)
    }

    func testTheNewestPinnedCardIsTheOneTheBarDraws() {
        let views = ["a": card("a", "2026-12-04T10:00:00Z", pin: .top), "b": card("b", "2026-12-04T11:00:00Z", pin: .top),
                     "c": card("c", "2026-12-04T12:00:00Z"), "d": card("d", "2026-12-04T13:00:00Z", pin: .unknown("side"))]
        XCTAssertEqual(pinnedAssistantView(views)?.id, "b")
        XCTAssertNil(pinnedAssistantView(["c": views["c"]!, "d": views["d"]!]), "a pin this app does not know is no pin")
    }

    func testFoldedItSaysTheRestOfTheCardsFallbackOnOneLine() {
        XCTAssertEqual(pinnedCardSummary(card("a", "2026-12-04T10:00:00Z", pin: .top)), "Updated 18:38 · In progress: 2")
    }

    func testOpenTheBarSaysTheStatusTheCardLeavesOut() {
        XCTAssertEqual(pinnedCardStatus(card("a", "2026-12-04T10:00:00Z", pin: .top)), "Updated 18:38")
        let status = ExtensionSection(key: "status", items: [])
        let working = ExtensionSection(key: "working", title: "In progress", items: [])
        let view = ExtensionView(title: "While you were away", sections: [status, working])
        XCTAssertEqual(withoutLeadingStatus(view).sections.map(\.key), ["working"])
        let later = ExtensionView(title: "While you were away", sections: [working, status])
        XCTAssertEqual(withoutLeadingStatus(later).sections.map(\.key), ["working", "status"], "only a leading status section is the bar's")
    }
}
