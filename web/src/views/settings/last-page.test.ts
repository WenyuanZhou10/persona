// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  clearLastSettingsPage,
  lastSettingsHref,
  readLastSettingsPage,
  sanitizeSettingsDestination,
  writeLastSettingsPage,
} from "./last-page";

const key = "persona.settings.lastPage";

function sanitized(url: string): string | null {
  const { pathname, search } = new URL(url, location.origin);
  return sanitizeSettingsDestination(pathname, search)?.href ?? null;
}

describe("remembered Settings destinations", () => {
  beforeEach(() => localStorage.removeItem(key));
  afterEach(() => vi.restoreAllMocks());

  it("keeps the Models page a section's anchor opened, without the anchor (#18442)", () => {
    expect(sanitizeSettingsDestination("/settings", "?tab=models", "#settings-runtimes")?.href).toBe("/settings?tab=models&view=computers");
  });

  it.each([
    ["/settings/?tab=persona#repositories", "/settings?tab=persona"],
    // Models keeps its page (#18442): the use's page without its dialog, the providers' page without the wizard
    ["/settings?tab=models&purpose=agent.triage#settings-model-config", "/settings?tab=models&view=uses"],
    ["/settings?tab=models&launcher=example&add=1", "/settings?tab=models&view=connections"],
    ["/settings?tab=models&view=computers", "/settings?tab=models&view=computers"],
    ["/settings?tab=models&view=elsewhere", "/settings?tab=models"],
    ["/settings?tab=models", "/settings?tab=models"],
    ["/settings?tab=hub&page=recovery&manager=work", "/settings?tab=hub&page=recovery&manager=work"],
    ["/settings?tab=hub&page=unknown", "/settings?tab=hub"],
    ["/settings?tab=extensions&extension=example&set=proposal&startSignIn=example&code=code&state=nonce#auth",
      "/settings?tab=integrations&integration=ext%3Aexample"],
    ["/settings?tab=integrations&integration=extension%3Aexample&filter=tools&set=proposal#account",
      "/settings?tab=integrations&integration=ext%3Aexample&filter=tools"],
    ["/settings?tab=integrations&integration=-sources&flow=rules&filter=data",
      "/settings?tab=integrations&integration=-sources&filter=data&flow=rules"],
    ["/settings?tab=channels&channel=feishu", "/settings?tab=integrations&integration=builtin%3Afeishu-bot"],
    ["/settings?tab=connectors&connector=imessage&integration=builtin%3Aimessage",
      "/settings?tab=integrations&integration=builtin%3Aimessage"],
    ["/settings?tab=sources&state=%7B%22p%22%3A%22source%22%2C%22id%22%3A%22example%22%7D",
      "/settings?tab=integrations&integration=-sources%2F%257B%2522p%2522%253A%2522source%2522%252C%2522id%2522%253A%2522example%2522%257D"],
    ["/settings?tab=sources&state=%7B%22ext%22%3A%22example%22%7D",
      "/settings?tab=integrations&integration=-sources%2F%257B%2522ext%2522%253A%2522example%2522%257D"],
    ["/settings?tab=sources&code=code&state=nonce", "/settings?tab=integrations&integration=-sources"],
    ["/settings?code=code&tab=integrations&integration=-sources%2Fnonce", "/settings?tab=integrations&integration=-sources"],
    ["/settings?tab=sources&code=code&state=%7B%22ext%22%3A%22example%22%7D#inbox-todo-forward",
      "/settings?tab=integrations&integration=-sources"],
  ])("keeps the page from %s", (url, expected) => {
    expect(sanitized(url)).toBe(expected);
    expect(sanitized(expected)).toBe(expected);
  });

  it.each([
    "/settings", "/settings?tab=unknown", "/todos?tab=hub", "/settings/unknown?tab=hub",
    "/settings?tab=extensions&extension=example%40other&manager=work",
  ])("rejects %s as a remembered page", (url) => {
    expect(sanitized(url)).toBeNull();
  });

  it("returns an unowned item only for the assistant that opened it", () => {
    writeLastSettingsPage("/settings", "?tab=extensions&extension=example", null);
    expect(JSON.parse(localStorage.getItem(key)!)).toEqual({
      v: 1, href: "/settings?tab=integrations&integration=ext%3Aexample", manager: null,
    });
    const page = readLastSettingsPage()!;
    expect(lastSettingsHref(page, null)).toBe("/settings?tab=integrations&integration=ext%3Aexample");
    expect(lastSettingsHref(page, "work")).toBe("/settings?tab=integrations");

    writeLastSettingsPage("/settings", "?tab=integrations&integration=ext%3Aexample", "work");
    expect(lastSettingsHref(readLastSettingsPage()!, null)).toBe("/settings?tab=integrations");
  });

  it.each([
    ["?tab=extensions&extension=example%40work", "/settings?tab=integrations"],
    ["?tab=integrations&integration=ext%3Aexample&manager=work&filter=tools", "/settings?tab=integrations"],
    ["?tab=connectors&manager=work", "/settings?tab=integrations&filter=data"],
    ["?tab=sources&manager=work", "/settings?tab=integrations&integration=-sources"],
  ])("remembers only the category from an owned address %s", (search, expected) => {
    // Older clients saved these addresses without a storage-level manager.
    localStorage.setItem(key, JSON.stringify({ v: 1, href: `/settings${search}` }));
    expect(lastSettingsHref(readLastSettingsPage()!, "research")).toBe(expected);

    writeLastSettingsPage("/settings", search, "work");
    expect(JSON.parse(localStorage.getItem(key)!)).toEqual({ v: 1, href: expected });
    expect(lastSettingsHref(readLastSettingsPage()!, "research")).toBe(expected);
  });

  it.each([
    ["?tab=hub&page=recovery", "/settings?tab=hub&page=recovery"],
    ["?tab=hub&page=recovery&manager=work", "/settings?tab=hub&page=recovery&manager=work"],
    ["?tab=persona", "/settings?tab=persona"],
  ])("keeps %s when the current assistant changes", (search, expected) => {
    writeLastSettingsPage("/settings", search, "work");
    expect(lastSettingsHref(readLastSettingsPage()!, null)).toBe(expected);
  });

  it.each([
    "{",
    "null",
    '{"v":2,"href":"/settings?tab=hub"}',
    '{"v":1,"href":42}',
    '{"v":1,"href":"/settings?tab=hub","manager":42}',
    '{"v":1,"href":"/settings?tab=extensions&extension=example"}',
    '{"v":1,"href":"https://example.com/settings?tab=hub"}',
    '{"v":1,"href":"//example.com/settings?tab=hub"}',
    '{"v":1,"href":"/other/../settings?tab=hub"}',
    '{"v":1,"href":"javascript:example"}',
    '{"v":1,"href":"/settings?tab=unknown"}',
    '{"v":1,"href":"/settings?tab=extensions&extension=example%40other&manager=work"}',
  ])("ignores invalid storage %s", (raw) => {
    localStorage.setItem(key, raw);
    expect(readLastSettingsPage()).toBeNull();
  });

  it("sanitizes a stored href again and can clear it", () => {
    localStorage.setItem(key, JSON.stringify({
      v: 1,
      href: "/settings?tab=extensions&extension=example&set=proposal&startSignIn=example#auth",
      manager: null,
    }));
    expect(lastSettingsHref(readLastSettingsPage()!, null)).toBe("/settings?tab=integrations&integration=ext%3Aexample");
    clearLastSettingsPage();
    expect(readLastSettingsPage()).toBeNull();
  });

  it("treats denied storage as empty and keeps writes and deletes best-effort", () => {
    for (const method of ["getItem", "setItem", "removeItem"] as const) {
      vi.spyOn(Storage.prototype, method).mockImplementation(() => {
        throw new DOMException("Storage unavailable", "SecurityError");
      });
    }
    expect(readLastSettingsPage()).toBeNull();
    expect(() => writeLastSettingsPage("/settings", "?tab=hub", null)).not.toThrow();
    expect(() => clearLastSettingsPage()).not.toThrow();
  });
});
