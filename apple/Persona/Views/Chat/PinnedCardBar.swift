import PersonaWire
import SwiftUI

extension EnvironmentValues {
    /// The page draws its conversation's pinned card in a bar under its top bar (#23000): the transcript leaves it out.
    @Entry var pinnedCardBarShown: Bool = false
}

/// The conversation's pinned card: the newest card the hub marks pinned to the top (it keeps at most one).
func pinnedAssistantView(_ views: [String: ExtensionAssistantView]) -> ExtensionAssistantView? {
    views.values.filter { $0.pin == .top }.max { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) }
}

/// What a pinned card says folded, after its title: the rest of its plain-text fallback, on one line.
func pinnedCardSummary(_ v: ExtensionAssistantView) -> String {
    var lines = (v.view.fallback ?? "").split(separator: "\n").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    if lines.first == (v.view.title ?? "").trimmingCharacters(in: .whitespaces) { lines.removeFirst() }
    return lines.joined(separator: " · ")
}

/// A live card pinned to the top of its conversation (#23000, AssistantView.pin "top"): one line under the top bar, the
/// card's title and the rest of its fallback, that opens to the card itself in place. The progress summary ("While you
/// were away", docs/assistant/owner-utterances.md "Progress") is the one the hub pins today. Without a pinned card it
/// takes no room.
struct PinnedCardBar: View {
    var conversation: SessionKey
    /// The page's height: the card open takes at most `Theme.Size.pinnedCardShare` of it, and scrolls past that.
    var page: CGFloat
    @State private var open = false
    @State private var cardHeight: CGFloat = 0
    @Environment(AppModel.self) private var app

    private var scope: AssistantViewScope { AssistantViewScope(group: conversation.group, conversation: conversation.sessionID) }

    var body: some View {
        // A stack, not a Group: it is there (and observes the store) while it shows nothing.
        VStack(spacing: 0) {
            if let card = pinnedAssistantView(AssistantViewsStore.shared.snapshots[scope] ?? [:]) {
                bar(card)
            }
        }
    }

    @ViewBuilder private func bar(_ card: ExtensionAssistantView) -> some View {
        let title = card.view.title.flatMap { $0.isEmpty ? nil : $0 } ?? String(localized: "Pinned")
        let summary = pinnedCardSummary(card)
        VStack(spacing: 0) {
            Button {
                withAnimation(Theme.Motion.standard) { open.toggle() }
            } label: {
                HStack(spacing: Theme.Space.s) {
                    ThemedIcon(Theme.Icon.list)
                        .font(Theme.Font.label)
                        .foregroundStyle(.secondary)
                    Text(title)
                        .font(Theme.Font.secondary.weight(.semibold))
                        .foregroundStyle(.primary)
                        .lineLimit(1)
                        .layoutPriority(1)
                    if !open, !summary.isEmpty {
                        Text(summary)
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                    Spacer(minLength: 0)
                    ThemedIcon(open ? Theme.Icon.collapse : Theme.Icon.expand)
                        .font(Theme.Font.label)
                        .foregroundStyle(.tertiary)
                }
                .padding(.horizontal, Theme.Space.page)
                .tapTargetHeight()
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(title)
            .accessibilityValue(open ? "" : summary)
            .accessibilityHint(open ? String(localized: "Fold") : String(localized: "Open"))
            .accessibilityIdentifier("pinned-card-toggle")
            if open {
                let location = AssistantCardLocation(key: card.id, scope: scope)
                ScrollView {
                    InteractiveAssistantViewCard(view: card.view, version: card.version,
                        registered: app.features(conversation.group).contains("assistant_views"),
                        location: location, deps: .live(location))
                        .padding(.horizontal, Theme.Space.page)
                        .padding(.bottom, Theme.Space.m)
                        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { cardHeight = $0 }
                }
                .scrollBounceBehavior(.basedOnSize)
                .frame(height: min(cardHeight, page * Theme.Size.pinnedCardShare))
                .accessibilityIdentifier("pinned-card-panel")
            }
            Divider()
        }
        .background(.bar)
        .id(card.id)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("pinned-card-bar")
    }
}
