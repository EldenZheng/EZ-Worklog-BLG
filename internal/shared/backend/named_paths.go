package backend

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// Where a path in an answer starts: at a drive, or as Git Bash writes one
// (/d/work) on Windows, and at / or ~ elsewhere. How far it goes is found by
// looking, as names can hold spaces.
var (
	driveStart = regexp.MustCompile(`(?:^|[^A-Za-z0-9])([A-Za-z]:[\\/])`)
	bashStart  = regexp.MustCompile(`(?:^|[\s"'` + "`" + `(])(/[A-Za-z]/)`)
	unixStart  = regexp.MustCompile(`(?:^|[\s"'` + "`" + `(])(~?/)`)
	backupish  = regexp.MustCompile(`(?i)back[ _-]?up|\bbak\b|\.bak`)
)

const (
	// pathsNamed is the most paths taken from one answer, and pathWords how many
	// words on one is looked for.
	pathsNamed = 8
	pathWords  = 12
)

// PathsNamed is the files and folders text names by their whole path that are
// there. Of those inside project, the folder the chat works in, only folders and
// backups count: an answer about code names its files throughout.
func PathsNamed(text, project string) []string {
	var written []string
	// find takes the text from each start on, up to what no name holds.
	find := func(start *regexp.Regexp, whole func(string) string) {
		for _, at := range start.FindAllStringSubmatchIndex(text, -1) {
			head, rest := text[at[2]:at[3]], text[at[3]:]
			if end := strings.IndexAny(rest, "\r\n\"<>|?*:`"); end >= 0 {
				rest = rest[:end]
			}
			written = append(written, whole(head+rest))
		}
	}
	as := func(path string) string { return path }
	if runtime.GOOS == "windows" {
		find(driveStart, as)
		find(bashStart, func(path string) string { return strings.ToUpper(path[1:2]) + ":" + path[2:] })
	} else {
		find(unixStart, as)
	}
	var out []string
	for _, line := range written {
		path, folder := pathThere(line)
		if path == "" || path == filepath.Dir(path) || project != "" && sameStoragePath(path, project) {
			continue
		}
		if project != "" && containedPath(project, path) && !folder {
			if rel, err := filepath.Rel(project, path); err == nil && !backupish.MatchString(rel) {
				continue
			}
		}
		if !slices.ContainsFunc(out, func(had string) bool { return sameStoragePath(had, path) }) {
			out = append(out, path)
		}
		if len(out) == pathsNamed {
			break
		}
	}
	return out
}

// pathThere is the longest start of line that is a file or folder, and whether
// it is a folder.
func pathThere(line string) (path string, folder bool) {
	if rest, ok := strings.CutPrefix(line, "~"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		line = home + rest
	}
	var ends []int
	for i, r := range line {
		if strings.ContainsRune(" \t,;)'", r) {
			ends = append(ends, i)
		}
	}
	ends = append(ends, len(line))
	for _, end := range slices.Backward(ends[:min(len(ends), pathWords)]) {
		// As it is first: a name can end in a bracket. Not in a dot, which
		// Windows would overlook.
		for _, after := range []string{" \t.,;", " \t.,;)]}'*_!"} {
			name := strings.TrimRight(line[:end], after)
			if len(name) < 4 { // a drive alone
				continue
			}
			if info, err := os.Stat(name); err == nil {
				return filepath.Clean(name), info.IsDir()
			}
		}
	}
	return "", false
}

// SavePath adds a file button for the file or folder at path, unless there is
// one, named after it and, where that name is taken, its folder.
func SavePath(cfg *Config, path string) {
	if PathSaved(*cfg, path) {
		return
	}
	name := ProjectName(path)
	if slices.ContainsFunc(cfg.SavedPaths, func(f SavedPath) bool { return strings.EqualFold(f.Name, name) }) {
		name += " (" + ProjectName(filepath.Dir(path)) + ")"
	}
	cfg.SavedPaths = append(slices.Clone(cfg.SavedPaths), SavedPath{Name: name, Path: path})
}

// PathSaved says path has a file button.
func PathSaved(cfg Config, path string) bool {
	return slices.ContainsFunc(cfg.SavedPaths, func(f SavedPath) bool { return sameStoragePath(f.Path, path) })
}
