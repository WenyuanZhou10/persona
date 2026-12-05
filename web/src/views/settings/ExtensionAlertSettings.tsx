// Settings › Notifications › Extension alerts (#13402): one owner-wide switch per alert category an installed
// extension declares with `contributes.notification_categories[]`. The section is a thin view over the server list
// (lib/extension-alerts.ts, generated wire types): it appears only when the hub announces `extension_notify_categories`
// and the list is non-empty, so an older hub or a manager without the route shows nothing. Each switch is the existing
// contribution mute (`PUT .../contributions/notification_categories/<id>`), which holds for every device; the change
// shows at once and goes back with a message if the hub refuses. A category the server marks `can_disable: false`
// (for example a read-only hub.json extension) and a read-only view session cannot flip a switch, the same editability
// rule the extension page's contribution switches use.
import { useEffect, useState } from "react";
import { t } from "../../i18n";
import { errorText, isAbort } from "../../lib/api";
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

export function ExtensionAlertSettings() {
  // Subscribe so the section appears as soon as the hello's features arrive; the gate reads the same state the rest
  // of Settings uses (hubHas(getState().features, …)).
  const features = useStore((s) => s.features);
  const readOnlySession = useStore((s) => s.readOnlySession);
  const featureOn = hubHas(features, EXTENSION_NOTIFY_CATEGORIES_FEATURE);
  const [categories, setCategories] = useState<ExtensionAlertCategory[] | null>(null);
  const [pending, setPending] = useState<ReadonlySet<string>>(new Set());

  useEffect(() => {
    if (!featureOn) {
      setCategories(null);
      return;
    }
    let alive = true;
    void loadAlertCategories().then((list) => {
      if (alive) setCategories(list ?? []);
    });
    return () => {
      alive = false;
    };
  }, [featureOn]);

  if (!featureOn || !categories || categories.length === 0) return null;

  const deviceCanEdit = !readOnlySession && !getState().readOnlySession;

  const toggle = async (category: ExtensionAlertCategory, on: boolean) => {
    const key = categoryKey(category);
    // Optimistic: the switch follows the click before the PUT answers (principle 7, fast feedback).
    setCategories((rows) => rows?.map((row) => (sameCategory(row, category) ? { ...row, enabled: on } : row)) ?? rows);
    setPending((keys) => new Set(keys).add(key));
    try {
      await setAlertCategory(category, on);
    } catch (e) {
      if (isAbort(e)) return;
      setCategories((rows) => rows?.map((row) => (sameCategory(row, category) ? { ...row, enabled: !on } : row)) ?? rows);
      toast(t("settings-notifications.extension_alerts_failed", { error: errorText(e) }), "error");
    } finally {
      setPending((keys) => {
        const next = new Set(keys);
        next.delete(key);
        return next;
      });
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
