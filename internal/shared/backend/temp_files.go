package backend

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// TempItem is one file or folder directly inside the system's temp folder.
type TempItem struct {
	Name  string
	Bytes int64
	// Newest is when anything in it last changed.
	Newest time.Time
	Folder bool
	// Git says a repository is inside, so it can hold work saved nowhere else.
	Git bool
	// Partial says some of it could not be read; Bytes is then too low.
	Partial bool
}

// TempOldAfter is how long untouched makes an item one to suggest clearing.
const TempOldAfter = 7 * 24 * time.Hour

// Old says the item is safe to suggest: untouched for a week, fully read, and
// no repository inside.
func (t TempItem) Old(now time.Time) bool {
	return !t.Git && !t.Partial && now.Sub(t.Newest) > TempOldAfter
}

// TempFolder is the folder the cleaner works in. A variable for the tests.
var TempFolder = os.TempDir

// tempTrash starts the name an item has while it is being deleted.
const tempTrash = "worklog-clearing-"

// ScanTemp measures everything in the temp folder, largest first. Links are
// not followed. progress is told how many of how many are done.
func ScanTemp(ctx context.Context, progress func(done, total int)) ([]TempItem, error) {
	dir := TempFolder()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("cannot read the temp folder: %w", err)
	}
	items := make([]TempItem, len(entries))
	keep := make([]bool, len(entries))
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	slots := make(chan struct{}, 4)
	for i, e := range entries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if ctx.Err() != nil {
				return
			}
			items[i], keep[i] = measureTemp(ctx, dir, e)
			mu.Lock()
			done++
			now := done
			mu.Unlock()
			if progress != nil && (now%50 == 0 || now == len(entries)) {
				progress(now, len(entries))
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var out []TempItem
	for i, ok := range keep {
		if ok {
			out = append(out, items[i])
		}
	}
	slices.SortStableFunc(out, func(a, b TempItem) int {
		switch {
		case a.Bytes > b.Bytes:
			return -1
		case a.Bytes < b.Bytes:
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// isLink says an entry is a link of any kind, a Windows junction included.
func isLink(mode fs.FileMode) bool { return mode&(fs.ModeSymlink|fs.ModeIrregular) != 0 }

func measureTemp(ctx context.Context, dir string, e os.DirEntry) (TempItem, bool) {
	info, err := e.Info()
	if err != nil || isLink(info.Mode()) || (!info.IsDir() && !info.Mode().IsRegular()) {
		return TempItem{}, false
	}
	item := TempItem{Name: e.Name(), Newest: info.ModTime(), Folder: info.IsDir()}
	if !item.Folder {
		item.Bytes = info.Size()
		return item, true
	}
	_ = filepath.WalkDir(filepath.Join(dir, e.Name()), func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			item.Partial = true
			return nil
		}
		if strings.EqualFold(d.Name(), ".git") {
			item.Git = true
		}
		info, err := d.Info()
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				item.Partial = true
			}
			return nil
		}
		if isLink(info.Mode()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if info.ModTime().After(item.Newest) {
			item.Newest = info.ModTime()
		}
		if info.Mode().IsRegular() {
			item.Bytes += info.Size()
		}
		return nil
	})
	return item, true
}

// TempResult is what a clearing did.
type TempResult struct {
	Cleared int
	Bytes   int64
	// InUse are the items left alone because a program has them open, or they
	// changed since they were measured.
	InUse []string
	// Failed are the items only partly deleted.
	Failed []string
}

// ClearTemp deletes items from the temp folder for good. Each is renamed
// first: Windows refuses that while a program has anything in it open, so an
// item in use is left whole rather than half deleted.
func ClearTemp(ctx context.Context, items []TempItem, progress func(done, total int)) TempResult {
	return clearIn(ctx, TempFolder(), items, progress)
}

// clearIn is ClearTemp for the items directly inside dir.
func clearIn(ctx context.Context, dir string, items []TempItem, progress func(done, total int)) TempResult {
	var result TempResult
	for i, item := range items {
		if ctx.Err() != nil {
			break
		}
		if progress != nil {
			progress(i, len(items))
		}
		if item.Name == "" || item.Name == "." || item.Name == ".." || filepath.Base(item.Name) != item.Name || strings.ContainsAny(item.Name, `/\`) {
			continue
		}
		path := filepath.Join(dir, item.Name)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || isLink(info.Mode()) || info.IsDir() != item.Folder || info.ModTime().After(item.Newest) {
			result.InUse = append(result.InUse, item.Name)
			continue
		}
		trash := path
		if !strings.HasPrefix(item.Name, tempTrash) {
			trash = filepath.Join(dir, tempTrash+newID())
			if err := os.Rename(path, trash); err != nil {
				result.InUse = append(result.InUse, item.Name)
				continue
			}
		}
		if err := removeAllWritable(trash); err != nil {
			result.Failed = append(result.Failed, item.Name+" (now "+filepath.Base(trash)+")")
			continue
		}
		result.Cleared++
		result.Bytes += item.Bytes
	}
	if progress != nil {
		progress(len(items), len(items))
	}
	return result
}

// removeAllWritable is os.RemoveAll for trees with read-only files in them,
// such as a repository's objects, which Windows refuses to delete. A link is
// removed itself; what it points at stays.
func removeAllWritable(path string) error {
	if err := os.RemoveAll(path); err == nil {
		return nil
	}
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if isLink(info.Mode()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Mode().Perm()&0o200 == 0 {
			_ = os.Chmod(p, info.Mode().Perm()|0o200)
		}
		return nil
	})
	return os.RemoveAll(path)
}
