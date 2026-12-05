import { BASE } from "../../lib/base";
import { integrationHref } from "../../lib/settings-href";
import { decodeIntegrationsRoute, isIntegrationTab } from "./integrations/compat/legacy-routes";
import { MODELS_VIEW_PARAM, requestedModelsPage } from "./models-pages";
import { itemIsPage, settingsAt, settingsHref, type Tab } from "./nav";

// Separate hubs served under different proxy prefixes on the same origin.
const STORAGE_KEY = `persona.settings.lastPage${BASE ? `:${BASE}` : ""}`;

export type LastSettingsPage = {
  href: string;
  tab: Tab;
  // Present for items that follow the current assistant. Null means the default was picked.
  manager?: string | null;
};

function isSourcePageState(state: string): boolean {
  try {
    // Legacy Inbox Sources uses the same query key as OAuth. Its page state is a JSON object.
    const value = JSON.parse(state) as { p?: unknown; ext?: unknown; c?: unknown } | null;
    return typeof value?.p === "string" || typeof value?.ext === "string" || typeof value?.c === "string";
  } catch {
    return false;
  }
}

/** Build an allowlisted href from a settled Settings location. The fragment only scrolls the page. */
export function sanitizeSettingsDestination(path: string, search: string, hash = "") {
  if (path !== "/settings" && path !== "/settings/") return null;
  const { tab, sub } = settingsAt(search);
  if (!tab) return null;
  const query = new URLSearchParams(search);
  if (isIntegrationTab(tab)) {
    const replay = new URLSearchParams();
    for (const key of ["manager", "filter", "flow", "integration"]) {
      for (const value of query.getAll(key)) replay.append(key, value);
    }
    const oauthReturn = query.has("code") || query.has("error");
    const route = decodeIntegrationsRoute(tab, oauthReturn && tab === "sources" ? null : sub, replay);
    if (route.view.kind === "unavailable") return null;
    // Reopening Settings follows the current assistant, including when v1 stored an owned link.
    const owned = route.scope.kind === "owned";
    const source = route.view.kind === "source" ? route.view.state : undefined;
    // A live legacy redirect may already have copied the state into the integration parameter.
    const discardSource = source !== undefined && (oauthReturn || !isSourcePageState(source));
    const { view, filter } = owned ? decodeIntegrationsRoute(tab, null)
      : discardSource ? decodeIntegrationsRoute("sources", null, replay) : route;
    return {
      href: integrationHref(view, undefined, filter),
      tab: "integrations" as const,
      followsAssistant: !owned && !!sub && view.kind !== "list" && view.kind !== "data-flow",
    };
  }
  const owner = tab === "hub" ? query.get("manager") : undefined;
  const href = settingsHref(tab, itemIsPage(tab) ? sub : null, true, owner);
  // Settings › Models is pages (models-pages.ts): the page stays, named, even where only the open use (dropped above,
  // so its dialog does not reopen) or a section's anchor (not stored) said which it was.
  const modelsPage = tab === "models" ? requestedModelsPage(search, hash, sub) : null;
  return {
    href: modelsPage ? `${href}&${MODELS_VIEW_PARAM}=${modelsPage}` : href,
    tab,
    followsAssistant: false,
  };
}

export function readLastSettingsPage(): LastSettingsPage | null {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(STORAGE_KEY) ?? "null");
    if (!value || typeof value !== "object") return null;
    const { v, href, manager } = value as Record<string, unknown>;
    if (v !== 1 || typeof href !== "string") return null;
    if (manager !== undefined && manager !== null && (typeof manager !== "string" || !manager)) return null;
    // Match the literal relative path before parsing. URL normalization could accept a different path or origin.
    const parts = /^(\/settings\/?)(\?[^#]*)/.exec(href);
    if (!parts) return null;
    const destination = sanitizeSettingsDestination(parts[1]!, parts[2]!);
    if (!destination || (destination.followsAssistant && manager === undefined)) return null;
    return { href: destination.href, tab: destination.tab, manager: destination.followsAssistant ? manager : undefined };
  } catch {
    return null;
  }
}

export function lastSettingsHref(page: LastSettingsPage, picked: string | null): string {
  if (page.manager !== undefined && page.manager !== picked) return settingsHref(page.tab, null, true);
  return page.href;
}

export function writeLastSettingsPage(path: string, search: string, picked: string | null, hash = "") {
  const page = sanitizeSettingsDestination(path, search, hash);
  if (!page) return;
  try {
    const manager = page.followsAssistant ? picked : undefined;
    localStorage.setItem(STORAGE_KEY, JSON.stringify({ v: 1, href: page.href, manager }));
  } catch {
    // The current page still works when storage is unavailable.
  }
}

export function clearLastSettingsPage() {
  try {
    localStorage.removeItem(STORAGE_KEY);
  } catch {
    // The category list still works when storage is unavailable.
  }
}
