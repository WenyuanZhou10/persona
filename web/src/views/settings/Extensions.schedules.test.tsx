// @vitest-environment jsdom
// Automatic runs (#13402) on an extension's detail page: the section draws the shared schedule fixture views with the
// server's rule and status words, adds the off/held state words, stays absent when the details answer has no
// `schedules` field (an older hub/manager), and the new contribution points get plain labels in the Contributions list.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import fixture from "../../../../spec/fixtures/extension-schedules/views.json";
import { formatDate, t } from "../../i18n";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import type { State } from "../../lib/store";
import type { HubExtensionDetail } from "../../lib/extensions";
import type { ExtensionScheduleView } from "../../lib/extension-schedules-wire";

const hub = vi.hoisted(() => ({ detail: null as unknown as HubExtensionDetail, set: vi.fn() }));
// The real store is a module-private external store with no test setter; delegate useStore to it but patch the
// assistant timezone the Automatic runs section reads, so the zone under test is deterministic.
const tzOverride = vi.hoisted(() => ({ timezone: undefined as string | undefined }));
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
vi.mock("../../lib/store", async (original) => {
  const actual = await original<typeof import("../../lib/store")>();
  return {
    ...actual,
    useStore: <T,>(select: (s: State) => T): T => actual.useStore((s) => {
      if (!tzOverride.timezone) return select(s);
      return select({ ...s, assistant: { ...(s.assistant ?? {}), timezone: tzOverride.timezone } as State["assistant"] });
    }),
  };
});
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
  tzOverride.timezone = undefined;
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

  describe("time zone correctness", () => {
    const savedTZ = process.env.TZ;
    beforeAll(() => {
      // A remote browser in Asia/Shanghai while the owner's schedule zone is UTC: the fixture cron `0 7 * * 1-5`
      // words "Weekdays at 07:00" and its next run is the 07:00Z instant (15:00 in the browser zone).
      process.env.TZ = "Asia/Shanghai";
    });
    afterAll(() => {
      if (savedTZ === undefined) delete process.env.TZ;
      else process.env.TZ = savedTZ;
    });

    it("formats next_run in the owner zone and names both zones when the browser differs", async () => {
      const cronView = views.find((v) => v.id === "morning-digest") as ExtensionScheduleView;
      hub.detail = detail([cronView]);
      tzOverride.timezone = "UTC";
      await renderDetail();

      const iso = "2026-12-07T07:00:00Z";
      const opts = { month: "short" as const, day: "numeric" as const, hour: "2-digit" as const, minute: "2-digit" as const };
      const ownerTime = formatDate(iso, { ...opts, timeZone: "UTC" });
      const browserTime = formatDate(iso, opts);
      // The TZ switch must move the browser formatter; otherwise the differing-zone assertion proves nothing.
      expect(Intl.DateTimeFormat().resolvedOptions().timeZone).toBe("Asia/Shanghai");
      expect(browserTime).not.toBe(ownerTime);

      const row = [...host.querySelectorAll("[data-row]")].find((r) => r.textContent?.includes("Morning digest"));
      expect(row).toBeTruthy();
      // The rule's 07:00 is the owner-zone wall time; the next run must print that same clock, not 15:00 Shanghai.
      expect(row?.textContent).toContain("Weekdays at 07:00");
      expect(row?.textContent).toContain(`下次：${ownerTime}`);
      expect(row?.textContent).not.toContain(`下次：${browserTime}`);

      const note = host.querySelector("#schedules-zone-note");
      expect(note?.textContent).toBe(t("settings-extensions.schedules_zone_browser", { zone: "UTC", browser: "Asia/Shanghai" }));
    });

    it("shows the same-zone note when the browser and owner zones match", async () => {
      const cronView = views.find((v) => v.id === "morning-digest") as ExtensionScheduleView;
      hub.detail = detail([cronView]);
      tzOverride.timezone = "Asia/Shanghai";
      await renderDetail();

      const note = host.querySelector("#schedules-zone-note");
      expect(note?.textContent).toBe(t("settings-extensions.schedules_zone", { zone: "Asia/Shanghai" }));
      const ownerTime = formatDate("2026-12-07T07:00:00Z", {
        month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", timeZone: "Asia/Shanghai",
      });
      const row = [...host.querySelectorAll("[data-row]")].find((r) => r.textContent?.includes("Morning digest"));
      expect(row?.textContent).toContain(`下次：${ownerTime}`);
    });

    it("uses the OPENED extension owner's scoped zone when the global current assistant is another profile", async () => {
      // Round-2 GPT verifier finding: the detail is bound to manager `work` while the store still holds the current
      // `home` profile (the Settings.integrations-switch home/work scenario). The zone must come from the work-scoped
      // /assistant read, not the global store's home timezone. Browser TZ is Asia/Shanghai from the describe hook.
      const cronView = views.find((v) => v.id === "morning-digest") as ExtensionScheduleView;
      hub.detail = detail([cronView]);
      tzOverride.timezone = "Asia/Shanghai"; // the global current (home) profile's zone

      const fetchStub = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const manager = new Headers(init?.headers).get(MANAGER_HEADER);
        if (url.includes("/api/v1/managers")) {
          return Response.json({
            default: "home",
            managers: [
              { id: "home", name: "Home", default: true, online: true },
              { id: "work", name: "Work", online: true },
            ],
          });
        }
        if (url.includes("/api/v1/assistant")) {
          // The scoped read for the opened `work` detail answers with the Work owner's New York zone; an unscoped
          // read (no manager header) stands in for the current Home profile.
          const zone = manager === "work" ? "America/New_York" : "Asia/Shanghai";
          return Response.json({ machine_id: "example-machine", manager: manager ?? "home", timezone: zone });
        }
        return new Response("not found", { status: 404 });
      });
      vi.stubGlobal("fetch", fetchStub);
      try {
        await act(async () => root.render(<IntegrationDetail target={{ kind: "extension", id: "schedule-sample", manager: "work" }} />));

        const iso = "2026-12-07T07:00:00Z";
        const opts = { month: "short" as const, day: "numeric" as const, hour: "2-digit" as const, minute: "2-digit" as const };
        const workTime = formatDate(iso, { ...opts, timeZone: "America/New_York" });
        const homeTime = formatDate(iso, { ...opts, timeZone: "Asia/Shanghai" });
        expect(workTime).not.toBe(homeTime);

        // Wait for the scoped work profile read to land and reformat the row in the Work owner's zone.
        const row = await vi.waitFor(() => {
          const found = [...host.querySelectorAll("[data-row]")].find((r) => r.textContent?.includes("Morning digest"));
          if (!found?.textContent?.includes(`下次：${workTime}`)) throw new Error("work-zone next run not rendered yet");
          return found;
        });
        expect(row.textContent).toContain("Weekdays at 07:00");
        expect(row.textContent).toContain(`下次：${workTime}`);
        // The global home zone (and the browser zone) must not be used for the work-owned run.
        expect(row.textContent).not.toContain(`下次：${homeTime}`);

        const note = host.querySelector("#schedules-zone-note");
        expect(note?.textContent).toBe(
          t("settings-extensions.schedules_zone_browser", { zone: "America/New_York", browser: "Asia/Shanghai" }),
        );

        // The timezone read went through the detail binding's work-scoped manager header.
        const assistantCalls = fetchStub.mock.calls.filter(([url]) => String(url).includes("/api/v1/assistant"));
        expect(assistantCalls.length).toBeGreaterThan(0);
        const scopedCall = assistantCalls.find(([, init]) => new Headers(init?.headers).get(MANAGER_HEADER) === "work");
        expect(scopedCall).toBeDefined();
      } finally {
        vi.unstubAllGlobals();
      }
    });
  });
});
