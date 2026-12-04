// The bar of a live card pinned to the top of its conversation (#23000): one line, the card's title and the rest of its
// plain-text fallback, that opens to the card itself (the summary then gives way to the card, which says it in full). Loaded by PinnedCardSlot.tsx only when there is one.
import { useState } from "react";
import { t } from "../../i18n";
import type { AssistantView } from "../../lib/extension-wire";
import { LiveCard } from "../../ui/AssistantCard";
import { Icon } from "../../ui/icons";
import { cx } from "../../ui/atoms";
import { pinnedSummary } from "./PinnedCardSlot";

export default function PinnedCardBar({ conversation, card }: { conversation: string; card: AssistantView }) {
  const [open, setOpen] = useState(false);
  const title = card.view.title || t("chat-pinnedcard.title_fallback");
  const summary = pinnedSummary(card);
  const panel = `pinned-card-${card.id}`;
  return (
    <section aria-label={title} data-testid="pinned-card-bar" className="relative z-10 shrink-0 border-b border-line bg-surface">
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
          {summary && !open && <span data-testid="pinned-card-summary" className="min-w-0 flex-1 truncate text-xs text-ink-2">{summary}</span>}
          <Icon name="chevron" size={14} stroke={2} className={cx("ml-auto shrink-0 text-ink-3 transition-transform duration-150", open && "rotate-180")} />
        </button>
      </div>
      {open && (
        <div id={panel} data-testid="pinned-card-panel" className="mx-auto max-h-[60vh] w-full max-w-[880px] overflow-y-auto px-5 pb-3 sm:px-8">
          <LiveCard conversation={conversation} id={card.id} first={card} />
        </div>
      )}
    </section>
  );
}
