package notifications

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	credentialTypeGeneric  = 1
	credentialPersistLocal = 2
)

// Mirrors Windows CREDENTIALW, including the pointer-sized fields.
type windowsCredential struct {
	Flags, Type             uint32
	TargetName, Comment     *uint16
	LastWritten             windows.Filetime
	BlobSize                uint32
	Blob                    *byte
	Persist, AttributeCount uint32
	Attributes              uintptr
	TargetAlias, UserName   *uint16
}

var (
	credentialsDLL = windows.NewLazySystemDLL("advapi32.dll")
	credRead       = credentialsDLL.NewProc("CredReadW")
	credWrite      = credentialsDLL.NewProc("CredWriteW")
	credFree       = credentialsDLL.NewProc("CredFree")
	reminderSaveMu sync.Mutex
)

// reminderTask is the daily rules' scheduled task, name. exportName is the
// Sunday evening task older versions scheduled, kept to take it away.
type reminderTask struct {
	name, exportName, executable, userSID string
}

func currentReminderTask() (reminderTask, error) {
	exe, err := os.Executable()
	if err != nil {
		return reminderTask{}, err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return reminderTask{}, err
	}
	sid := user.User.Sid.String()
	identity := sha256.Sum256([]byte(sid + "\x00" + strings.ToLower(filepath.Clean(exe))))
	return reminderTask{
		name:       fmt.Sprintf("EZ Worklog Discord Reminder %x", identity[:6]),
		exportName: fmt.Sprintf("EZ Worklog Discord Export Reminder %x", identity[:6]),
		executable: exe, userSID: sid,
	}, nil
}

// loadDiscordReminder is the saved reminder with its rules, kept in dataDir.
func loadDiscordReminder(dataDir string) (discordReminder, error) {
	task, err := currentReminderTask()
	if err != nil {
		return discordReminder{}, err
	}
	state, err := task.readCredential()
	if err != nil {
		return state, err
	}
	return state.withRules(dataDir)
}

func (t reminderTask) readCredential() (discordReminder, error) {
	var state discordReminder
	name, _ := windows.UTF16PtrFromString(t.name)
	var cred *windowsCredential
	ok, _, err := credRead.Call(uintptr(unsafe.Pointer(name)), credentialTypeGeneric, 0, uintptr(unsafe.Pointer(&cred)))
	if ok == 0 {
		if errors.Is(err, windows.ERROR_NOT_FOUND) {
			return state, nil
		}
		return state, fmt.Errorf("read Discord reminder from Windows Credential Manager: %w", err)
	}
	defer credFree.Call(uintptr(unsafe.Pointer(cred)))
	if err := json.Unmarshal(unsafe.Slice(cred.Blob, cred.BlobSize), &state); err != nil {
		return discordReminder{}, errors.New("the saved Discord reminder could not be read")
	}
	return state, nil
}

func (t reminderTask) writeCredential(state discordReminder) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	defer clear(data)
	// CRED_MAX_CREDENTIAL_BLOB_SIZE: Windows refuses a larger credential.
	if len(data) > 5*512 {
		return errors.New("The reminder's messages are too long to save. Shorten them.")
	}
	name, _ := windows.UTF16PtrFromString(t.name)
	cred := windowsCredential{
		Type: credentialTypeGeneric, TargetName: name, BlobSize: uint32(len(data)),
		Blob: &data[0], Persist: credentialPersistLocal,
	}
	ok, _, err := credWrite.Call(uintptr(unsafe.Pointer(&cred)), 0)
	runtime.KeepAlive(data)
	if ok == 0 {
		return fmt.Errorf("save Discord reminder in Windows Credential Manager: %w", err)
	}
	return nil
}

