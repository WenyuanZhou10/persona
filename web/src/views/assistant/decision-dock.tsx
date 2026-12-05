import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { decisionKey, decisionPosition, type DecisionCard } from "../../lib/decision-pager";
import type { QuestionDraft } from "../chat/decision-card";

function findCardIndex(cards: readonly DecisionCard[], id: string): number {
  const exact = cards.findIndex(({ interaction }) => interaction.id === id);
  return exact >= 0 ? exact : cards.findIndex(({ interaction }) => interaction.mirror_of === id);
}

export function useDecisionPager(cards: readonly DecisionCard[], focus?: string, onFocus?: () => void) {
  const keys = useMemo(() => cards.map(({ interaction }) => decisionKey(interaction)), [cards]);
  const targetId = focus?.split("\0")[0];
  const [selection, setSelection] = useState<{ key?: string; index: number }>(() => {
    const index = targetId ? findCardIndex(cards, targetId) : -1;
    return index >= 0 ? { key: decisionKey(cards[index].interaction), index } : { index: 0 };
  });
  const [fold, setFold] = useState<{ key: string; reason: "manual" | "scroll" }>();
  const drafts = useRef(new Map<string, QuestionDraft>()).current;
  const handledFocus = useRef(new Set<string>());
  const markHandled = (value: string | undefined) => {
    if (!value) return;
    const seen = handledFocus.current;
    if (seen.has(value)) return;
    if (seen.size >= 64) {
      const oldest = seen.values().next().value;
      if (oldest !== undefined) seen.delete(oldest);
    }
    seen.add(value);
  };
  const at = decisionPosition(keys, selection.key, selection.index);
  const rememberedIndex = Math.max(at, 0);
  const key = keys[at];
  const collapsedAt = fold ? keys.indexOf(fold.key) : -1;
  const collapsed = collapsedAt >= 0 ? fold?.reason : undefined;
  const open = useCallback(() => setFold(undefined), []);
  const collapseForScroll = useCallback(() => {
    if (key !== undefined) setFold((current) => current ?? { key, reason: "scroll" });
  }, [key]);

  useEffect(() => {
    if (selection.key !== key || selection.index !== rememberedIndex) setSelection({ key, index: rememberedIndex });
    if (collapsedAt < 0 && fold) open();
    for (const draft of drafts.keys()) if (!keys.includes(draft)) drafts.delete(draft);
  }, [collapsedAt, drafts, fold, key, keys, open, rememberedIndex, selection.index, selection.key]);

  useEffect(() => {
    if (!focus || !targetId || handledFocus.current.has(focus)) return;
    const index = findCardIndex(cards, targetId);
    if (index < 0) return;
    markHandled(focus);
    setSelection((prev) => (prev.key === keys[index] && prev.index === index ? prev : { key: keys[index], index }));
    open();
    onFocus?.();
  }, [cards, focus, keys, onFocus, open, targetId]);

  function go(index: number) {
    markHandled(focus);
    if (keys[index] !== undefined) setSelection({ key: keys[index], index });
  }

  function reveal(id: string) {
    const index = findCardIndex(cards, id);
    if (index < 0) return false;
    markHandled(focus);
    setSelection({ key: keys[index], index });
    open();
    return true;
  }

  return {
    at, key, card: cards[at], count: keys.length, collapsed, drafts, go, reveal, open, collapseForScroll,
    arrived: collapsed ? keys.length - collapsedAt - 1 : 0,
    collapse: () => {
      markHandled(focus);
      if (key !== undefined) setFold({ key, reason: "manual" });
    },
  };
}

export type Pager = ReturnType<typeof useDecisionPager>;
