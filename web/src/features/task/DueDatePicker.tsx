import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { DateTime } from "luxon";
import { t as tr, useI18n } from "../../i18n";
import { useSettings } from "../settings/preferences";

export const reminderOptions = [
  ["", "无提醒"],
  ["at_time", "准时"],
  ["5m", "提前 5 分钟"],
  ["15m", "提前 15 分钟"],
  ["30m", "提前 30 分钟"],
  ["1h", "提前 1 小时"],
  ["1d", "提前 1 天"],
] as const;

export function parseDueDate(raw: string): { date: string; time: string } {
  if (!raw) return { date: "", time: "" };
  const idx = raw.indexOf("T");
  if (idx === -1) return { date: raw, time: "" };
  return { date: raw.slice(0, idx), time: raw.slice(idx + 1, idx + 6) };
}

export function formatDueDisplay(raw?: string | null): string {
  if (!raw) return "";
  return raw.replace("T", " ");
}

export function reminderLabel(reminder?: string | null): string {
  if (!reminder) return "";
  const hit = reminderOptions.find(([id]) => id === reminder);
  return hit ? tr(hit[1]) : "";
}

export function DueDatePicker({
  value,
  reminder,
  disabled,
  onChange,
}: {
  value: string;
  reminder: string;
  disabled?: boolean;
  onChange: (nextDueDate: string, nextReminder: string) => void;
}) {
  const { language } = useI18n();
  const settings = useSettings();
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const popoverRef = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ top: number; left: number }>({ top: 0, left: 0 });

  const { date, time } = parseDueDate(value);
  const hasTime = !!time;
  const today = DateTime.now();
  const todayISO = today.toISODate()!;

  const initialMonth = date ? DateTime.fromISO(date) : today;
  const [viewMonth, setViewMonth] = useState<DateTime>(() =>
    initialMonth.isValid ? initialMonth.startOf("month") : today.startOf("month"),
  );

  useEffect(() => {
    if (!open) return;
    const target = date ? DateTime.fromISO(date) : today;
    setViewMonth(target.isValid ? target.startOf("month") : today.startOf("month"));
  }, [open]);

  useLayoutEffect(() => {
    if (!open || !triggerRef.current) return;
    const rect = triggerRef.current.getBoundingClientRect();
    const width = 296;
    const estHeight = 420;
    const left = Math.max(12, Math.min(rect.left, window.innerWidth - width - 12));
    const spaceBelow = window.innerHeight - rect.bottom - 12;
    const top =
      spaceBelow >= estHeight || spaceBelow >= rect.top
        ? Math.min(rect.bottom + 6, window.innerHeight - estHeight - 12)
        : Math.max(12, rect.top - estHeight - 6);
    setPos({ top: Math.max(12, top), left });
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as Node;
      if (
        !popoverRef.current?.contains(target) &&
        !triggerRef.current?.contains(target)
      ) {
        setOpen(false);
      }
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.stopPropagation();
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown, true);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown, true);
    };
  }, [open]);

  // Build 42-day calendar grid respecting user's firstDay setting (0 = Sun, 1 = Mon)
  const firstDaySetting = settings.firstDay === 0 ? 0 : 1; // 0: Sun, 1: Mon
  const monthStart = viewMonth.startOf("month");
  const startWeekday = monthStart.weekday % 7; // Luxon: 1=Mon..7=Sun -> 0=Sun..6=Sat
  const offset = (startWeekday - firstDaySetting + 7) % 7;
  const gridStart = monthStart.minus({ days: offset });
  const days = Array.from({ length: 42 }, (_, i) => gridStart.plus({ days: i }));

  const weekdayLabels =
    firstDaySetting === 1
      ? language === "en"
        ? ["Mo", "Tu", "We", "Th", "Fr", "Sa", "Su"]
        : ["一", "二", "三", "四", "五", "六", "日"]
      : language === "en"
        ? ["Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"]
        : ["日", "一", "二", "三", "四", "五", "六"];

  const monthHeading =
    language === "en"
      ? viewMonth.setLocale("en").toFormat("MMMM yyyy")
      : viewMonth.toFormat("yyyy年M月");

  const selectDate = (iso: string) => {
    const nextDue = hasTime ? `${iso}T${time}` : iso;
    onChange(nextDue, reminder);
  };

  const toggleIncludeTime = (checked: boolean) => {
    const baseDate = date || todayISO;
    if (checked) {
      const nextTime = time || "09:00";
      onChange(`${baseDate}T${nextTime}`, reminder);
    } else {
      onChange(baseDate, reminder);
    }
  };

  const changeTime = (nextTime: string) => {
    const baseDate = date || todayISO;
    if (!nextTime) {
      onChange(baseDate, reminder);
      return;
    }
    onChange(`${baseDate}T${nextTime.slice(0, 5)}`, reminder);
  };

  const changeReminder = (nextReminder: string) => {
    const baseDue = value || todayISO;
    onChange(baseDue, nextReminder);
    if (
      nextReminder &&
      typeof window !== "undefined" &&
      "Notification" in window &&
      Notification.permission === "default"
    ) {
      void Notification.requestPermission().catch(() => undefined);
    }
  };

  const clearAll = () => {
    onChange("", "");
    setOpen(false);
  };

  return (
    <div className="due-picker">
      <button
        ref={triggerRef}
        type="button"
        className={"due-picker-trigger" + (!value ? " is-empty" : "")}
        aria-label={tr("截止日期")}
        aria-expanded={open}
        aria-haspopup="dialog"
        disabled={disabled}
        onClick={() => setOpen((v) => !v)}
      >
        <span className="due-picker-value">
          {value ? formatDueDisplay(value) : tr("设置截止日期")}
        </span>
        {reminder && value && (
          <span className="due-picker-reminder-badge" title={reminderLabel(reminder)}>
            <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9" />
              <path d="M10.3 21a1.94 1.94 0 0 0 3.4 0" />
            </svg>
            <span>{reminderLabel(reminder)}</span>
          </span>
        )}
      </button>

      {open && !disabled && (
        <div
          ref={popoverRef}
          className="due-picker-popover"
          role="dialog"
          aria-label={tr("选择截止日期")}
          style={{ top: pos.top, left: pos.left }}
        >
          <div className="due-picker-summary">
            <input
              type="date"
              aria-label={tr("日期输入")}
              value={date}
              onChange={(e) => {
                const next = e.target.value;
                if (!next) onChange("", "");
                else selectDate(next);
              }}
            />
            {hasTime && (
              <input
                type="time"
                aria-label={tr("具体时间")}
                value={time}
                onChange={(e) => changeTime(e.target.value)}
              />
            )}
          </div>

          <div className="due-picker-cal-header">
            <span className="due-picker-month">{monthHeading}</span>
            <div className="due-picker-nav">
              <button
                type="button"
                className="due-picker-today-btn"
                onClick={() => {
                  setViewMonth(today.startOf("month"));
                  selectDate(todayISO);
                }}
              >
                {tr("今天")}
              </button>
              <button
                type="button"
                aria-label={tr("上个月")}
                onClick={() => setViewMonth((m) => m.minus({ months: 1 }))}
              >
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="m15 18-6-6 6-6"/></svg>
              </button>
              <button
                type="button"
                aria-label={tr("下个月")}
                onClick={() => setViewMonth((m) => m.plus({ months: 1 }))}
              >
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="m9 18 6-6-6-6"/></svg>
              </button>
            </div>
          </div>

          <div className="due-picker-weekdays" aria-hidden="true">
            {weekdayLabels.map((w) => (
              <span key={w}>{w}</span>
            ))}
          </div>

          <div className="due-picker-grid">
            {days.map((d) => {
              const iso = d.toISODate()!;
              const isOtherMonth = d.month !== viewMonth.month;
              const isToday = iso === todayISO;
              const isSelected = iso === date;
              return (
                <button
                  key={iso}
                  type="button"
                  className={
                    "due-picker-day" +
                    (isOtherMonth ? " is-outside" : "") +
                    (isToday ? " is-today" : "") +
                    (isSelected ? " is-selected" : "")
                  }
                  aria-pressed={isSelected}
                  onClick={() => selectDate(iso)}
                >
                  {d.day}
                </button>
              );
            })}
          </div>

          <div className="due-picker-controls">
            <div className="due-picker-toggle-row">
              <span>{tr("包含时间")}</span>
              <button
                type="button"
                role="switch"
                aria-label={tr("包含时间")}
                aria-checked={hasTime}
                className={"due-switch" + (hasTime ? " is-on" : "")}
                onClick={() => toggleIncludeTime(!hasTime)}
              >
                <span className="due-switch-thumb" aria-hidden="true" />
              </button>
            </div>

            <div className="due-picker-reminder-row">
              <span className="due-picker-reminder-label">
                <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9" />
                  <path d="M10.3 21a1.94 1.94 0 0 0 3.4 0" />
                </svg>
                {tr("提醒")}
              </span>
              <select
                className="due-reminder-select"
                aria-label={tr("提醒时间")}
                value={reminder}
                onChange={(e) => changeReminder(e.target.value)}
              >
                {reminderOptions.map(([id, label]) => (
                  <option key={id} value={id}>
                    {tr(label)}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div className="due-picker-footer">
            {value ? (
              <button type="button" className="due-picker-clear" onClick={clearAll}>
                {tr("清除")}
              </button>
            ) : (
              <span />
            )}
            <button type="button" className="due-picker-done" onClick={() => setOpen(false)}>
              {tr("完成")}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
