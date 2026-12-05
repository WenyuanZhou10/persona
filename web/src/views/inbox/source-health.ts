import { useEffect, useMemo, useState } from "react";
import { t } from "../../i18n";
import type { MailAccount } from "../../lib/agent-settings";
import { getToken } from "../../lib/api";
import { isEnabled, listConnectors, storesData } from "../../lib/connectors";
import { readIntegrationsCatalog, supportsIntegrationsProjection } from "../../lib/integrations-projection";
import { INTEGRATION_SUBSCRIPTION_ALERT_STATES } from "../../lib/integrations-projection-wire";
import { useMailboxEnabled } from "../../lib/mail";
import { useShownManager } from "../../lib/manager-choice";
import { ownedAssistant, type ScopedAssistantClient } from "../../lib/scoped-assistant-api";
import type { SourcesGraph } from "../../lib/sources-graph";
import { onHubEvent, useLarkOn, useStore } from "../../lib/store";
import { isSubscriptionAlertState, listSubscriptions, subscriptionSourceState, useInboxSourcesGraphShown, useInboxSourcesShown, useSubscriptionsShown } from "../../lib/subscriptions";
import { documentPage, latestRequest, visiblePoll } from "../../lib/visible-poll";
import { integrationHref, type IntegrationView } from "../../lib/settings-href";
import type { LarkGatewaySummary } from "../settings/integrations/catalog";
import { projectedIntegrationView } from "../settings/integrations/projectedCatalog";
import { useScopedAssistant } from "../settings/integrations/useScopedAssistant";

interface SourceProblem {
  name: string;
  view: IntegrationView;
}

function connectorView(id: string, extension?: string): IntegrationView {
  if (extension) return { kind: "extension", id: extension };
  if (id === "mail" || id === "lark") return { kind: "builtin", id };
  return { kind: "connector", id };
}

/** Inbox Sources already decides which built-ins are active and whether their last pull worked. */
async function sourceGraphProblems(client: ScopedAssistantClient): Promise<SourceProblem[]> {
  const graph = await client.request<SourcesGraph>("/subscriptions/-/graph");
  return graph.sources.flatMap((source) => {
    if (source.kind !== "builtin" || source.reading !== false || !source.to.length || !source.id.startsWith("b.")) return [];
    const read = graph.reads.find((read) => read.id === source.read);
    const extension = graph.extensions.find((ext) => ext.id === read?.extension)?.extension;
    return [{ name: source.name, view: connectorView(source.id.slice(2), extension) }];
  });
}

async function legacyConnectorProblems(client: ScopedAssistantClient): Promise<SourceProblem[]> {
  const list = await listConnectors(true, client);
  return list.filter((c) => storesData(c) && isEnabled(c) && (c.inbox !== false || c.archive === true) &&
    ["not_signed_in", "no_permission", "error"].includes(c.status)).map((c) => ({ name: c.name, view: connectorView(c.id) }));
}

async function subscriptionAndServiceProblems(client: ScopedAssistantClient, projection: boolean): Promise<SourceProblem[]> {
  if (!projection) {
    const subscriptions = await listSubscriptions(undefined, client);
    return subscriptions.filter((sub) => (sub.to_inbox || sub.to_kb) && isSubscriptionAlertState(sub.state)).map((sub) => ({
      name: sub.label || sub.source_name,
      view: sub.state === "not_connected" && sub.connector
        ? connectorView(sub.connector, sub.extension)
        : { kind: "source", state: subscriptionSourceState(sub.id) },
    }));
  }
  const { items, availability } = await readIntegrationsCatalog(client);
  if (availability.some(({ source, availability }) => source === "subscriptions" && availability.reason === "read_failed")) {
    throw new Error("Subscription health unavailable");
  }
  const services = items.filter(({ ref, availability }) =>
    ref.kind === "service" && availability.state === "unavailable" &&
    (availability.reason === "not_connected" || availability.reason === "runtime_error"));
  // The catalog owns grouping and severity. Link to the same owning integration that carries its alert in Settings.
  const alerts = INTEGRATION_SUBSCRIPTION_ALERT_STATES.flatMap((state) =>
    items.filter(({ subscription_alert }) => subscription_alert?.state === state));
  return [...services, ...alerts].map(({ ref, name, subscription_alert }) => ({
    name: name || subscription_alert?.label || "", view: projectedIntegrationView(ref),
  }));
}

