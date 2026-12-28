// Package eventmeta owns fixed event defaults, allowed reminder options and their offsets.
package eventmeta

import (
	"time"

	"noteapp/internal/taskmeta"
)

const DefaultReminder = "none"

func Reminders() []taskmeta.Option {
	return []taskmeta.Option{
		{ID: DefaultReminder, Name: "不提醒"},
		{ID: "at_start", Name: "日程开始时"},
		{ID: "15m", Name: "15 分钟前"},
		{ID: "30m", Name: "30 分钟前"},
		{ID: "1h", Name: "1 小时前"},
		{ID: "6h", Name: "6 小时前"},
		{ID: "1d", Name: "1 天前"},
		{ID: "3d", Name: "3 天前"},
	}
}

func ValidReminder(value string) bool {
	_, ok := ReminderOffset(value)
	if value == DefaultReminder {
		return true
	}
	return ok
}

// ReminderOffset returns the absolute lead time before an event starts.
// "none" has no reminder and reports false.
func ReminderOffset(value string) (time.Duration, bool) {
	switch value {
	case "at_start":
		return 0, true
	case "15m":
		return 15 * time.Minute, true
	case "30m":
		return 30 * time.Minute, true
	case "1h":
		return time.Hour, true
	case "6h":
		return 6 * time.Hour, true
	case "1d":
		return 24 * time.Hour, true
	case "3d":
		return 72 * time.Hour, true
	default:
		return 0, false
	}
}
