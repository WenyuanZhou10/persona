// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { applyView, setHub } from "../../lib/assistant-views";
import type { AssistantView } from "../../lib/extension-wire";
import { withoutLeadingStatus, type UIView } from "../../lib/extension-ui";
import { PinnedCardSlot, pinnedCard, pinnedStatus, pinnedSummary, usePinnedBarShown } from "./PinnedCardSlot";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

vi.mock("../../ui/AssistantCard", () => ({
  LiveCard: ({ id, inBar }: { id: string; inBar?: boolean }) => <div data-testid="live-card" data-in-bar={inBar ? "yes" : "no"}>{id}</div>,
}));

const card = (id: string, at: string, pin?: "top", title = "While you were away"): AssistantView => ({
  id, conversation: "main", version: 1, created_at: at, updated_at: at, ...(pin ? { pin } : {}),
  view: { title, sections: [], fallback: `${title}\nUpdated 18:38\nWaiting for your decision: 1\nIn progress: 2` },
});

describe("a card pinned to the top of its conversation (#23000)", () => {
  it("is the newest card the hub pins, and folds to its title and the rest of its fallback", () => {
    const views = {
      a: card("a", "2026-12-04T10:00:00Z", "top"),
      b: card("b", "2026-12-04T11:00:00Z", "top"),
      c: card("c", "2026-12-04T12:00:00Z"),
    };
    expect(pinnedCard(views)?.id).toBe("b");
    expect(pinnedCard({ c: views.c })).toBeUndefined();
    expect(pinnedCard({ d: { ...views.c, pin: "side" as unknown as "top" } })).toBeUndefined();
    expect(pinnedSummary(views.b)).toBe("Updated 18:38 · Waiting for your decision: 1 · In progress: 2");
    expect(pinnedStatus(views.b)).toBe("Updated 18:38");
  });

  it("open, the card leaves out only a leading status section, which the bar says", () => {
    const status = { key: "status", items: [] };
    const working = { key: "working", title: "In progress", items: [] };
    const view: UIView = { title: "While you were away", sections: [status, working] };
    expect(withoutLeadingStatus(view).sections.map((s) => s.key)).toEqual(["working"]);
    expect(withoutLeadingStatus({ ...view, sections: [working, status] }).sections.map((s) => s.key)).toEqual(["working", "status"]);
  });

  describe("the bar", () => {
    let host: HTMLDivElement;
    let root: Root;
    beforeEach(async () => {
      await initI18n("en");
      setHub("hub-1");
      host = document.createElement("div");
      document.body.appendChild(host);
      root = createRoot(host);
    });
    afterEach(() => {
      act(() => root.unmount());
      host.remove();
    });

    function Probe() {
      return <span data-testid="probe">{usePinnedBarShown("main") ? "bar" : "inline"}</span>;
    }

    it("draws the pinned card folded, opens it, and tells the transcript to leave it out", async () => {
      await act(async () => root.render(<><PinnedCardSlot conversation="main" /><Probe /></>));
      expect(host.querySelector('[data-testid="pinned-card-bar"]')).toBeNull();
      expect(host.querySelector('[data-testid="probe"]')?.textContent).toBe("inline");

      await act(async () => applyView("main", card("view_progress_run_1", "2026-12-04T10:00:00Z", "top")));
      await vi.waitFor(() => expect(host.querySelector('[data-testid="pinned-card-bar"]')).not.toBeNull());
      expect(host.querySelector('[data-testid="probe"]')?.textContent).toBe("bar");
      expect(host.querySelector('[data-testid="pinned-card-summary"]')?.textContent).toContain("Waiting for your decision: 1");
      expect(host.querySelector('[data-testid="live-card"]')).toBeNull();

      const toggle = host.querySelector<HTMLButtonElement>('[data-testid="pinned-card-toggle"]')!;
      expect(toggle.getAttribute("aria-expanded")).toBe("false");
      await act(async () => toggle.click());
      expect(toggle.getAttribute("aria-expanded")).toBe("true");
      const live = host.querySelector<HTMLElement>('[data-testid="live-card"]');
      expect(live?.textContent).toBe("view_progress_run_1");
      // open, the card is drawn as the bar's (no title or status of its own) and the bar says the status
      expect(live?.dataset.inBar).toBe("yes");
      expect(host.querySelector('[data-testid="pinned-card-summary"]')?.textContent).toBe("Updated 18:38");

      // a press outside folds it, and so does Escape
      await act(async () => document.body.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true })));
      expect(toggle.getAttribute("aria-expanded")).toBe("false");
      expect(host.querySelector('[data-testid="pinned-card-panel"]')).toBeNull();
      await act(async () => toggle.click());
      await act(async () => host.querySelector('[data-testid="pinned-card-panel"]')!.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true })));
      expect(toggle.getAttribute("aria-expanded")).toBe("true");
      await act(async () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })));
      expect(toggle.getAttribute("aria-expanded")).toBe("false");
      await act(async () => toggle.click());

      // Open, while more of the card is below, its bottom fades out before the edge; at its end it is drawn as it is. The
      // fade is the scroller's, inside the surface that draws the line and the shadow under the card.
      const scroller = host.querySelector<HTMLElement>('[data-testid="pinned-card-panel"]')!;
      expect(scroller.parentElement?.className).toContain("shadow-overlay");
      expect(scroller.className).not.toContain("shadow-overlay");
      const fade = () => scroller.style.maskImage || scroller.style.webkitMaskImage || scroller.getAttribute("style") || "";
      const scrollTo = async (top: number) => {
        Object.defineProperties(scroller, {
          scrollHeight: { value: 900, configurable: true },
          clientHeight: { value: 540, configurable: true },
          scrollTop: { value: top, configurable: true },
        });
        await act(async () => scroller.dispatchEvent(new Event("scroll")));
      };
      await scrollTo(0);
      expect(fade()).toContain("linear-gradient");
      await scrollTo(360);
      expect(fade()).toBe("");

      // A newer version without the pin (a newer run took it): the bar goes and the transcript draws the card again.
      await act(async () => applyView("main", { ...card("view_progress_run_1", "2026-12-04T10:00:00Z"), version: 2 }));
      expect(host.querySelector('[data-testid="pinned-card-bar"]')).toBeNull();
      expect(host.querySelector('[data-testid="probe"]')?.textContent).toBe("inline");
    });
  });
});
