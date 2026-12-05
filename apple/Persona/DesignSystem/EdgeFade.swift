import SwiftUI

extension View {
    /// On a `ScrollView` along `axis`: each end fades out over `Theme.Size.fadeEdge` only while there is more to scroll
    /// to that way, so a cut-off chip (or row) reads as "more", and content that fits is drawn as it is. `clear`: the
    /// outermost points of a fading end drawn not at all, so a chip cut there has faded out before the edge and no
    /// sliver of it shows against what sits next to the scroll view (the Inbox's section bar, #21821; the open pinned
    /// card over the conversation, #23000).
    func edgeFade(_ axis: Axis = .horizontal, clear: CGFloat = 0) -> some View {
        modifier(EdgeFade(axis: axis, clear: clear))
    }
}

private struct EdgeFade: ViewModifier {
    var axis: Axis = .horizontal
    var clear: CGFloat = 0
    @State private var more = Edges()

    /// More to scroll to before the start (leading, top) and past the end (trailing, bottom), and the length along
    /// `axis`.
    private struct Edges: Equatable {
        var leading = false
        var trailing = false
        var length: CGFloat = 0
    }

    func body(content: Content) -> some View {
        content
            .onScrollGeometryChange(for: Edges.self) { [axis] g in
                // At rest the offset is minus the leading margin; at the end the trailing margin shows past the content.
                switch axis {
                case .horizontal:
                    Edges(leading: g.contentOffset.x > 1 - g.contentInsets.leading,
                          trailing: g.contentOffset.x + g.containerSize.width < g.contentSize.width + g.contentInsets.trailing - 1,
                          length: g.containerSize.width)
                case .vertical:
                    Edges(leading: g.contentOffset.y > 1 - g.contentInsets.top,
                          trailing: g.contentOffset.y + g.containerSize.height < g.contentSize.height + g.contentInsets.bottom - 1,
                          length: g.containerSize.height)
                }
            } action: { _, edges in
                more = edges
            }
            // No mask while the content fits: an offscreen pass on every header over the scrolling chat for nothing.
            .mask {
                if more.leading || more.trailing {
                    LinearGradient(stops: stops, startPoint: axis == .horizontal ? .leading : .top,
                                   endPoint: axis == .horizontal ? .trailing : .bottom)
                } else {
                    Rectangle()
                }
            }
    }

    /// Opaque, fading over the fade's length at an end with more to scroll to (its outer `clear` points not drawn); never
    /// more than a quarter of a short scroll view.
    private var stops: [Gradient.Stop] {
        let f = more.length > 0 ? min(Theme.Size.fadeEdge / more.length, 0.25) : 0
        let c = more.length > 0 ? min(clear / more.length, f) : 0
        let lead = Color.black.opacity(more.leading ? 0 : 1), trail = Color.black.opacity(more.trailing ? 0 : 1)
        return [.init(color: lead, location: 0), .init(color: lead, location: c), .init(color: .black, location: f),
                .init(color: .black, location: 1 - f), .init(color: trail, location: 1 - c), .init(color: trail, location: 1)]
    }
}
