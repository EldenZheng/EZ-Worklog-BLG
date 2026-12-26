package backend

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// A chat's temporary files are those in the folders that are its own: the
// scratch folder Claude Code gives each conversation and names in its file, and
// for Codex, which has none, one the app names to it. Files the agent left
// loose in the temp folder cannot be told from anyone else's; Settings clears
// those.

// ChatTempFile is one file or folder a chat left in the temp folder.
type ChatTempFile struct {
	TempItem
	dir string
}

// Path is where the file or folder is.
func (f ChatTempFile) Path() string { return filepath.Join(f.dir, f.Name) }

// chatMark is the file, in a folder the app gave to a chat, that names the chat.
const chatMark = ".chat"

// ChatTempFiles lists what s left in the temp folder, largest first, with those
// of pictures, pasted into it through the app, that are still there.
func ChatTempFiles(s AgentSession, pictures []string) []ChatTempFile {
	var out []ChatTempFile
	add := func(dir string, want func(name string) bool) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.Name() == chatMark || !want(e.Name()) {
				continue
			}
			if item, ok := measureTemp(context.Background(), dir, e); ok {
				out = append(out, ChatTempFile{item, dir})
			}
		}
	}
	for _, dir := range chatTempFolders(s) {
		if ownTempFolder(dir) {
			add(dir, func(string) bool { return true })
		}
	}
	if len(pictures) > 0 {
		add(chatImageDir(), func(name string) bool {
			return slices.ContainsFunc(pictures, func(path string) bool { return filepath.Base(path) == name })
		})
	}
	slices.SortStableFunc(out, func(a, b ChatTempFile) int { return cmp.Compare(b.Bytes, a.Bytes) })
	return out
}

// ClearChatTemp deletes files for good, leaving whole any in use.
func ClearChatTemp(files []ChatTempFile) TempResult {
	var all TempResult
	byDir := map[string][]TempItem{}
	for _, f := range files {
		byDir[f.dir] = append(byDir[f.dir], f.TempItem)
	}
	for dir, items := range byDir {
		r := clearIn(context.Background(), dir, items, nil)
		all.Cleared += r.Cleared
		all.Bytes += r.Bytes
		all.InUse = append(all.InUse, r.InUse...)
		all.Failed = append(all.Failed, r.Failed...)
	}
	return all
}

// ownTempFolder says dir is a real folder inside the temp folder. Where it is
// comes from a conversation's file, and what is in it gets deleted.
func ownTempFolder(dir string) bool {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	roots := []string{TempFolder()}
	if runtime.GOOS != "windows" {
		roots = append(roots, "/tmp") // Claude Code's, whatever TMPDIR says
	}
	return slices.ContainsFunc(roots, func(root string) bool {
		root, err := filepath.EvalSymlinks(root)
		return err == nil && containedPath(root, real) && !sameStoragePath(root, real)
	})
}

// inTempFolder says dir is in the temp folder, whichever way the two are
// written: Windows gives the temp folder with a short name (USERNA~1) in it.
func inTempFolder(dir string) bool {
	dir, temp := plainPath(dir), TempFolder()
	if dir == "" || containedPath(temp, dir) {
		return dir != ""
	}
	long, err := filepath.EvalSymlinks(temp)
	return err == nil && containedPath(long, dir)
}

func chatTempFolders(s AgentSession) []string {
	if s.ID == "" || !sessionIDRe.MatchString(s.ID) {
		return nil
	}
	if s.Agent == AgentCodex {
		if dir := codexTempFolder(s.ID); dir != "" {
			return []string{dir}
		}
		return nil
	}
	// What its background commands print goes in a folder named after it.
	folders, _ := filepath.Glob(filepath.Join(TempFolder(), "claude*", "*", s.ID, "tasks"))
	if dir := claudeScratch(s.Path); dir != "" {
		folders = append(folders, dir)
	}
	return folders
}

// claudeScratch is the scratch folder a conversation's file names, near its
// start. Only Claude Code's own record counts, never what was said in the chat.
func claudeScratch(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	found := ""
	eachLine(f, sessionHead, func(line []byte) bool {
		var rec struct {
			Type       string
			Attachment struct {
				Type     string
				Snapshot struct{ ScratchpadDirectory string }
			}
		}
		if json.Unmarshal(line, &rec) == nil && rec.Type == "attachment" && rec.Attachment.Type == "environment" {
			found = rec.Attachment.Snapshot.ScratchpadDirectory
		}
		return found == ""
	})
	if filepath.Base(found) != "scratchpad" {
		return ""
	}
	return found
}

const codexTempPrefix = "files-"

// codexTempFolder is the folder the app gave to a Codex chat, "" for none.
func codexTempFolder(session string) string {
	marks, _ := filepath.Glob(filepath.Join(chatImageDir(), codexTempPrefix+"*", chatMark))
	for _, mark := range marks {
		if raw, err := os.ReadFile(mark); err == nil && session != "" && strings.TrimSpace(string(raw)) == session {
			return filepath.Dir(mark)
		}
	}
	return ""
}

// newCodexTempFolder makes a folder for a new chat's temporary files, and drops
// those of past weeks with nothing left in them.
func newCodexTempFolder() (string, error) {
	old, _ := filepath.Glob(filepath.Join(chatImageDir(), codexTempPrefix+"*"))
	for _, dir := range old {
		entries, err := os.ReadDir(dir)
		info, statErr := os.Stat(dir)
		if err != nil || statErr != nil || time.Since(info.ModTime()) < chatImagesKept {
			continue
		}
		if len(entries) == 0 || len(entries) == 1 && entries[0].Name() == chatMark {
			_ = os.Remove(filepath.Join(dir, chatMark))
			_ = os.Remove(dir)
		}
	}
	if err := os.MkdirAll(chatImageDir(), 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(chatImageDir(), codexTempPrefix)
}

// codexInstructions is what a Codex chat is told on top of the project's rules.
func codexInstructions(brief, temp string) string {
	if temp != "" {
		brief += " Put the temporary files you make for yourself (scripts, logs, test output, downloads, copies) in " + temp +
			", not in the project or elsewhere in the temp folder, unless the user says where."
	}
	return strings.TrimSpace(brief)
}
