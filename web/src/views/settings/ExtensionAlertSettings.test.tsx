// @vitest-environment jsdom
// Settings › Notifications › Extension alerts (#13402): hidden without the hub feature or an empty list, one switch
// per category with the extension name as hint, optimistic toggles that persist through the contribution PUT, and a
// revert plus a failure toast when the hub refuses.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import fixture from "../../../../spec/fixtures/extension-notifications/categories.json";
import type { ExtensionAlertCategory } from "../../lib/extension-notifications-wire";

const hub = vi.hoisted(() => ({ features: [] as string[], readOnlySession: false }));
const alerts = vi.hoisted(() => ({ load: vi.fn(), set: vi.fn() }));
const toast = vi.fn();

vi.mock("../../lib/store", () => ({
  getState: () => hub,
  hubHas: (features: string[], feature: string) => features.includes(feature),
  useStore: <T,>(select: (s: typeof hub) => T): T => select(hub),
}));
vi.mock("../../lib/extension-alerts", () => ({
  EXTENSION_NOTIFY_CATEGORIES_FEATURE: "extension_notify_categories",
  loadAlertCategories: (...args: unknown[]) => alerts.load(...args),
  setAlertCategory: (...args: unknown[]) => alerts.set(...args),
}));
vi.mock("../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../ui/atoms")>()),
  toast: (...args: unknown[]) => toast(...args),
}));

import { ExtensionAlertSettings } from "./ExtensionAlertSettings";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const FLAG = "extension_notify_categories";
const categories = fixture.cases[0].expected.categories.categories as unknown as ExtensionAlertCategory[];

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const render = () => act(async () => root.render(<ExtensionAlertSettings />));
const switchNamed = (label: string) =>
  host.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${label}"]`);

beforeEach(() => {
  hub.features = [];
  hub.readOnlySession = false;
  alerts.load.mockReset();
  alerts.set.mockReset();
  alerts.set.mockResolvedValue(undefined);
  toast.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("Extension alerts settings", () => {
  it("renders nothing and does not read the list when the hub lacks the feature", async () => {
    await render();
    await flush();
    expect(host.querySelector("[data-group-title]")).toBeNull();
    expect(host.textContent).toBe("");
    expect(alerts.load).not.toHaveBeenCalled();
  });

  it("renders nothing when the feature is on but the list is empty (older manager or no categories)", async () => {
    hub.features = [FLAG];
    alerts.load.mockResolvedValue([]);
    await render();
    await flush();
    expect(alerts.load).toHaveBeenCalledTimes(1);
    expect(host.querySelector("[data-group-title]")).toBeNull();
    expect(host.textContent).toBe("");
  });

  it("renders one switch per category with the title as label and the extension name as hint", async () => {
    hub.features = [FLAG];
    alerts.load.mockResolvedValue(categories);
    await render();
    await flush();

    expect(host.querySelector("[data-group-title]")?.textContent).toBe("扩展提醒");
    expect(host.textContent).toContain("关闭后，你的所有设备都不再收到这类提醒。");
    for (const c of categories) {
      const sw = switchNamed(c.title);
      expect(sw).toBeTruthy();
      expect(sw?.getAttribute("aria-checked")).toBe(String(c.enabled));
      const row = sw?.closest("[data-row]");
      expect(row?.querySelector("[data-row-hint]")?.textContent).toBe(c.extension_name);
    }
    // The fixture's P0 category is marked cannot-disable (a read-only extension): its switch is disabled.
    expect(switchNamed("Medication reminders")?.disabled).toBe(true);
    expect(switchNamed("Water reminders")?.disabled).toBe(false);
    expect(switchNamed("Movement reminders")?.getAttribute("aria-checked")).toBe("false");
  });

  it("flips the switch at once and saves through the category contribution", async () => {
    hub.features = [FLAG];
    alerts.load.mockResolvedValue(categories);
    await render();
    await flush();

    const hydration = categories[1]; // enabled: true
    const sw = switchNamed("Water reminders")!;
    await act(async () => sw.click());
    expect(sw.getAttribute("aria-checked")).toBe("false"); // optimistic
    expect(alerts.set).toHaveBeenCalledWith(hydration, false);
    await flush();
    expect(switchNamed("Water reminders")?.getAttribute("aria-checked")).toBe("false");
  });

  it("reverts the switch and toasts with the error when the PUT fails", async () => {
    hub.features = [FLAG];
    alerts.load.mockResolvedValue(categories);
    await render();
    await flush();

    // Hold the PUT open so the optimistic state is observable before the refusal lands.
    let rejectPut: (error: unknown) => void = () => {};
    alerts.set.mockReturnValueOnce(new Promise<unknown>((_, reject) => { rejectPut = reject; }));

    const movement = categories[2]; // enabled: false
    const sw = switchNamed("Movement reminders")!;
    await act(async () => sw.click());
    expect(sw.getAttribute("aria-checked")).toBe("true"); // optimistic before the answer
    expect(alerts.set).toHaveBeenCalledWith(movement, true);

    await act(async () => {
      rejectPut(new Error("500 hub refused"));
      await Promise.resolve();
    });
    await flush();
    expect(switchNamed("Movement reminders")?.getAttribute("aria-checked")).toBe("false"); // reverted
    expect(toast).toHaveBeenCalledWith(expect.stringContaining("无法更改这类提醒"), "error");
    expect(toast).toHaveBeenCalledWith(expect.stringContaining("500 hub refused"), "error");
  });

  it("disables every switch in a read-only view session even when the category allows it", async () => {
    hub.features = [FLAG];
    hub.readOnlySession = true;
    alerts.load.mockResolvedValue(categories);
    await render();
    await flush();
    for (const c of categories) {
      expect(switchNamed(c.title)?.disabled, c.title).toBe(true);
    }
  });
});
