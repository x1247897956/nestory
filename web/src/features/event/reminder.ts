export type EventReminder =
  | "none"
  | "at_start"
  | "15m"
  | "30m"
  | "1h"
  | "6h"
  | "1d"
  | "3d";

export const REMINDER_OPTIONS: { value: EventReminder; label: string }[] = [
  { value: "none", label: "不提醒" },
  { value: "at_start", label: "日程开始时" },
  { value: "15m", label: "15 分钟前" },
  { value: "30m", label: "30 分钟前" },
  { value: "1h", label: "1 小时前" },
  { value: "6h", label: "6 小时前" },
  { value: "1d", label: "1 天前" },
  { value: "3d", label: "3 天前" },
];
