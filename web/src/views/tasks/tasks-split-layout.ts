// Shared resizable split-pane layout constants and synchronized width hook for Core Tasks and Task Workspace
// (#19908 P4-18a). Aligns the default left pane width with the main sidebar (SIDEBAR_DEFAULT = 284px) and keeps
// Workspace <-> List view switches synchronized via one localStorage key with zero jump.
import { useCallback, useEffect, type RefObject } from "react";
import { SIDEBAR_DEFAULT } from "../../lib/layout";
import { useResizableTreeWidth, type ResizableTreeWidth } from "../../ui/TreePaneSplitter";

export const TASKS_SPLIT_WIDTH_KEY = "persona.tasksSplitWidth";
export const TASKS_SPLIT_DEFAULT = SIDEBAR_DEFAULT;
export const TASKS_SPLIT_MIN = 260;
export const TASKS_SPLIT_MAX = 480;
export const TASKS_SPLIT_RIGHT_MIN = 420;

const splitListeners = new Set<(width: number) => void>();

function clampTasksSplitWidth(value: number, min: number, max: number): number {
  return Math.round(Math.max(min, Math.min(max, value)));
}

export function readStoredTasksSplitWidth(): number {
  try {
    if (typeof localStorage === "undefined") return TASKS_SPLIT_DEFAULT;
    const raw = localStorage.getItem(TASKS_SPLIT_WIDTH_KEY);
    if (raw === null || raw === "") return TASKS_SPLIT_DEFAULT;
    const parsed = Number(raw);
    return Number.isFinite(parsed) && parsed > 0
      ? clampTasksSplitWidth(parsed, TASKS_SPLIT_MIN, TASKS_SPLIT_MAX)
      : TASKS_SPLIT_DEFAULT;
  } catch {
    return TASKS_SPLIT_DEFAULT;
  }
}

function notifySplitListeners(next: number): void {
  splitListeners.forEach((listener) => listener(next));
}

if (typeof addEventListener !== "undefined") {
  addEventListener("storage", (e: StorageEvent) => {
    if (e.key === TASKS_SPLIT_WIDTH_KEY || e.key === null) {
      notifySplitListeners(readStoredTasksSplitWidth());
    }
  });
}

export interface TasksSplitWidthOptions {
  containerRef: RefObject<HTMLElement | null>;
  observeKey?: unknown;
}

export function useTasksSplitWidth({
  containerRef,
  observeKey,
}: TasksSplitWidthOptions): ResizableTreeWidth {
  const pane = useResizableTreeWidth({
    storageKey: TASKS_SPLIT_WIDTH_KEY,
    defaultWidth: TASKS_SPLIT_DEFAULT,
    minWidth: TASKS_SPLIT_MIN,
    maxWidth: TASKS_SPLIT_MAX,
    minViewerWidth: TASKS_SPLIT_RIGHT_MIN,
    containerRef,
    observeKey,
  });

  const { setWidth: rawSetWidth, commitWidth: rawCommitWidth, resetWidth: rawResetWidth, min, max } = pane;

  useEffect(() => {
    const sync = (next: number) => rawSetWidth(next);
    splitListeners.add(sync);
    return () => {
      splitListeners.delete(sync);
    };
  }, [rawSetWidth]);

  // Re-sync from storage whenever the split layout mounts or toggles active so switching
  // between Workspace and List never jumps even if the inactive view stayed mounted.
  useEffect(() => {
    rawSetWidth(readStoredTasksSplitWidth());
  }, [observeKey, rawSetWidth]);

  const commitWidth = useCallback(
    (next: number) => {
      rawCommitWidth(next);
      notifySplitListeners(clampTasksSplitWidth(next, min, max));
    },
    [rawCommitWidth, min, max],
  );

  const resetWidth = useCallback(() => {
    rawResetWidth();
    notifySplitListeners(TASKS_SPLIT_DEFAULT);
  }, [rawResetWidth]);

  return {
    width: pane.width,
    min,
    max,
    setWidth: rawSetWidth,
    commitWidth,
    resetWidth,
  };
}
