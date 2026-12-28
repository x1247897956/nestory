package notify

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"noteapp/internal/taskmeta"
)

type taskDigestItem struct {
	Title        string
	ProjectID    string
	ProjectTitle string
	ParentTitle  string
	Priority     string
}

func priorityRank(p string) int {
	switch p {
	case "high":
		return 0
	case "medium":
		return 1
	case "low":
		return 2
	default:
		return 3
	}
}

func priorityLabel(p string) string {
	for _, o := range taskmeta.Priorities() {
		if o.ID == p {
			return o.Name
		}
	}
	return p
}

func composeTaskDigest(items []taskDigestItem, publicURL string) (string, string) {
	sorted := append([]taskDigestItem(nil), items...)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := priorityRank(sorted[i].Priority), priorityRank(sorted[j].Priority)
		if a != b {
			return a < b
		}
		return sorted[i].Title < sorted[j].Title
	})
	subject := fmt.Sprintf("[Nestory] 今日到期任务（%d 项）", len(sorted))
	var b strings.Builder
	b.WriteString("以下是今天到期、尚未完成的任务：\n\n")
	for _, it := range sorted {
		scope := it.ProjectTitle
		if it.ParentTitle != "" {
			scope += " / " + it.ParentTitle
		}
		fmt.Fprintf(&b, "- %s（%s）· %s\n", it.Title, scope, priorityLabel(it.Priority))
	}
	if publicURL != "" {
		seen := map[string]bool{}
		var links []string
		for _, it := range sorted {
			if seen[it.ProjectID] {
				continue
			}
			seen[it.ProjectID] = true
			links = append(links, fmt.Sprintf("%s/projects/%s", publicURL, it.ProjectID))
		}
		b.WriteString("\n打开项目：\n")
		for _, link := range links {
			b.WriteString(link + "\n")
		}
	}
	return subject, strings.TrimRight(b.String(), "\n") + "\n"
}

var eventReminderDescriptions = map[string]string{
	"at_start": "现在开始",
	"15m":      "15 分钟后开始",
	"30m":      "30 分钟后开始",
	"1h":       "1 小时后开始",
	"6h":       "6 小时后开始",
	"1d":       "1 天后开始",
	"3d":       "3 天后开始",
}

type eventReminderItem struct {
	ID           string
	Title        string
	ProjectID    string
	ProjectTitle string
	StartMs      int64
	EndMs        int64
	Reminder     string
}

func composeEventReminder(it eventReminderItem, loc *time.Location, publicURL string) (string, string) {
	desc := eventReminderDescriptions[it.Reminder]
	subject := fmt.Sprintf("[Nestory] 日程提醒：%s · %s", it.Title, desc)
	start := time.UnixMilli(it.StartMs).In(loc)
	end := time.UnixMilli(it.EndMs).In(loc)
	var span string
	if start.Format("2006-01-02") == end.Format("2006-01-02") {
		span = start.Format("2006-01-02 15:04") + "–" + end.Format("15:04")
	} else {
		span = start.Format("2006-01-02 15:04") + "–" + end.Format("2006-01-02 15:04")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "日程：%s\n", it.Title)
	fmt.Fprintf(&b, "项目：%s\n", it.ProjectTitle)
	fmt.Fprintf(&b, "时间：%s（%s）\n", span, loc.String())
	if publicURL != "" {
		fmt.Fprintf(&b, "链接：%s/projects/%s/events/%s\n", publicURL, it.ProjectID, it.ID)
	}
	return subject, b.String()
}

var taskReminderDescriptions = map[string]string{
	"at_time": "现在到期",
	"5m":      "5 分钟后到期",
	"15m":     "15 分钟后到期",
	"30m":     "30 分钟后到期",
	"1h":      "1 小时后到期",
	"1d":      "1 天后到期",
}

type taskReminderItem struct {
	ID           string
	Title        string
	ProjectID    string
	ProjectTitle string
	ParentTitle  string
	Priority     string
	DueMs        int64
	Reminder     string
}

func composeTaskReminder(it taskReminderItem, loc *time.Location, publicURL string) (string, string) {
	desc := taskReminderDescriptions[it.Reminder]
	subject := fmt.Sprintf("[Nestory] 任务提醒：%s · %s", it.Title, desc)
	due := time.UnixMilli(it.DueMs).In(loc)
	scope := it.ProjectTitle
	if it.ParentTitle != "" {
		scope += " / " + it.ParentTitle
	}
	var b strings.Builder
	fmt.Fprintf(&b, "任务：%s\n", it.Title)
	fmt.Fprintf(&b, "项目：%s\n", scope)
	fmt.Fprintf(&b, "优先级：%s\n", priorityLabel(it.Priority))
	fmt.Fprintf(&b, "截止时间：%s（%s）\n", due.Format("2006-01-02 15:04"), loc.String())
	if publicURL != "" {
		fmt.Fprintf(&b, "链接：%s/projects/%s/tasks/%s\n", publicURL, it.ProjectID, it.ID)
	}
	return subject, b.String()
}
