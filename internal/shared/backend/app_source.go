package backend

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// The app can be changed from inside itself: EZ Worklog Enhancement runs chats
// in its own source, then builds that source beside the running app and swaps
// it in the way an update is.

// AppSource is the app's own source code.
type AppSource struct {
	Dir  string // the folder agents work in, with AGENTS.md
	Code string // the Go module the app is built from
}

var appModule = regexp.MustCompile(`(?m)^module worklog\s*$`)

// FindAppSource looks for the source beside the running app. A copy downloaded
// from a release has none.
func FindAppSource() (AppSource, bool) {
	exe, err := ExecutablePath()
	if err != nil {
		return AppSource{}, false
	}
	root := filepath.Dir(exe)
	s := AppSource{Dir: root, Code: filepath.Join(root, "worklog-go")}
	mod, err := os.ReadFile(filepath.Join(s.Code, "go.mod"))
	if err != nil || !appModule.Match(mod) {
		return AppSource{}, false
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); err != nil {
		s.Dir = s.Code
	}
	return s, true
}

// Holds says dir is in the app's own folder.
func (s AppSource) Holds(dir string) bool {
	return dir != "" && containedPath(s.Dir, plainPath(dir))
}

// Changed says what the app is built from was edited after the running app was
// built.
func (s AppSource) Changed() bool {
	exe, err := ExecutablePath()
	if err != nil {
		return false
	}
	app, err := os.Stat(exe)
	if err != nil {
		return false
	}
	changed := false
	_ = filepath.WalkDir(s.Code, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			switch name {
			case ".git", ".github", ".build", "tests", "docs", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, ".md") || strings.Contains(name, ".exe") {
			return nil
		}
		if info, err := d.Info(); err == nil && info.ModTime().After(app.ModTime()) {
			changed = true
			return filepath.SkipAll
		}
		return nil
	})
	return changed
}

// EnhancementDone is the line an agent ends its last message with once
// everything it was asked to change in the app is done.
const EnhancementDone = "Enhancement complete"

// EnhancementBrief is what an agent changing the app is told on top of the
// project's own rules. It goes on a command line, so it is one line without
// quotes.
const EnhancementBrief = "You are running inside EZ Worklog, the app this project builds, in its EZ Worklog Enhancement menu. " +
	"The app stays open while you work, so Worklog.exe is in use. Do not run build.ps1 or build.sh, do not start, close or replace Worklog.exe, " +
	"and never wait for the app to be closed or ask for it: when the user presses Close and rebuild, the app builds itself from this source, closes and opens again. " +
	"This takes the place of any project rule that says to build the app when you finish. Read AGENTS.md before you change anything. " +
	"Check your work with gofmt, go vet and the tests. Another chat may be changing the same files, so keep edits that are not yours. " +
	"When everything the user asked for is done and the tests pass, end your last message with this line on its own: " + EnhancementDone + ". " +
	"Leave that line out while work is left, a test fails, or you need an answer from the user."

// SaysEnhancementDone says an answer ends with the EnhancementDone line,
// however it is decorated.
func SaysEnhancementDone(answer string) bool {
	lines := strings.Split(strings.TrimSpace(answer), "\n")
	last := strings.TrimFunc(lines[len(lines)-1], func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	})
	return strings.EqualFold(last, EnhancementDone)
}

// ErrBuild is a failure in the source itself, which an agent can fix.
type ErrBuild struct{ Output string }

func (e ErrBuild) Error() string { return e.Output }

// buildTime is how long a build may take. The first one compiles everything.
const buildTime = 15 * time.Minute

// antivirusLook is how long a new binary is left before it is used. An
// antivirus that takes it away does so in the first moments.
const antivirusLook = 3 * time.Second

// BuildFolder is the one folder the app is built in: Go links there (see
// build.ps1) and the new binary lands there. An antivirus such as Kaspersky
// locks a new, unsigned program away from the app anywhere else in the temp
// folder, and a fixed folder is one it can be told to leave alone.
func BuildFolder() string {
	temp := os.Getenv("TEMP")
	if temp == "" {
		temp = os.TempDir()
	}
	return filepath.Join(temp, "worklog-build")
}

// BuildApp builds the source into a folder of its own in BuildFolder, leaving
// the running app alone, and returns the new binary. A variable so tests build
// nothing.
var BuildApp = func(s AppSource) (string, error) {
	if err := os.MkdirAll(BuildFolder(), 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(BuildFolder(), "update-")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, ReleaseAsset)
	cmd := exec.Command("bash", "build.sh", path)
	if runtime.GOOS == "windows" {
		cmd = exec.Command("powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", "build.ps1", "-Output", path)
	}
	cmd.Dir = s.Code
	cmd.WaitDelay = 2 * time.Second
	var said lastOutput
	cmd.Stdout, cmd.Stderr = &said, &said
	kill, err := startWithChildren(cmd)
	if err != nil {
		os.RemoveAll(dir)
		return "", fmt.Errorf("cannot start the build: %w", err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err = <-ended:
		kill()
	case <-time.After(buildTime):
		kill()
		<-ended
		os.RemoveAll(dir)
		return "", errors.New("the build took too long and was stopped")
	}
	if err != nil {
		os.RemoveAll(dir)
		return "", ErrBuild{buildOutput(said.String())}
	}
	time.Sleep(antivirusLook)
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		os.RemoveAll(dir)
		return "", errors.New("the app was built, then its file went away. An antivirus such as Kaspersky may have removed it: allow it there, then try again")
	}
	// Checked before the running app is moved aside for it.
	f, err := os.Open(path)
	if err != nil {
		os.RemoveAll(dir)
		return "", fmt.Errorf("the app was built, but its file cannot be read (%w). An antivirus such as Kaspersky may be holding it: exclude the folder %s there, then try again", err, BuildFolder())
	}
	f.Close()
	return path, nil
}

// buildOutput is what a failed build printed, without the linker's harmless
// note on every build and PowerShell's account of the script line that threw.
func buildOutput(text string) string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.Contains(line, ".rsrc merge failure") {
			continue
		}
		if strings.HasPrefix(line, "At ") && strings.Contains(line, "char:") {
			break
		}
		out = append(out, line)
	}
	return OrDefault(strings.TrimSpace(strings.Join(out, "\n")), "The build failed without saying why.")
}
