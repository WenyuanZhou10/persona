// Settings › Labs: expand the main chat's tasks in the wide sidebar (#22401). Off by default, stored in this browser.
import { t } from "../i18n";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource, type ConfigurationUpdate } from "./configuration/contract";
import { sidebarMainTasks, subscribeSidebarMainTasks, writeSidebarMainTasks } from "./labs";

export const SIDEBAR_MAIN_TASKS_ID = "sidebar-main-tasks";
const FIELD = "main_tasks";

function document_(): ConfigurationDocument {
  const on = sidebarMainTasks();
  return {
    schema_version: CONFIGURATION_VERSION,
    id: SIDEBAR_MAIN_TASKS_ID,
    revision: String(on),
    title: t("settings-labs.area_sidebar"),
    groups: [{ id: "sidebar", title: t("settings-labs.trial"), fields: [{
      id: FIELD, kind: "toggle", default: false,
      title: t("settings-labs.sidebar_main_tasks_title"), description: t("settings-labs.sidebar_main_tasks_hint"),
      details: [
        { title: t("settings-labs.scope"), description: t("settings-labs.scope_browser") },
        { title: t("settings-labs.activation"), description: t("settings-labs.sidebar_main_tasks_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.sidebar_main_tasks_rollback") },
      ],
    }] }],
    values: { [FIELD]: on },
  };
}

export function sidebarMainTasksLabsSource(): ConfigurationSource {
  return {
    key: `labs:${SIDEBAR_MAIN_TASKS_ID}`,
    read: async () => document_(),
    update: async (u: ConfigurationUpdate) => {
      const refused = checkUpdate(document_(), u);
      if (refused) throw refused;
      const next = u.reset?.includes(FIELD) ? false : u.changes?.[FIELD] === true;
      if (!writeSidebarMainTasks(next)) throw new ConfigurationError("storage_failed", t("settings-labs.save_failed"));
      return document_();
    },
    subscribe: subscribeSidebarMainTasks,
  };
}
