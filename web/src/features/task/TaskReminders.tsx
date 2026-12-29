import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { DateTime } from "luxon";
import { api } from "../../app/api";
import { getDesktopBridge } from "../../app/desktop";
import { t as tr, useI18n } from "../../i18n";
import { formatDueDisplay, parseDueDate, reminderLabel } from "./DueDatePicker";

type ReminderTask = {
  id: string;
  title: string;
  project_id: string;
  project_title?: string;
  due_date?: string | null;
  reminder?: string | null;
};

type ReminderEvent = {
  id: string;
  title: string;
  project_id: string;
  project_title?: string;
  start_at?: string | null;
  starts_at?: string | null;
  end_at?: string | null;
  reminder?: string | null;
  reminder_at?: string | null;
};

type WorkspaceReminderResponse = {
  timezone: string;
  tasks?: ReminderTask[];
  events?: ReminderEvent[];
};

type ActiveToast = {
  key: string;
  kind: "task" | "event";
  id: string;
  projectId: string;
  projectTitle: string;
  title: string;
  timeText: string;
  kickerDetail: string;
};

const STORAGE_KEY = "noteapp:reminded:v1";

function offsetMinutes(reminder: string): number | null {
  switch (reminder) {
    case "at_time":
    case "at_start":
      return 0;
    case "5m":
      return 5;
    case "15m":
      return 15;
    case "30m":
      return 30;
    case "1h":
      return 60;
    case "6h":
      return 6 * 60;
    case "1d":
      return 24 * 60;
    case "3d":
      return 3 * 24 * 60;
    default:
      return null;
  }
}

function eventReminderLabel(reminder?: string | null): string {
  switch (reminder) {
    case "at_start":
    case "at_time":
      return tr("日程开始时");
    case "5m":
      return tr("提前 5 分钟");
    case "15m":
      return tr("15 分钟前");
    case "30m":
      return tr("30 分钟前");
    case "1h":
      return tr("1 小时前");
    case "6h":
      return tr("6 小时前");
    case "1d":
      return tr("1 天前");
    case "3d":
      return tr("3 天前");
    default:
      return tr("即将开始");
  }
}

function dispatchNativeNotification(title: string, body: string) {
  const desktop = getDesktopBridge();
  if (desktop?.notify) {
    void Promise.resolve(desktop.notify(title, body)).catch(() => {
      /* ignore desktop notification errors; in-app toast remains visible */
    });
    return;
  }
  if (typeof window !== "undefined" && "Notification" in window && Notification.permission === "granted") {
    try {
      new Notification(title, { body });
    } catch {
      /* ignore browser notification errors */
    }
  }
}

function readFired(): Set<string> {
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (!raw) return new Set();
    const arr = JSON.parse(raw);
    return Array.isArray(arr) ? new Set(arr.filter((v): v is string => typeof v === "string")) : new Set();
  } catch {
    return new Set();
  }
}

function writeFired(fired: Set<string>) {
  try {
    const list = Array.from(fired).slice(-200);
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(list));
  } catch {
    /* ignore storage errors */
  }
}

