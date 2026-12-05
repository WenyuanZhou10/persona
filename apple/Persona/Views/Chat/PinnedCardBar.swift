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

/// The rest of a pinned card's plain-text fallback after its title, a line each (the hub's words, never the client's).
private func pinnedCardLines(_ v: ExtensionAssistantView) -> [String] {
    var lines = (v.view.fallback ?? "").split(separator: "\n").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    if lines.first == (v.view.title ?? "").trimmingCharacters(in: .whitespaces) { lines.removeFirst() }
    return lines
}

/// What a pinned card says folded, after its title: the rest of its plain-text fallback, on one line.
func pinnedCardSummary(_ v: ExtensionAssistantView) -> String {
    pinnedCardLines(v).joined(separator: " · ")
}

/// What a pinned card says open, after its title: the first line of the rest (the progress card's update time), which
/// the open card leaves out with its title.
func pinnedCardStatus(_ v: ExtensionAssistantView) -> String {
    pinnedCardLines(v).first ?? ""
}

/// A live card pinned to the top of its conversation (#23000, AssistantView.pin "top"): one line under the top bar, the
/// card's title and the rest of its fallback, that opens to the card itself, drawn over the conversation (the page's
/// overlay over the transcript, so nothing of the conversation is drawn over it, takes a tap inside it or, while it is
/// open, is found by VoiceOver: `open`). The progress summary ("While you were away",
/// docs/assistant/owner-utterances.md "Progress") is the one the hub pins today. Without a pinned card it takes no
/// room.
struct PinnedCardBar: View {
    var conversation: SessionKey
    /// The page's height under the top bar: the card open takes at most `Theme.Size.pinnedCardShare` of it, and scrolls
    /// past that.
    var page: CGFloat
    /// The room the conversation leaves free under the top bar: the folded line's height, 0 without a pinned card. The
    /// open card is drawn over the conversation and takes none.
    @Binding var room: CGFloat
    /// Whether the card is open: the page's, which takes the conversation under it out of VoiceOver's reach meanwhile,
    /// as a tap there folds the card (without it, touch exploration found the conversation's lines through the card's
    /// gaps). Folded again whenever the bar goes, so the conversation is never left hidden.
    @Binding var open: Bool
    @State private var cardHeight: CGFloat = 0
    @Environment(AppModel.self) private var app
    @Environment(\.colorScheme) private var scheme

    private var scope: AssistantViewScope { AssistantViewScope(group: conversation.group, conversation: conversation.sessionID) }

    var body: some View {
        let card = pinnedAssistantView(AssistantViewsStore.shared.snapshots[scope] ?? [:])
        ZStack(alignment: .top) {
            // Open, a tap anywhere else on the page folds it, as the chevron does.
            if open, card != nil {
                Color.clear
                    .contentShape(.rect)
                    .onTapGesture { fold() }
                    .accessibilityHidden(true)
            }
            // A stack, not a Group: it is there (and observes the store) while it shows nothing.
            VStack(spacing: 0) {
                if let card { bar(card) }
            }
        }
        // A newer card (a newer run's) starts folded, and none is open while the bar is gone.
        .onChange(of: card?.id) { open = false }
        .onDisappear { open = false }
    }

    private func fold() {
        withAnimation(Theme.Motion.standard) { open = false }
    }

    @ViewBuilder private func bar(_ card: ExtensionAssistantView) -> some View {
        let title = card.view.title.flatMap { $0.isEmpty ? nil : $0 } ?? String(localized: "Pinned")
        // Folded, the rest of the card on one line; open, its status, which the card under it leaves out.
        let line = open ? pinnedCardStatus(card) : pinnedCardSummary(card)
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
                    if !line.isEmpty {
                        Text(line)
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
            .accessibilityValue(line)
            .accessibilityHint(open ? String(localized: "Fold") : String(localized: "Open"))
            .accessibilityIdentifier("pinned-card-toggle")
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { room = $0 }
            .onDisappear { room = 0 }
            if open {
                let location = AssistantCardLocation(key: card.id, scope: scope)
                ScrollView {
                    InteractiveAssistantViewCard(view: card.view, version: card.version,
                        registered: app.features(conversation.group).contains("assistant_views"),
                        location: location, deps: .live(location))
                        .environment(\.assistantCardInPinnedBar, true)
                        .padding(.horizontal, Theme.Space.page)
                        .padding(.bottom, Theme.Space.m)
                        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { cardHeight = $0 }
                }
                .scrollBounceBehavior(.basedOnSize)
                // While more of the card is below, a row cut by the edge fades out before it and the last points are
                // plain, so no sliver of it shows against the conversation under the card: its end reads as its end.
                .edgeFade(.vertical, clear: Theme.Space.m)
                .frame(height: min(cardHeight, page * Theme.Size.pinnedCardShare))
                .accessibilityIdentifier("pinned-card-panel")
            }
            Divider()
        }
        // Opaque, so the conversation never shows through the open card; open, it casts a shadow on the conversation it
        // is drawn over (Apple has no shadow tokens: DESIGN_SYSTEM.md 2.6).
        .background { ZStack { Theme.pageBackground; Rectangle().fill(.bar) } }
        .shadow(color: .black.opacity(open ? (scheme == .dark ? 0.4 : 0.1) : 0), radius: 12, y: 4)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("pinned-card-bar")
        .accessibilityAction(.escape) { if open { fold() } }
    }
}
