package backend

import "testing"

func TestPlainTitleDropsWhatDoesNotShow(t *testing.T) {
	for from, want := range map[string]string{
		"Sprint planning":                        "Sprint planning",
		"Sprint\u00a0planning\u202f(ERP)":        "Sprint planning (ERP)",
		"\u200bStandup\u2060\ufeff":              "Standup",
		"Standup\r":                              "Standup",
		"Standup\tdaily\n":                       "Standup daily ",
		"Tuesday, 22 December ⋅ 10:00 – 10:30am": "Tuesday, 22 December · 10:00 – 10:30am",
		"Café 会议 ☎\ufe0f \ue5d2":                 "Café 会议 ☎ ",
		"a":                                      "a",
		"":                                       "",
	} {
		if got := PlainTitle(from); got != want {
			t.Errorf("PlainTitle(%q) = %q, want %q", from, got, want)
		}
	}
}

func TestMeetingRecordingRefusesOtherLinks(t *testing.T) {
	for link, missing := range map[string]bool{
		"":                                     true,
		"https://meet.google.com/abc-defg-hij": true,
		"https://teams.microsoft.com/l/meetup-join/19%3ameeting": true,
		"https://teams.microsoft.com/meet/123?p=x":               true,
		"https://us02web.zoom.us/j/123":                          true,
		"https://zoom.us/my/alex":                                true,
		"https://calendar.google.com/event?eid=x":                true,
		"https://docs.google.com/document/d/x/edit":              true,
		"https://drive.google.com/file/d/x/view":                 false,
		"https://us02web.zoom.us/rec/share/x":                    false,
		"https://teams.microsoft.com/l/meetingrecap?driveId=x":   false,
		"https://example.sharepoint.com/:v:/g/x":                 false,
	} {
		if got := MissingMeetingRecording(Row{"type": KindMeeting, "meeting_recording": link}); got != missing {
			t.Errorf("%q missing = %v, want %v", link, got, missing)
		}
		if got := MissingMeetingRecording(Row{"type": KindMeeting, "remarks": "- x\nMeeting Recording Link: " + link}); got != missing {
			t.Errorf("%q in the notes missing = %v, want %v", link, got, missing)
		}
	}
	if MissingMeetingRecording(Row{"type": KindOther}) {
		t.Error("only a meeting needs a recording")
	}
}
