import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { DateTime } from "luxon";
import { api } from "../../app/api";
import { t as tr, useI18n } from "../../i18n";
import { formatDueDisplay, parseDueDate, reminderLabel } from "./DueDatePicker";

type ReminderItem = {
  id: string;
  title: string;
  project_id: string;
  project_title?: string;
  due_date?: string | null;
  reminder?: string | null;
};

type ActiveToast = {
  key: string;
  id: string;
  projectId: string;
  projectTitle: string;
  title: string;
  dueDate: string;
  reminder: string;
};

const STORAGE_KEY = "noteapp:reminded:v1";

function offsetMinutes(reminder: string): number | null {
  switch (reminder) {
    case "at_time": return 0;
    case "5m": return 5;
    case "15m": return 15;
    case "30m": return 30;
    case "1h": return 60;
    case "1d": return 24 * 60;
    default: return null;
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
      return api<{ timezone: string; tasks: ReminderItem[] }>(
        `/workspace/dashboard?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`,
      );
    },
    refetchInterval: 30_000,
    staleTime: 15_000,
  });

  useEffect(() => {
    if (!data?.tasks?.length) return;
    const zone = data.timezone || DateTime.local().zoneName;

    const check = () => {
      const now = DateTime.now().setZone(zone);
      const fired = readFired();
      const newlyTriggered: ActiveToast[] = [];

      for (const task of data.tasks) {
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
          newlyTriggered.push({
            key,
            id: task.id,
            projectId: task.project_id,
            projectTitle: task.project_title ?? "",
            title: task.title,
            dueDate: task.due_date,
            reminder: task.reminder,
          });
          if (typeof window !== "undefined" && "Notification" in window && Notification.permission === "granted") {
            try {
              new Notification(tr("任务提醒"), {
                body: `${task.title} · ${formatDueDisplay(task.due_date)}`,
              });
            } catch {
              /* ignore browser notification errors */
            }
          }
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
              {tr("任务提醒")} · {reminderLabel(toast.reminder)}
            </span>
            <strong>{toast.title}</strong>
            <small>
              {toast.projectTitle ? `${toast.projectTitle} · ` : ""}
              {formatDueDisplay(toast.dueDate)}
            </small>
            <Link
              to={`/projects/${toast.projectId}/tasks/${toast.id}`}
              className="reminder-toast-link"
              onClick={() => setToasts((prev) => prev.filter((item) => item.key !== toast.key))}
            >
              {tr("查看任务")} →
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
