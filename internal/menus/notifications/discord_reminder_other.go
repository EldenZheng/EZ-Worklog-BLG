//go:build !windows

package notifications

import "errors"

var errDiscordReminderUnsupported = errors.New("scheduled Discord reminders require Windows")

func loadDiscordReminder(string) (discordReminder, error) {
	return discordReminder{}, errDiscordReminderUnsupported
}

func saveDiscordReminder(string, discordReminder) error {
	return errDiscordReminderUnsupported
}

func removeLegacyExportTask() error { return nil }
