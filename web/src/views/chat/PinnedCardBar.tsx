// The bar of a live card pinned to the top of its conversation (#23000): one line, the card's title and the rest of its
// plain-text fallback, that opens to the card itself over the conversation (the bar then says the card's status, which
// the open card leaves out with its title). Loaded by PinnedCardSlot.tsx only when there is one.
import { useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import type { AssistantView } from "../../lib/extension-wire";
import { LiveCard } from "../../ui/AssistantCard";
import { Icon } from "../../ui/icons";
import { cx } from "../../ui/atoms";
import { useFoldScroll } from "./fold-scroll";
import { pinnedStatus, pinnedSummary } from "./PinnedCardSlot";

export default function PinnedCardBar({ conversation, card }: { conversation: string; card: AssistantView }) {
  const [open, setOpen] = useState(false);
  const bar = useRef<HTMLElement>(null);
  const scroller = useRef<HTMLDivElement>(null);
  // open, while more of the card is below, a row cut by the edge fades out before it, so the card's end reads as its end
  // against the conversation under it (iPhone: `edgeFade(.vertical, clear:)`)
  const fade = useFoldScroll(scroller, open, [card.version]);
  const title = card.view.title || t("chat-pinnedcard.title_fallback");
  const line = open ? pinnedStatus(card) : pinnedSummary(card);
  const panel = `pinned-card-${card.id}`;
  // open, a press anywhere else on the page, or Escape, folds it, as the chevron does
  useEffect(() => {
    if (!open) return;
    const outside = (e: PointerEvent) => {
      if (bar.current && e.target instanceof Node && !bar.current.contains(e.target)) setOpen(false);
    };
    const escape = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("pointerdown", outside);
    document.addEventListener("keydown", escape);
    return () => {
      document.removeEventListener("pointerdown", outside);
      document.removeEventListener("keydown", escape);
    };
  }, [open]);
  return (
    <section ref={bar} aria-label={title} data-testid="pinned-card-bar" className="relative z-10 shrink-0 border-b border-line bg-surface">
      <div className="mx-auto flex w-full max-w-[880px] items-center gap-1 px-5 sm:px-8">
        <button
          type="button"
          aria-expanded={open}
          aria-controls={panel}
          aria-label={open ? t("chat-pinnedcard.collapse", { title }) : t("chat-pinnedcard.expand", { title })}
          data-testid="pinned-card-toggle"
          onClick={() => setOpen((v) => !v)}
          className="flex min-h-10 min-w-0 flex-1 items-center gap-2 py-1.5 text-left transition-colors hover:text-ink"
        >
          <Icon name="list" size={14} stroke={1.9} className="shrink-0 text-ink-3" />
          <span className="shrink-0 text-sm font-medium text-ink">{title}</span>
          {line && <span data-testid="pinned-card-summary" className="min-w-0 flex-1 truncate text-xs text-ink-2">{line}</span>}
          <Icon name="chevron" size={14} stroke={2} className={cx("ml-auto shrink-0 text-ink-3 transition-transform duration-150", open && "rotate-180")} />
        </button>
      </div>
      {open && (
        // over the conversation, not pushing it down: opaque, with the bar's line under it and the overlay shadow; the card
        // scrolls (and fades) inside, so the fade never takes the line or the shadow with it
        <div id={panel} className="absolute inset-x-0 top-full border-b border-line bg-surface shadow-overlay">
          <div ref={scroller} {...fade} data-testid="pinned-card-panel" className="max-h-[60vh] overflow-y-auto">
            <div className="mx-auto w-full max-w-[880px] px-5 pb-3 sm:px-8">
              <LiveCard conversation={conversation} id={card.id} first={card} inBar />
            </div>
          </div>
        </div>
      )}
    </section>
  );
}