func saveDiscordReminder(dataDir string, next discordReminder) error {
	reminderSaveMu.Lock()
	defer reminderSaveMu.Unlock()
	task, err := currentReminderTask()
	if err != nil {
		return err
	}
	saved, err := task.readCredential()
	if err != nil {
		return err
	}
	previous, err := saved.withRules(dataDir)
	if err != nil {
		return err
	}
	// The rules file as it was, to put back if the rest fails.
	path := rulesFile(dataDir)
	before, readErr := os.ReadFile(path)
	restoreRules := func() error {
		if readErr != nil {
			return os.Remove(path)
		}
		return writeFileWhole(path, before)
	}
	if err := writeRules(dataDir, next); err != nil {
		return fmt.Errorf("save the Discord rules: %w", err)
	}
	if err := task.writeCredential(next); err != nil {
		_ = restoreRules()
		return err
	}
	// Push rules need no task; Daily and Weekly rules do.
	if !next.dailyTask() && !previous.dailyTask() {
		return nil
	}
	if err := task.register(dataDir, next); err != nil {
		if rollbackErr := errors.Join(task.writeCredential(saved), restoreRules()); rollbackErr != nil {
			return errors.New("Windows could not update the task or restore the previous reminder. Save the reminder again to retry.")
		}
		// The task may have taken the new times: put them back.
		if previous.Time != "" {
			_ = task.register(dataDir, previous)
		}
		return err
	}
	return nil
}

// register schedules the Daily and Weekly rules, and takes away the Sunday
// evening task older versions scheduled.
func (t reminderTask) register(dataDir string, state discordReminder) error {
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return err
	}
	if err := schedule(t.name, t.definition(dataDir, state, time.Now().Format(time.DateOnly))); err != nil {
		return err
	}
	unschedule(t.exportName)
	return nil
}

// removeLegacyExportTask takes away the Sunday evening task older versions
// scheduled, when it runs.
func removeLegacyExportTask() error {
	task, err := currentReminderTask()
	if err != nil {
		return err
	}
	unschedule(task.exportName)
	return nil
}

// unschedule deletes the task name, if there is one.
func unschedule(name string) {
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(systemDir, "schtasks.exe"), "/Delete", "/TN", name, "/F")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	_ = cmd.Run()
}

// schedule creates or replaces the task name from its XML definition.
func schedule(name, xml string) error {
	definition, err := os.CreateTemp("", "worklog-discord-reminder-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(definition.Name())
	encoded := []byte{0xff, 0xfe}
	for _, unit := range utf16.Encode([]rune(xml)) {
		encoded = binary.LittleEndian.AppendUint16(encoded, unit)
	}
	_, writeErr := definition.Write(encoded)
	if err := errors.Join(writeErr, definition.Close()); err != nil {
		return err
	}
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(systemDir, "schtasks.exe"), "/Create", "/TN", name, "/XML", definition.Name(), "/F")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return errors.New("Windows Task Scheduler timed out. Save the reminder again to retry.")
		}
		return fmt.Errorf("Windows could not schedule the Discord reminder: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// definition is the task, every day from date on at each time a live Daily
// or Weekly rule posts at; each run posts the rules due at its time. It runs
// while one is live, and keeps the reminder time while none is.
func (t reminderTask) definition(dataDir string, state discordReminder, date string) string {
	times := state.times()
	if len(times) == 0 {
		times = []string{state.Time}
	}
	var triggers []string
	for _, at := range times {
		triggers = append(triggers, fmt.Sprintf("<StartBoundary>%sT%s:00</StartBoundary>\n    <ScheduleByDay><DaysInterval>1</DaysInterval></ScheduleByDay>", date, at))
	}
	return t.taskXML("Post what Worklog's Daily and Weekly Discord rules say, at their times.",
		triggers, state.dailyTask(), DiscordReminderArg+" "+windows.EscapeArg(dataDir))
}

// taskXML is a task running the app with args on each of triggers, a
// CalendarTrigger's contents.
func (t reminderTask) taskXML(description string, triggers []string, enabled bool, args string) string {
	var calendar strings.Builder
	for _, trigger := range triggers {
		fmt.Fprintf(&calendar, "<CalendarTrigger>\n    %s\n  </CalendarTrigger>", trigger)
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>%s</Description></RegistrationInfo>
  <Triggers>%s</Triggers>
  <Principals><Principal id="Owner">
    <UserId>%s</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel>
  </Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <Enabled>%t</Enabled>
    <ExecutionTimeLimit>PT30M</ExecutionTimeLimit>
  </Settings>
  <Actions Context="Owner"><Exec>
    <Command>%s</Command><Arguments>%s</Arguments><WorkingDirectory>%s</WorkingDirectory>
  </Exec></Actions>
</Task>
`, html.EscapeString(description), calendar.String(), t.userSID, enabled, html.EscapeString(t.executable), html.EscapeString(args), html.EscapeString(filepath.Dir(t.executable)))
}
