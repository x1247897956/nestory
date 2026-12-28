package eventmeta

import (
	"testing"
	"time"
)

func TestReminderOffsets(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  time.Duration
		ok    bool
	}{
		{"at_start", 0, true},
		{"15m", 15 * time.Minute, true},
		{"30m", 30 * time.Minute, true},
		{"1h", time.Hour, true},
		{"6h", 6 * time.Hour, true},
		{"1d", 24 * time.Hour, true},
		{"3d", 72 * time.Hour, true},
		{"none", 0, false},
		{"2h", 0, false},
	} {
		got, ok := ReminderOffset(tc.value)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("ReminderOffset(%q) = %v,%v want %v,%v", tc.value, got, ok, tc.want, tc.ok)
		}
	}
	if !ValidReminder("none") || !ValidReminder("3d") || ValidReminder("2h") || ValidReminder("") {
		t.Fatal("ValidReminder mismatch")
	}
	if len(Reminders()) != 8 {
		t.Fatalf("options = %d", len(Reminders()))
	}
}