export function TaskReminders() {
  useI18n();
  const [toasts, setToasts] = useState<ActiveToast[]>([]);

  const { data } = useQuery({
    queryKey: ["task-reminders"],
    queryFn: () => {
      const now = DateTime.now();
      const from = now.startOf("day").toUTC().toISO()!;
      const to = now.plus({ days: 2 }).endOf("day").toUTC().toISO()!;
      return api<WorkspaceReminderResponse>(
        `/workspace?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`,
      );
    },
    refetchInterval: 30_000,
    staleTime: 15_000,
  });

  useEffect(() => {
    const tasks = data?.tasks ?? [];
    const events = data?.events ?? [];
    if (!tasks.length && !events.length) return;
    const zone = data?.timezone || DateTime.local().zoneName;

    const check = () => {
      const now = DateTime.now().setZone(zone);
      const fired = readFired();
      const newlyTriggered: ActiveToast[] = [];

      for (const task of tasks) {
        if (!task.due_date || !task.reminder) continue;
        const mins = offsetMinutes(task.reminder);
        if (mins === null) continue;
        const { date, time } = parseDueDate(task.due_date);
        const target = DateTime.fromISO(`${date}T${time || "09:00"}`, { zone });
        if (!target.isValid) continue;
        const triggerAt = target.minus({ minutes: mins });
        const diffMs = now.toMillis() - triggerAt.toMillis();
        // Trigger if within [0, 24h] after the reminder time and not yet shown
        if (diffMs >= 0 && diffMs <= 24 * 60 * 60 * 1000) {
          const key = `${task.id}|${task.due_date}|${task.reminder}`;
          if (fired.has(key)) continue;
          fired.add(key);
          const timeText = formatDueDisplay(task.due_date);
          newlyTriggered.push({
            key,
            kind: "task",
            id: task.id,
            projectId: task.project_id,
            projectTitle: task.project_title ?? "",
            title: task.title,
            timeText,
            kickerDetail: reminderLabel(task.reminder),
          });
          dispatchNativeNotification(tr("任务提醒"), `${task.title} · ${timeText}`);
        }
      }

      for (const event of events) {
        if (event.reminder === "none") continue;
        const startRaw = event.start_at ?? event.starts_at;
        if (!startRaw) continue;
        const startDt = DateTime.fromISO(startRaw, { zone });
        if (!startDt.isValid) continue;

        const endDt = event.end_at ? DateTime.fromISO(event.end_at, { zone }) : null;
        if (endDt?.isValid && now.toMillis() > endDt.toMillis()) continue;

        let triggerAt: DateTime | null = null;
        let maxWindowEndMs = startDt.plus({ minutes: 5 }).toMillis();
        let reminderKey = event.reminder ?? "upcoming_15m";

        if (event.reminder_at) {
          const parsedReminderAt = DateTime.fromISO(event.reminder_at, { zone });
          if (!parsedReminderAt.isValid) continue;
          triggerAt = parsedReminderAt;
          maxWindowEndMs = endDt?.isValid ? endDt.toMillis() : parsedReminderAt.plus({ hours: 24 }).toMillis();
          reminderKey = event.reminder_at;
        } else if (event.reminder) {
          const mins = offsetMinutes(event.reminder);
          if (mins === null) continue;
          triggerAt = startDt.minus({ minutes: mins });
          maxWindowEndMs = endDt?.isValid ? endDt.toMillis() : triggerAt.plus({ hours: 24 }).toMillis();
        } else {
          // Default upcoming schedule reminder: 15 minutes before start_at.
          triggerAt = startDt.minus({ minutes: 15 });
        }

        const nowMs = now.toMillis();
        const diffMs = nowMs - triggerAt.toMillis();
        if (diffMs >= 0 && nowMs <= maxWindowEndMs && diffMs <= 24 * 60 * 60 * 1000) {
          const key = `event|${event.id}|${startRaw}|${reminderKey}`;
          if (fired.has(key)) continue;
          fired.add(key);
          const timeText = startDt.toFormat("MM-dd HH:mm");
          newlyTriggered.push({
            key,
            kind: "event",
            id: event.id,
            projectId: event.project_id,
            projectTitle: event.project_title ?? "",
            title: event.title,
            timeText,
            kickerDetail: eventReminderLabel(event.reminder),
          });
          dispatchNativeNotification(tr("日程提醒"), `${event.title} · ${timeText}`);
        }
      }

      if (newlyTriggered.length > 0) {
        writeFired(fired);
        setToasts((prev) => [...prev, ...newlyTriggered]);
      }
    };

    check();
    const timer = window.setInterval(check, 20_000);
    return () => window.clearInterval(timer);
  }, [data]);

  if (toasts.length === 0) return null;

  return (
    <div className="reminder-toast-stack" role="region" aria-label={tr("任务提醒")}>
      {toasts.map((toast) => (
        <div key={toast.key} className="reminder-toast" role="status">
          <div className="reminder-toast-icon" aria-hidden="true">
            <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
              <path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9" />
              <path d="M10.3 21a1.94 1.94 0 0 0 3.4 0" />
            </svg>
          </div>
          <div className="reminder-toast-body">
            <span className="reminder-toast-kicker">
              {toast.kind === "event" ? tr("日程提醒") : tr("任务提醒")} · {toast.kickerDetail}
            </span>
            <strong>{toast.title}</strong>
            <small>
              {toast.projectTitle ? `${toast.projectTitle} · ` : ""}
              {toast.timeText}
            </small>
            <Link
              to={
                toast.kind === "event"
                  ? `/projects/${toast.projectId}/events/${toast.id}`
                  : `/projects/${toast.projectId}/tasks/${toast.id}`
              }
              className="reminder-toast-link"
              onClick={() => setToasts((prev) => prev.filter((item) => item.key !== toast.key))}
            >
              {toast.kind === "event" ? tr("查看日程") : tr("查看任务")} →
            </Link>
          </div>
          <button
            type="button"
            className="reminder-toast-close"
            aria-label={tr("关闭提醒")}
            onClick={() => setToasts((prev) => prev.filter((item) => item.key !== toast.key))}
          >
            ×
          </button>
        </div>
      ))}
    </div>
  );
}
