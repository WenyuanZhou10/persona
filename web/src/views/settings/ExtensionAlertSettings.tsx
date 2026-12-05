// Settings › Notifications › Extension alerts (#13402): one owner-wide switch per alert category an installed
// extension declares with `contributes.notification_categories[]`. The section is a thin view over the server list
// (lib/extension-alerts.ts, generated wire types): it appears only when the hub announces `extension_notify_categories`
// and the list is non-empty, so an older hub or a manager without the route shows nothing. Each switch is the existing
// contribution mute (`PUT .../contributions/notification_categories/<id>`), which holds for every device; the change
// shows at once and goes back with a message if the hub refuses. A category the server marks `can_disable: false`
// (for example a read-only hub.json extension) and a read-only view session cannot flip a switch, the same editability
// rule the extension page's contribution switches use.
//
// Credential isolation: the list and every toggle belong to the credential generation that loaded them (the login
// token / pairing epoch, including another tab replacing the token). On a generation change the loaded rows are hidden
// in the same render, the previous list read is aborted and its late answer fenced out, pending switch state is cleared,
// and the list is read again under the new credential. A write started under the old generation is fenced too: its late
// success or failure never optimistically mutates, reverts or toasts into the replacement login, so a retained old
// category can never be applied through the new credential. This is the same mounted-control rule
// NotificationConsumers follows (NotificationConsumers.credential.test.tsx, docs/web/web.md "Notification settings").
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { credentialOwner, errorText, isAbort, subscribeCredentialOwner } from "../../lib/api";
import { getState, hubHas, useStore } from "../../lib/store";
import type { ExtensionAlertCategory } from "../../lib/extension-notifications-wire";
import { loadAlertCategories, setAlertCategory, EXTENSION_NOTIFY_CATEGORIES_FEATURE } from "../../lib/extension-alerts";
import { toast } from "../../ui/atoms";
import { Group, Row, Switch } from "./SettingsParts";

function categoryKey(c: Pick<ExtensionAlertCategory, "extension" | "id">): string {
  return `${c.extension}/${c.id}`;
}

function sameCategory(a: ExtensionAlertCategory, b: Pick<ExtensionAlertCategory, "extension" | "id">): boolean {
  return a.extension === b.extension && a.id === b.id;
}

/** The categories loaded for one credential generation. `gen` is the opaque `credentialOwner()` value. */
type LoadedCategories = { gen: string; categories: ExtensionAlertCategory[] };

export function ExtensionAlertSettings() {
  // Subscribe so the section appears as soon as the hello's features arrive; the gate reads the same state the rest
  // of Settings uses (hubHas(getState().features, …)).
  const features = useStore((s) => s.features);
  const readOnlySession = useStore((s) => s.readOnlySession);
  const featureOn = hubHas(features, EXTENSION_NOTIFY_CATEGORIES_FEATURE);
  // The current credential generation; a token replacement (sign-in/out or another tab) changes this snapshot and
  // immediately hides rows loaded for an older generation (the derived `categories` below).
  const credential = useSyncExternalStore(subscribeCredentialOwner, credentialOwner);
  const credentialRef = useRef(credential);
  credentialRef.current = credential;
  const [loaded, setLoaded] = useState<LoadedCategories | null>(null);
  const [pending, setPending] = useState<ReadonlySet<string>>(new Set());

  useEffect(() => {
    if (!featureOn) {
      setLoaded(null);
      setPending(new Set());
      return;
    }
    const gen = credential;
    // Drop the previous generation's pending switches; the rows themselves are hidden by the generation compare
    // during render, and the old read is aborted by this cleanup.
    setPending(new Set());
    const controller = new AbortController();
    let alive = true;
    void loadAlertCategories(controller.signal).then((list) => {
      // Fence the answer: an aborted/superseded read (or a credential replacement) must not publish its categories.
      if (!alive || credentialRef.current !== gen) return;
      setLoaded({ gen, categories: list ?? [] });
    }).catch(() => {
      // loadAlertCategories maps every failure to null; keep the fence here for a rejected mock/transport.
    });
    return () => {
      alive = false;
      controller.abort();
    };
  }, [featureOn, credential]);

  // Only the list loaded for the CURRENT credential may render or be toggled; a replacement hides stale rows at once.
  const categories = loaded && loaded.gen === credential ? loaded.categories : null;

  if (!featureOn || !categories || categories.length === 0) return null;

  const deviceCanEdit = !readOnlySession && !getState().readOnlySession;

  const toggle = async (category: ExtensionAlertCategory, on: boolean) => {
    const gen = credentialRef.current;
    const key = categoryKey(category);
    // Optimistic: the switch follows the click before the PUT answers (principle 7, fast feedback). The update is
    // gated to the generation that owns the rows this click came from.
    setLoaded((current) =>
      current && current.gen === gen
        ? { ...current, categories: current.categories.map((row) => (sameCategory(row, category) ? { ...row, enabled: on } : row)) }
        : current,
    );
    setPending((keys) => new Set(keys).add(key));
    try {
      await setAlertCategory(category, on);
    } catch (e) {
      // A credential replacement retired this write: its late result belongs to the old login and must not touch the
      // new generation's rows, revert the optimistic value or show a toast.
      if (credentialRef.current !== gen) return;
      if (isAbort(e)) return;
      setLoaded((current) =>
        current && current.gen === gen
          ? { ...current, categories: current.categories.map((row) => (sameCategory(row, category) ? { ...row, enabled: !on } : row)) }
          : current,
      );
      toast(t("settings-notifications.extension_alerts_failed", { error: errorText(e) }), "error");
    } finally {
      if (credentialRef.current === gen) {
        setPending((keys) => {
          const next = new Set(keys);
          next.delete(key);
          return next;
        });
      }
    }
  };

  const title = t("settings-notifications.extension_alerts_title");
  return (
    <Group anchor="extension-alerts" title={title} footer={t("settings-notifications.extension_alerts_footer")}>
      {categories.map((category) => {
        const key = categoryKey(category);
        const disabled = !category.can_disable || !deviceCanEdit || pending.has(key);
        return (
          <Row key={key} label={category.title} hint={category.extension_name}>
            <Switch
              label={category.title}
              on={category.enabled}
              disabled={disabled}
              onChange={(on) => void toggle(category, on)}
            />
          </Row>
        );
      })}
    </Group>
  );
}
