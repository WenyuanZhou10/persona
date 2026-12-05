import Foundation
import Observation
import PersonaWire

/// Per-hub Agents display settings (`GET`/`PUT /api/v1/agents/display-settings`).
@Observable @MainActor
final class AgentsDisplayStore {
    nonisolated struct Cached: Codable, Equatable, Sendable { var useHerdrTabName: Bool?; var hideAgentIntroducedUnread: Bool? = nil; var sort: String? = nil }
    struct Deps { var api: () -> APIClient?; var loadCache: () -> Cached? = { nil }; var saveCache: (Cached?) -> Void = { _ in } }
    private struct FieldState { var saving = false; var error: String?; var pending: Bool? }

    private(set) var useHerdrTabName: Bool? { didSet { if useHerdrTabName != oldValue { onChange?() } } }
    private(set) var hideAgentIntroducedUnread: Bool? { didSet { if hideAgentIntroducedUnread != oldValue { onChange?() } } }
    /// The hub's word for the Agents list's order (#18750, #21953): nil from an older hub (no `sort`), "" while nobody
    /// chose one there. Not `onChange`: the list reads it through `sort`.
    private(set) var sortWord: String?
    /// The order the hub keeps, every device's; nil where it keeps none or cannot keep one (an older hub), and the
    /// device's own (`dev.sort`) shows.
    var sort: AgentSort? { AgentSort(hubWord: sortWord) }
    /// Whether choosing an order saves it on the hub (it has `sort`, chosen or not).
    var keepsSort: Bool { sortWord != nil }
    private var herdr = FieldState(); private var quiet = FieldState()
    private var sortSaving = false
    @ObservationIgnored private var sortRevision = 0
    var saving: Bool { herdr.saving }; var error: String? { herdr.error }; var pendingSave: Bool? { herdr.pending }
    var savingHideAgentIntroducedUnread: Bool { quiet.saving }; var hideAgentIntroducedUnreadError: String? { quiet.error }; var pendingHideAgentIntroducedUnreadSave: Bool? { quiet.pending }

    @ObservationIgnored private let deps: Deps
    @ObservationIgnored var onChange: (() -> Void)?
    @ObservationIgnored private var revision = 0
    @ObservationIgnored private var readingTask: Task<Void, Never>?

    init(deps: Deps) { self.deps = deps; if let c = deps.loadCache() { useHerdrTabName = c.useHerdrTabName; hideAgentIntroducedUnread = c.hideAgentIntroducedUnread; sortWord = c.sort } }
    static func cacheName(_ group: String) -> String { group.isEmpty ? "agents-display" : "agents-display." + group }
    static func forget(group: String, in folder: URL? = nil) { StateCache.remove(cacheName(group), in: folder) }

    func refresh() async {
        if let existing = readingTask { await existing.value; return }
        let mine = revision, mineSort = sortRevision
        let task = Task { [weak self] in
            guard let self, let api = self.deps.api() else { return }
            do {
                let s = try await api.agentsDisplaySettings()
                guard mine == self.revision else { return }
                // a choice being saved, or saved since this read began, is newer than what it says
                if !self.sortSaving && mineSort == self.sortRevision { self.sortWord = s.sort }
                self.applyAcknowledged(self.herdr.saving ? self.useHerdrTabName : s.useHerdrTabName, self.quiet.saving ? self.hideAgentIntroducedUnread : s.hideAgentIntroducedUnread)
                if !self.herdr.saving && self.herdr.pending == nil { self.herdr.error = nil }
                if !self.quiet.saving && self.quiet.pending == nil { self.quiet.error = nil }
            } catch let e as APIError where e.status == 404 || e.status == 405 || e.status == 501 {
                guard mine == self.revision else { return }
                if !self.sortSaving { self.sortWord = nil }
                self.applyAcknowledged(self.herdr.saving ? self.useHerdrTabName : nil, self.quiet.saving ? self.hideAgentIntroducedUnread : nil)
                if !self.herdr.saving { self.herdr = FieldState() }; if !self.quiet.saving { self.quiet = FieldState() }
            } catch {}
        }
        readingTask = task; await task.value; if readingTask == task { readingTask = nil }
    }

