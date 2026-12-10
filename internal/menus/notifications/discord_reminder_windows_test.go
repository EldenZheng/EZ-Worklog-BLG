package notifications

import (
	"encoding/xml"
	"strings"
	"testing"
)

// The task runs every day at each time a live Daily or Weekly rule posts at,
// on while any is live, and never carries the webhook.
func TestReminderTaskDefinition(t *testing.T) {
	task := reminderTask{executable: `D:\EZ & Log\Worklog.exe`, userSID: "S-1-5-21-42"}
	state := discordReminder{Time: "23:37", Webhook: "example-secret",
		Rules: []discordRule{{On: true, When: momentDaily, Message: "x"},
			{On: true, When: momentWeekly, Day: "Fri", At: "17:00", Message: "y"}}}
	type trigger struct {
		StartBoundary string `xml:"StartBoundary"`
		DaysInterval  int    `xml:"ScheduleByDay>DaysInterval"`
	}
	var got struct {
		Triggers  []trigger `xml:"Triggers>CalendarTrigger"`
		Enabled   bool      `xml:"Settings>Enabled"`
		Command   string    `xml:"Actions>Exec>Command"`
		Arguments string    `xml:"Actions>Exec>Arguments"`
	}
	read := func(state discordReminder) {
		got.Triggers = nil
		definition := task.definition(`D:\EZ & Log\data`, state, "2026-12-04")
		if strings.Contains(definition, state.Webhook) {
			t.Fatal("the task definition must never contain the webhook credential")
		}
		if err := xml.Unmarshal([]byte(strings.TrimPrefix(definition, `<?xml version="1.0" encoding="UTF-16"?>`)), &got); err != nil {
			t.Fatal(err)
		}
	}
	read(state)
	if len(got.Triggers) != 2 || got.Triggers[0] != (trigger{"2026-12-04T17:00:00", 1}) || got.Triggers[1] != (trigger{"2026-12-04T23:37:00", 1}) ||
		!got.Enabled || got.Command != task.executable || got.Arguments != `--discord-reminder "D:\EZ & Log\data"` {
		t.Fatalf("unexpected scheduled task: %+v", got)
	}
	state.Rules = []discordRule{{On: false, When: momentDaily, Message: "x"}, {On: true, When: momentPush, Message: "y"}}
	if read(state); got.Enabled || len(got.Triggers) != 1 || got.Triggers[0].StartBoundary != "2026-12-04T23:37:00" {
		t.Fatalf("with no Daily or Weekly rule on, the task has nothing to do: %+v", got)
	}
}
