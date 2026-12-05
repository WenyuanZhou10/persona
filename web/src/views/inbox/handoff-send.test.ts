// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import type { InboxItem } from "../../lib/inbox";
import { machineID, sessionID } from "../../lib/ids-wire";
import { resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { adoptConversation, outboxEntry, queueToSession, retryOutboxEntry } from "../../lib/outbox";
import { navigate } from "../../lib/router";
import { refreshAssistant } from "../../lib/store";
import { handOffs, queueHandOff, queueRowHandOff, recallInboxHandOff, rememberInboxHandOff } from "./handoff-send";

vi.mock("../../lib/router", () => ({ navigate: vi.fn() }));
vi.mock("../../lib/outbox", async (original) => ({
  ...await original<typeof import("../../lib/outbox")>(),
  adoptConversation: vi.fn(), outboxEntry: vi.fn(), queueToSession: vi.fn(), retryOutboxEntry: vi.fn(),
}));
vi.mock("../../lib/store", async (original) => ({ ...await original<typeof import("../../lib/store")>(), refreshAssistant: vi.fn(async () => {}) }));

const item: InboxItem = {
  id: "github:shared", manager: "team-two", source: "github", kind: "mention", account: "github", account_name: "GitHub",
  title: "Review the schedule", preview: "Check the dates", count: 1, mutes: [{ tag: "repo", value: "example/weather", name: "Weather" }],
};
const target = { kind: "conversation" as const, machine_id: machineID("studio"), session_id: sessionID("planning"), title: "Project planning" };
const ask = { id: "background", title: "Look into it", ask: "Look into the dates" };
const legacyWrites = () => requests.filter((r) => r.method === "POST" && r.url.pathname.endsWith("/handoff"));
const requests: { url: URL; method: string; manager: string | null; body: Record<string, unknown> }[] = [];

function hub(offered = true) {
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const request = { url: new URL(url, "http://hub"), method: init?.method ?? "GET", manager: new Headers(init?.headers).get("X-Persona-Manager"), body: JSON.parse(String(init?.body ?? "{}")) };
    requests.push(request);
    if (request.url.pathname.endsWith("/handoff/queue")) return new Response(null, { status: 404 });
    const all = request.url.searchParams.get("handoff_conversations") === "all";
    return new Response(JSON.stringify({ ...item, handoff: {
      presets: [ask], targets: [], more: 0, more_conversations: all ? 0 : 1,
      conversations: all && offered ? [{ ...target, active_at: "2026-12-01T00:00:00Z" }] : [],
    } }), { headers: { "Content-Type": "application/json" } });
  }));
}

beforeEach(async () => {
  await initI18n("en");
  resetManagerChoice();
  setRosterDefault("assistant");
  localStorage.clear();
  requests.length = 0;
  vi.clearAllMocks();
  hub();
});

afterEach(() => {
  handOffs.reset();
  vi.unstubAllGlobals();
  resetManagerChoice();
});

describe("Hand off to an existing Persona conversation", () => {
  it("retries the same outbox entry then records, remembers and opens the owner's conversation", async () => {
    vi.mocked(queueToSession).mockReturnValueOnce({ id: "queued-message", sent: Promise.resolve(false) });
    vi.mocked(retryOutboxEntry).mockReturnValueOnce({ id: "queued-message", sent: Promise.resolve(true) });
    const id = queueHandOff(item, target, { text: "Check the dates" }, { sendNow: true, markDone: false });
    await vi.waitFor(() => expect(handOffs.snapshot()[0]?.phase).toBe("failed"));
    expect(legacyWrites()).toHaveLength(0);
    expect(adoptConversation).toHaveBeenCalledWith("team-two", "planning", "studio");
    expect(queueToSession).toHaveBeenCalledWith("studio", "planning", { text: expect.stringContaining("<persona-context") });

    handOffs.retry(id);
    await vi.waitFor(() => expect(handOffs.snapshot()[0]?.phase).toBe("sent"));
    expect(queueToSession).toHaveBeenCalledTimes(1);
    expect(retryOutboxEntry).toHaveBeenCalledWith("studio", "planning", "queued-message");
    expect(requests.filter((r) => r.method === "GET")).toHaveLength(2);
    expect(requests.every((r) => r.manager === "team-two")).toBe(true);
    const writes = legacyWrites();
    expect(writes).toHaveLength(1);
    expect(writes[0].url.pathname).toBe("/api/v1/inbox/github:shared/handoff");
    expect(writes[0].body).toEqual({ session: { machine_id: "studio", session_id: "planning" }, kind: "conversation", title: "Project planning", client_id: expect.any(String) });
    expect(refreshAssistant).toHaveBeenCalledOnce();
    expect(recallInboxHandOff(item)).toBe("conversation:studio/planning");
    expect(recallInboxHandOff({ ...item, manager: "assistant" })).toBeNull();
    expect(navigate).not.toHaveBeenCalled();
    handOffs.view(id);
    expect(navigate).toHaveBeenCalledWith({ name: "persona", mid: "studio", sid: "planning", manager: "team-two" });
  });

  it("stops if a selected conversation is no longer offered and leaves a retryable hand-off", async () => {
    hub(false);
    queueHandOff(item, target, { text: "Check the dates" }, { sendNow: true, markDone: false });
    await vi.waitFor(() => expect(handOffs.snapshot()[0]?.phase).toBe("failed"));
    expect(handOffs.snapshot()[0]?.error).toBe(t("inbox-quick.conversation_unavailable"));
    expect(queueToSession).not.toHaveBeenCalled();
    expect(legacyWrites()).toHaveLength(0);
  });

  it("uses a remembered overflow conversation for a row action", async () => {
    rememberInboxHandOff(item, "conversation:studio/planning");
    await queueRowHandOff(item, ask);
    expect(handOffs.snapshot()[0]?.target).toEqual(target);
    expect(requests.map((r) => r.url.searchParams.get("handoff_conversations"))).toEqual([null, "all"]);
    expect(requests.every((r) => r.manager === "team-two")).toBe(true);
    expect(outboxEntry).not.toHaveBeenCalled();
  });
});
