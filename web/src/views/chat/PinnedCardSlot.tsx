// First-screen slot for a live card pinned to the top of its conversation (#23000, AssistantView.pin "top"): it reads
// the card store and loads the bar (PinnedCardBar.tsx) only when the conversation has a pinned card. The progress
// summary ("While you were away", docs/assistant/owner-utterances.md "Progress") is the one the hub pins today. Where no
// bar is drawn (an embedded chat, an app without the bar) the card stays in the transcript, where it was shown.
import { lazy, memo, Suspense, useEffect, useSyncExternalStore } from "react";
import { conversationCards, useCards } from "../../lib/assistant-views";
import type { AssistantView } from "../../lib/extension-wire";

const PinnedCardBar = lazy(() => import("./PinnedCardBar"));

/** The conversation's pinned card: the newest card the hub marks pinned to the top (it keeps at most one). */
export function pinnedCard(views: Record<string, AssistantView>): AssistantView | undefined {
  let out: AssistantView | undefined;
  for (const v of Object.values(views)) {
    if (v.pin !== "top") continue;
    if (!out || v.created_at > out.created_at || (v.created_at === out.created_at && v.id > out.id)) out = v;
  }
  return out;
}

/** The rest of a pinned card's plain-text fallback after its title, a line each (the hub's words, never the client's). */
function pinnedLines(v: AssistantView): string[] {
  const lines = (v.view.fallback ?? "").split("\n").map((l) => l.trim()).filter(Boolean);
  if (lines[0] === (v.view.title ?? "").trim()) lines.shift();
  return lines;
}

/** What the bar says folded, after the card's title: the rest of its plain-text fallback, on one line. */
export function pinnedSummary(v: AssistantView): string {
  return pinnedLines(v).join(" · ");
}

/** What the bar says open, after the card's title: the first line of the rest (the progress card's update time), which
 *  the open card leaves out with its title. */
export function pinnedStatus(v: AssistantView): string {
  return pinnedLines(v)[0] ?? "";
}

// The conversations a bar draws a pinned card for: the transcript leaves that card out there.
const barred = new Map<string, number>();
const listeners = new Set<() => void>();
function setBarred(conversation: string, by: number) {
  barred.set(conversation, (barred.get(conversation) ?? 0) + by);
  if (!barred.get(conversation)) barred.delete(conversation);
  listeners.forEach((l) => l());
}

/** Whether a bar at the top draws conversation's pinned card, so the transcript leaves it out. */
export function usePinnedBarShown(conversation: string): boolean {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => barred.has(conversation),
    () => false,
  );
}

/** The bar of conversation's pinned card; nothing while it has none. */
export const PinnedCardSlot = memo(function PinnedCardSlot({ conversation }: { conversation: string }) {
  const card = useCards((s) => pinnedCard(conversationCards(conversation, s).views));
  useEffect(() => {
    if (!card) return;
    setBarred(conversation, 1);
    return () => setBarred(conversation, -1);
  }, [conversation, card]);
  return card ? (
    <Suspense fallback={null}>
      <PinnedCardBar key={card.id} conversation={conversation} card={card} />
    </Suspense>
  ) : null;
});

