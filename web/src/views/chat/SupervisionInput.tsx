import { useMemo, type ReactNode } from "react";
import { t } from "../../i18n";
import { useDirectionName } from "../../lib/direction-names";
import { injectedOf } from "../../lib/injected";
import { clickLink } from "../../lib/links";
import { sameManager, useLinkManager } from "../../lib/manager-choice";
import { href, onLinkClick, type Route } from "../../lib/router";
import { useStore } from "../../lib/store";
import { withoutCutMark } from "../../lib/tool-detail";
import type { Item, Machine } from "../../lib/types";
import { Markdown } from "../../ui/Markdown";
import { Pill } from "../../ui/atoms";
import { useFullText } from "./FullText";
import { Thumb } from "./Steps";
import { parseSupervisionPrompt, type SupervisionTask } from "./supervision-prompt";

const SIGNALS = new Set([
  "all_stopped", "ask", "check", "decision_reply", "estimate_due", "failed", "idle", "inbox",
  "interrupted", "needs_you", "no_progress", "orphaned", "overdue", "park_decided", "parked_due",
  "parked_summary", "pr_conflict", "pr_event", "pr_merged", "report", "review", "review_nudge",
  "stalled", "started", "stuck", "timed_out", "todo_ready", "unjudged",
]);

function triggerLabel(task: SupervisionTask): string {
  if (task.estimatedMinutes !== undefined) return t("chat-supervision.estimate_due_minutes", { minutes: task.estimatedMinutes });
  const signal = SIGNALS.has(task.signal) ? task.signal : "unknown";
  return t(`chat-supervision.signal_${signal}`);
}

const FALLBACK_ORIGIN = /^Agent System Context Initialization$/i;

function displayOrigin(name: string | undefined, id: string): string | undefined {
  const title = name?.trim();
  return title && !FALLBACK_ORIGIN.test(title) && title !== id && title !== id.slice(0, 8) ? title : undefined;
}

const currentHubURL = (route: Route) => new URL(href(route), location.origin).href;
const LINK_STYLE = "text-accent-ink underline underline-offset-2 [overflow-wrap:anywhere]";

function SummaryLink({ url, children }: { url?: string; children: ReactNode }) {
  const manager = useLinkManager();
  if (!url) return children;
  return <a className={LINK_STYLE} href={url} target="_blank" rel="noopener noreferrer" onClick={(e) => clickLink(e, url, undefined, manager)}>{children}</a>;
}

function matchingMachines(machines: Machine[], name: string | undefined, manager: string | undefined): Machine[] {
  if (!name) return [];
  return machines.filter((m) => sameManager(m.manager, manager) && (m.id === name || m.name === name));
}

function TaskSummary({ task }: { task: SupervisionTask }) {
  const manager = useLinkManager();
  const machines = useStore((s) => s.machines);
  const agents = useStore((s) => s.todos.find((todo) => todo.id === task.id && sameManager(todo.manager, manager))?.agents);
  const direction = useDirectionName(task.origin?.id ?? "");
  const origin = task.origin;
  const sourceName = origin && (displayOrigin(direction, origin.id) ?? displayOrigin(origin.title, origin.id));
  const sourceURL = origin && (origin.url ?? currentHubURL({ name: "persona", sid: origin.id, manager }));
  const taskURL = task.url ?? (task.id ? currentHubURL({ name: "todos", id: task.id, manager }) : undefined);

  const computers = matchingMachines(machines, task.machine, manager);
  const session = task.session;
  const linked = session ? agents?.filter((a) =>
    (a.session_id === session || (session.length >= 8 && a.session_id.startsWith(session))) &&
    (!computers.length || computers.some((m) => m.id === a.machine_id))) : undefined;
  const agent = linked?.length === 1 ? linked[0] : undefined;
  const computer = agent ? machines.find((m) => m.id === agent.machine_id) : computers.length === 1 ? computers[0] : undefined;
  const mid = agent?.machine_id ?? computer?.id;
  const route: Route | undefined = mid && session ? { name: "session", mid, sid: agent?.session_id ?? session } : undefined;
  const machine = computer?.name ?? task.machine;

  return (
    <section className="flex min-w-0 flex-col gap-3 rounded-card bg-inset p-3" data-supervision-task>
      <div className="flex min-w-0 flex-col gap-1">
        <header className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <h3 className="min-w-0 font-semibold text-ink [overflow-wrap:anywhere]"><SummaryLink url={taskURL}>{task.title}</SummaryLink></h3>
          <Pill tone="accent" wrap>{triggerLabel(task)}</Pill>
        </header>
        {(machine || route || sourceURL) && (
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[length:var(--chat-secondary)] text-ink-2 [overflow-wrap:anywhere]">
            {machine && <span>{machine}</span>}
            {route && <a className={LINK_STYLE} href={href(route)} onClick={(e) => onLinkClick(e, route)}>{t("chat-supervision.agent_session")}</a>}
            {sourceURL && <SummaryLink url={sourceURL}>{sourceName ? t("chat-messages.from", { name: sourceName }) : t("chat-supervision.source")}</SummaryLink>}
          </div>
        )}
      </div>
      {task.sections.map(({ kind, text }, i) => (
        <div className="min-w-0 [overflow-wrap:anywhere]" key={i} data-supervision-section={kind}>
          <p className="mb-1 text-[length:var(--chat-secondary)] font-medium text-ink-2">{t(`chat-supervision.section_${kind}`)}</p>
          <Markdown text={text} small compact lineBreaks />
        </div>
      ))}
    </section>
  );
}

function TraceText({ item, mid, sid }: { item: Item; mid: string; sid: string }) {
  const full = useFullText(item, mid, sid);
  const tasks = useMemo(() => {
    if (injectedOf(item)?.state !== "supervise") return undefined;
    const text = item.text ?? "";
    return parseSupervisionPrompt(item.full_size ? withoutCutMark(text) : text);
  }, [item]);
  const raw = <>
    <pre className="rounded-card bg-inset p-3 text-[length:var(--chat-secondary)] whitespace-pre-wrap text-ink-2 [overflow-wrap:anywhere]">{full.text}</pre>
    {full.more}
  </>;
  return (
    <div className="flex min-w-0 flex-col gap-1" data-items={item.id}>
      {tasks ? <>
        <div className="flex min-w-0 flex-col gap-2" data-supervision-summary>
          {tasks.map((task, i) => <TaskSummary key={i} task={task} />)}
        </div>
        <details data-supervision-raw onToggle={(e) => {
          if (e.currentTarget.open && item.full_size && !full.loaded) void full.getText().catch(() => {});
        }}>
          <summary className="touch-hit w-fit cursor-pointer rounded-control py-2 text-[length:var(--chat-secondary)] text-ink-2">
            {t("chat-supervision.raw")}
          </summary>
          {raw}
        </details>
      </> : <>
        <span className="text-[length:var(--chat-secondary)] text-ink-3">{t("chat-lines.supervision_input")}</span>
        {raw}
      </>}
    </div>
  );
}

export default function SupervisionInput({ items, mid, sid }: { items: Item[]; mid: string; sid: string }) {
  return (
    <div className="flex min-w-0 flex-col gap-1" data-supervision-input>
      {items.map((item) => item.kind === "image" ? <Thumb key={item.id} item={item} mid={mid} sid={sid} /> : <TraceText key={item.id} item={item} mid={mid} sid={sid} />)}
    </div>
  );
}