    @discardableResult func setUseHerdrTabName(_ enabled: Bool) async -> Bool { await saveField(enabled, state: \.herdr) { try await $0.setAgentsUseHerdrTabName(enabled) } }
    func retry() async { if let v = herdr.pending { await setUseHerdrTabName(v) } else { await refresh() } }
    @discardableResult func setHideAgentIntroducedUnread(_ enabled: Bool) async -> Bool { await saveField(enabled, state: \.quiet) { try await $0.setAgentsHideAgentIntroducedUnread(enabled) } }
    func retryHideAgentIntroducedUnread() async { if let v = quiet.pending { await setHideAgentIntroducedUnread(v) } else { await refresh() } }

    /// Saves `next` as the hub's order (#21953): shown at once, kept once the hub acknowledges it, put back when the hub
    /// refuses it (an answer-only device's 403) or cannot be reached. Nothing on a hub that keeps no order (an older
    /// one): the device's own choice is the order there.
    @discardableResult func setSort(_ next: AgentSort) async -> Bool {
        guard keepsSort, let api = deps.api() else { return false }
        sortRevision &+= 1; let mine = sortRevision
        let before = sortWord
        sortSaving = true; sortWord = next.hubWord
        defer { if mine == sortRevision { sortSaving = false } }
        do {
            let ack = try await api.setAgentsSort(next.hubWord); guard mine == sortRevision else { return false }
            sortWord = ack.sort ?? next.hubWord; saveCache(); return true
        } catch let e as APIError where e.status == 404 || e.status == 405 || e.status == 501 {
            guard mine == sortRevision else { return false }
            sortWord = nil; saveCache(); return false
        } catch {
            guard mine == sortRevision else { return false }
            sortWord = before; return false
        }
    }

    private func saveField(_ enabled: Bool, state kp: ReferenceWritableKeyPath<AgentsDisplayStore, FieldState>, send: (APIClient) async throws -> APIClient.AgentsDisplaySettings) async -> Bool {
        guard !self[keyPath: kp].saving else { return false }
        guard let api = deps.api() else { self[keyPath: kp].error = String(localized: "Not connected to the hub yet"); self[keyPath: kp].pending = enabled; return false }
        revision &+= 1; let mine = revision
        self[keyPath: kp] = FieldState(saving: true, error: nil, pending: enabled)
        defer { if mine == revision { self[keyPath: kp].saving = false } }
        do {
            let ack = try await send(api); guard mine == revision else { return false }
            applyAcknowledged(ack.useHerdrTabName, ack.hideAgentIntroducedUnread); self[keyPath: kp] = FieldState(); return true
        } catch let e as APIError where e.status == 404 || e.status == 405 || e.status == 501 {
            guard mine == revision else { return false }
            applyAcknowledged(kp == \.herdr ? nil : useHerdrTabName, kp == \.quiet ? nil : hideAgentIntroducedUnread); self[keyPath: kp] = FieldState(); return false
        } catch {
            guard mine == revision else { return false }
            if !error.isCancellation { self[keyPath: kp].error = error.shown ?? error.localizedDescription }
            return false
        }
    }

    private func applyAcknowledged(_ nextHerdr: Bool?, _ nextHide: Bool?) {
        if useHerdrTabName != nextHerdr { useHerdrTabName = nextHerdr }
        if hideAgentIntroducedUnread != nextHide { hideAgentIntroducedUnread = nextHide }
        saveCache()
    }

    /// What the hub last acknowledged, for the next launch's first frame; nothing when it acknowledged none of them.
    private func saveCache() {
        let c = Cached(useHerdrTabName: useHerdrTabName, hideAgentIntroducedUnread: hideAgentIntroducedUnread, sort: sortWord)
        deps.saveCache(c == Cached(useHerdrTabName: nil) ? nil : c)
    }
}