const HEALTH_READS = ["sources", "mail", "lark", "connectors", "subscriptions"] as const;
type HealthRead = typeof HEALTH_READS[number];
type Health = Partial<Record<HealthRead, SourceProblem[]>>;
const HEALTH_REFRESH_MS = 30_000;
const HEALTH_PUSH_DELAY_MS = 1_000;

export function useInboxSourceIssues(): { href: string; name: string }[] {
  const manager = useShownManager();
  const { client, routing, roster } = useScopedAssistant(ownedAssistant(manager), "integrations", "");
  const graph = useInboxSourcesGraphShown();
  const projection = supportsIntegrationsProjection(roster, manager);
  const sources = useInboxSourcesShown();
  const subscriptions = useSubscriptionsShown();
  const connectors = useStore((s) => s.features.includes("connectors"));
  const mail = useMailboxEnabled();
  const lark = useLarkOn();
  const scope = JSON.stringify([client.key, graph, projection, sources, subscriptions, connectors, mail, lark]);
  const [snapshot, setSnapshot] = useState<{ scope: string; health: Health }>();

  useEffect(() => {
    if (!getToken()) return;
    const reader = (kind: HealthRead, read: () => Promise<SourceProblem[]>) => {
      const request = latestRequest((problems: SourceProblem[]) => {
        setSnapshot((previous) => ({
          scope, health: { ...(previous?.scope === scope ? previous.health : {}), [kind]: problems },
        }));
      }, () => {});
      return { refresh: () => void request.run(read), dispose: request.dispose };
    };
    const reads: ReturnType<typeof reader>[] = [];
    if (graph) reads.push(reader("sources", () => sourceGraphProblems(client)));
    else {
      if (connectors) reads.push(reader("connectors", () => legacyConnectorProblems(client)));
      if (mail) reads.push(reader("mail", async () => {
        const { accounts } = await client.request<{ accounts?: MailAccount[] }>("/mail/accounts");
        return accounts?.some((a) => a.status === "error") ? [{ name: t("settings-connectors.mail"), view: connectorView("mail") }] : [];
      }));
      if (lark) reads.push(reader("lark", async () => {
        const { configured, connected } = await client.request<LarkGatewaySummary>("/lark/status");
        return configured && !connected ? [{ name: t("settings-connectors.lark"), view: connectorView("lark") }] : [];
      }));
    }
    if (projection || subscriptions || sources) reads.push(reader("subscriptions", () => subscriptionAndServiceProblems(client, projection)));
    if (!reads.length) return;
    const refresh = () => reads.forEach((read) => read.refresh());
    const stopPoll = visiblePoll(refresh, HEALTH_REFRESH_MS, documentPage);
    let timer: ReturnType<typeof setTimeout> | undefined;
    const refreshSoon = () => {
      if (timer !== undefined || !documentPage.visible()) return;
      timer = setTimeout(() => {
        timer = undefined;
        if (documentPage.visible()) refresh();
      }, HEALTH_PUSH_DELAY_MS);
    };
    const stops = ["hello", "inbox", "subscription", "extension_auth"].map((event) => onHubEvent(event, refreshSoon));
    return () => {
      stopPoll();
      stops.forEach((stop) => stop());
      clearTimeout(timer);
      reads.forEach((read) => read.dispose());
    };
  }, [client, routing, scope, graph, projection, sources, subscriptions, connectors, mail, lark]);

  return useMemo(() => {
    if (snapshot?.scope !== scope) return [];
    const { health } = snapshot;
    const problems = new Map<string, string>();
    for (const { name, view } of HEALTH_READS.flatMap((kind) => health[kind] ?? [])) {
      const href = integrationHref(view, manager);
      if (!problems.has(href)) problems.set(href, name);
    }
    return [...problems].map(([href, name]) => ({ href, name }));
  }, [snapshot, manager, scope]);
}
