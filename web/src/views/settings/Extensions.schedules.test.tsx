// @vitest-environment jsdom
// Automatic runs (#13402) on an extension's detail page: the section draws the shared schedule fixture views with the
// server's rule and status words, adds the off/held state words, stays absent when the details answer has no
// `schedules` field (an older hub/manager), and the new contribution points get plain labels in the Contributions list.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import fixture from "../../../../spec/fixtures/extension-schedules/views.json";
import { formatDate } from "../../i18n";
import type { HubExtensionDetail } from "../../lib/extensions";
import type { ExtensionScheduleView } from "../../lib/extension-schedules-wire";

const hub = vi.hoisted(() => ({ detail: null as unknown as HubExtensionDetail, set: vi.fn() }));
vi.mock("../../lib/extensions", async (original) => ({
  ...(await original<typeof import("../../lib/extensions")>()),
  extensionDetail: () => Promise.resolve(hub.detail),
  setContribution: (...args: unknown[]) => {
    hub.set(...args);
    return Promise.resolve(hub.detail);
  },
}));
vi.mock("../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../ui/atoms")>()),
  toast: vi.fn(),
}));
import { IntegrationDetail } from "../../test/legacy-integration-detail";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const views = fixture.cases.map((c) => c.expected.view) as unknown as ExtensionScheduleView[];

const newPointContributions: HubExtensionDetail["contributions"] = [
  { point: "schedules", id: "water-reminders", title: "Water job switch", enabled: true, can_disable: true },
  { point: "notification_categories", id: "medication", title: "Medication alert switch", enabled: true, can_disable: true },
];

const detail = (schedules?: ExtensionScheduleView[], contributions: HubExtensionDetail["contributions"] = newPointContributions): HubExtensionDetail => ({
  id: "schedule-sample",
  name: "Schedule sample",
  kind: "process",
  status: "running",
  source: "installed",
  enabled: true,
  contributions,
  ...(schedules ? { schedules } : {}),
});

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const renderDetail = async () => {
  await act(async () => root.render(<IntegrationDetail target={{ kind: "extension", id: "schedule-sample", manager: "assistant" }} />));
  await flush();
};
const text = () => host.textContent ?? "";

beforeEach(() => {
  hub.set.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("extension Automatic runs", () => {
  it("renders the section from every shared fixture view with rule, next and last words", async () => {
    hub.detail = detail(views);
    await renderDetail();

    const section = host.querySelector('[data-disclosure-row="schedules"]');
    expect(section).toBeTruthy();
    expect(section?.querySelector("button")?.textContent).toContain("自动运行");
    expect(text()).toContain("这些会在 hub 所在的机器上自动运行");

    for (const view of views) expect(text(), `title ${view.id}`).toContain(view.title);
    // The server's rule words are drawn verbatim; the client never formats the rule.
    expect(text()).toContain("Every 30 minutes");
    expect(text()).toContain("Weekdays at 07:00");
    expect(text()).toContain("Daily at 02:30");

    // Next and last segments use the page's date formatter and the server's localized status words.
    const nextTime = formatDate("2026-12-07T07:00:00Z", { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
    expect(text()).toContain(`下次：${nextTime}`);
    expect(text()).toContain("上次：Done");
    expect(text()).toContain("上次：Interrupted");
    expect(text()).toContain("上次：Failed");
    expect(text()).toContain("上次：Skipped");
  });

  it("shows the off and held state words without computing state on the client", async () => {
    hub.detail = detail(views.filter((v) => v.id === "history-import" || v.id === "weekly-report"));
    await renderDetail();

    const offRow = [...host.querySelectorAll("[data-row]")].find((row) => row.textContent?.includes("History import"));
    expect(offRow?.textContent).toContain("Daily at 02:30");
    expect(offRow?.textContent).toContain("已关闭");
    expect(offRow?.textContent).toContain("上次：Failed");
    expect(offRow?.textContent).not.toContain("下次：");

    const heldRow = [...host.querySelectorAll("[data-row]")].find((row) => row.textContent?.includes("Weekly report"));
    expect(heldRow?.textContent).toContain("Mondays at 09:00");
    expect(heldRow?.textContent).toContain("等扩展可以运行时再开始");
    expect(heldRow?.textContent).toContain("上次：Skipped");
  });

  it("renders no Automatic runs section when the details answer omits schedules (older hub)", async () => {
    hub.detail = detail(undefined, [{ point: "skills", id: "schedule-sample", title: "Skills", enabled: true, can_disable: true }]);
    await renderDetail();
    expect(host.querySelector('[data-disclosure-row="schedules"]')).toBeNull();
    expect(text()).not.toContain("Every 30 minutes");
    expect(text()).not.toContain("自动运行");
  });

  it("labels the new contribution points as plain words in the Contributions list", async () => {
    hub.detail = detail(views.slice(0, 1));
    await renderDetail();
    // pointText maps the raw point keys to the catalog labels; the id stays in the hint.
    expect(text()).toContain("自动运行 · water-reminders");
    expect(text()).toContain("提醒 · medication");
  });
});
