package logwork

import (
	"errors"
	"strings"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// errSettingsNeeded is a push held back until Settings are filled in. The
// entry stays saved, to push from Recent entries afterwards.
var errSettingsNeeded = errors.New("not pushed: Settings are not finished")

// pushSettings is what pushing r takes from Settings, filled or not.
func pushSettings(r backend.Row) []shell.Setting {
	if backend.RowIsSupportSlate(r) {
		return []shell.Setting{shell.OwnerOrNameSetting}
	}
	var needs []shell.Setting
	// A row without its own owner takes the one in Settings (resolveForPush).
	owned := strings.TrimSpace(r["owner"]) != ""
	if !owned {
		needs = append(needs, shell.WorklogOwnerSetting)
	}
	// The day's meeting or code review issue is made on the first push.
	if strings.TrimSpace(r["issue"]) == "" {
		switch {
		case r["type"] == backend.KindMeeting:
			needs = append(needs, shell.MeetingRepoSetting)
			if owned && strings.TrimSpace(r["meeting_title"]) == "" {
				needs = append(needs, shell.OwnerOrNameSetting)
			}
		case backend.RowIsBulkCodeReview(r):
			needs = append(needs, shell.ReviewRepoSetting)
			if owned {
				needs = append(needs, shell.OwnerOrNameSetting)
			}
		}
	}
	// Commits that are to name the Worklog are rewritten in their clones.
	if backend.SOPApplies(r["date"]) && !backend.RowIsLegacy(r) && strings.TrimSpace(r["refs"]) != "" &&
		backend.RowPushMode(r) == "subissue" && r["ref_state"] != backend.RefComplete && len(backend.UnmergedRefs(r)) > 0 {
		needs = append(needs, shell.RepoFoldersSetting)
	}
	return needs
}

// pushFeature names the push for the Settings warning.
func pushFeature(r backend.Row) string {
	switch {
	case backend.RowIsSupportSlate(r):
		return "Pushing a support slate"
	case r["type"] == backend.KindMeeting:
		return "Pushing a meeting"
	case backend.RowIsBulkCodeReview(r):
		return "Pushing the day's code review"
	}
	return "Pushing a worklog"
}

// checkPushSettings warns about Settings r's push needs before it goes:
// push runs once they are filled, or the user pushes anyway past an optional
// one; held runs when the push waits for Settings.
func checkPushSettings(ui *shell.UI, r backend.Row, push, held func()) {
	ui.NeedSettings(pushFeature(r), "Push anyway", pushSettings(r), push, held)
}
