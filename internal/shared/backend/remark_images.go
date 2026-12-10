package backend

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	_ "golang.org/x/image/webp"
)

const maxRemarkImage = 10 << 20
const imagePrefix = "worklog-image:"

var imageID = regexp.MustCompile("^[0-9a-f]{32}$")
var hostedImage = regexp.MustCompile("^https://github[.]com/user-attachments/assets/[a-zA-Z0-9-]+$")
var imageUploads sync.Mutex

type remarkImageOutput struct{ *strings.Builder }

func (w remarkImageOutput) Write(data []byte) (int, error) {
	if len(data) > maxRemarkImage-w.Len() {
		return 0, fmt.Errorf("GitHub image exceeds 10 MB")
	}
	return w.Builder.Write(data)
}

func IsHostedRemarkImage(ref string) bool {
	return len(ref) <= 160 && hostedImage.MatchString(ref)
}

// LoadRemarkImage reuses the upload receipt for screenshots pasted here.
// An attachment first seen on another device is fetched through the active
// GitHub login and kept for subsequent opens, including offline ones.
func (s *Store) LoadRemarkImage(ref string) (string, error) {
	if !IsHostedRemarkImage(ref) {
		return "", fmt.Errorf("invalid GitHub attachment")
	}
	s.imageMu.Lock()
	defer s.imageMu.Unlock()
	dir := filepath.Join(s.Dir, "attachments")
	cached := filepath.Join(dir, "github-"+strings.TrimPrefix(ref, "https://github.com/user-attachments/assets/")+".image")
	if info, err := os.Stat(cached); err == nil && info.Mode().IsRegular() {
		return cached, nil
	}
	// The upload cache stores the GitHub URL next to its original local PNG.
	files, _ := os.ReadDir(dir)
	for _, file := range files {
		id, _, ok := strings.Cut(file.Name(), ".png.")
		if !ok || !imageID.MatchString(id) || !strings.HasSuffix(file.Name(), ".url") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, file.Name()))
		if err == nil && string(data) == ref {
			path := s.RemarkImagePath(imagePrefix + id)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return path, nil
			}
		}
	}
	raw, err := Gh([]string{"api", ref}, "Accept: application/octet-stream")
	if err != nil {
		return "", err
	}
	cfg, _, err := image.DecodeConfig(strings.NewReader(raw))
	if err != nil || len(raw) > maxRemarkImage || int64(cfg.Width)*int64(cfg.Height) > 64_000_000 {
		return "", fmt.Errorf("unsupported or oversized attachment")
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".downloading-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(raw)
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err = os.Rename(f.Name(), cached); err != nil {
		return "", err
	}
	return cached, nil
}

// RemarkImagePath accepts only identifiers minted by the remarks editor.
func (s *Store) RemarkImagePath(ref string) string {
	id, ok := strings.CutPrefix(ref, imagePrefix)
	if s == nil || !ok || !imageID.MatchString(id) {
		return ""
	}
	return filepath.Join(s.Dir, "attachments", id+".png")
}

func (s *Store) SaveRemarkImage(data []byte) (string, error) {
	if len(data) > maxRemarkImage {
		return "", fmt.Errorf("GitHub accepts screenshot attachments up to 10 MB")
	}
	size, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("read pasted image: %w", err)
	}
	if int64(size.Width)*int64(size.Height) > 64_000_000 {
		return "", fmt.Errorf("this screenshot is too large to preview; crop it before pasting")
	}
	var id [16]byte
	rand.Read(id[:])
	ref := imagePrefix + hex.EncodeToString(id[:])
	path := s.RemarkImagePath(ref)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, writeErr := file.Write(data)
	err = file.Close()
	if writeErr != nil {
		err = writeErr
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return ref, nil
}

func remarkImageRefs(raw, prefix string) []string {
	if !strings.Contains(raw, prefix) {
		return nil
	}
	doc := goldmark.DefaultParser().Parse(text.NewReader([]byte(raw)))
	var refs []string
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if img, ok := node.(*ast.Image); ok && entering {
			ref := string(img.Destination)
			if strings.HasPrefix(ref, prefix) && (hostedImage.MatchString(ref) || imageID.MatchString(strings.TrimPrefix(ref, imagePrefix))) {
				refs = append(refs, ref)
			}
		}
		return ast.WalkContinue, nil
	})
	return refs
}

// An issue reused on a later push can already have edits made on GitHub.
func addMissingRemarkImages(existing, wanted string) string {
	var added []string
	for _, ref := range remarkImageRefs(wanted, "https://github.com/user-attachments/assets/") {
		if !strings.Contains(existing, ref) && !slices.Contains(added, ref) {
			added = append(added, ref)
		}
	}
	if len(added) == 0 {
		return existing
	}
	body, footer, hasFooter := strings.Cut(existing, worklogAppSection)
	body = strings.TrimRight(body, "\r\n")
	for _, ref := range added {
		body = strings.TrimLeft(body+"\n\n![Screenshot]("+ref+")", "\n")
	}
	if hasFooter {
		body += "\n\n" + worklogAppSection + footer
	}
	return body
}

// ResolveRemarkImages prepares an outgoing copy. The saved draft keeps its
// local references for offline preview and future edits.
func (s *Store) ResolveRemarkImages(cfg Config, row Row) (Row, error) {
	fields := []string{"remarks", "issue_body", "description"}
	var refs []string
	for _, field := range fields {
		refs = append(refs, remarkImageRefs(row[field], imagePrefix)...)
	}
	if len(refs) == 0 {
		return row, nil
	}
	if err := worklogPushDateError(row["date"], row["issue_url"]); err != nil {
		return row, err
	}
	repo := row["parent_repo"]
	if row["issue"] != "" {
		owner, name, _, err := SplitIssue(row["issue"])
		if err != nil {
			return row, err
		}
		repo = owner + "/" + name
	} else if row["type"] == KindMeeting {
		repo = cfg.MeetingRepo
	} else if RowIsBulkCodeReview(row) {
		repo = cfg.BulkCodeReviewRepo
	}
	if !ValidRepo(repo) {
		return row, fmt.Errorf("choose a repository for the screenshot before pushing")
	}
	id, err := Gh([]string{"api", "--hostname", "github.com", "repos/" + repo, "--jq", ".id"})
	if err != nil {
		return row, err
	}
	repoID, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
	if err != nil || repoID <= 0 {
		return row, fmt.Errorf("could not read the GitHub repository ID for %s", repo)
	}
	imageUploads.Lock()
	defer imageUploads.Unlock()
	urls := map[string]string{}
	for _, ref := range refs {
		if urls[ref] != "" {
			continue
		}
		path := s.RemarkImagePath(ref)
		cache := fmt.Sprintf("%s.%d.url", path, repoID)
		prior, _ := os.ReadFile(cache)
		if hostedImage.Match(prior) {
			urls[ref] = string(prior)
			continue
		}
		remote, err := uploadRemarkImage(path, repoID)
		if err != nil {
			return row, fmt.Errorf("attach screenshot to %s: %w", repo, err)
		}
		if err = os.WriteFile(cache, []byte(remote), 0600); err != nil {
			return row, err
		}
		urls[ref] = remote
	}
	out := maps.Clone(row)
	for _, field := range fields {
		for ref, remote := range urls {
			out[field] = strings.ReplaceAll(out[field], ref, remote)
		}
	}
	return out, nil
}

// This is the binary upload used by gh --attach. Authentication comes from
// the active github.com CLI login, including installations predating that flag.
func uploadRemarkImage(path string, repoID int64) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxRemarkImage {
		return "", fmt.Errorf("invalid screenshot file")
	}
	query := url.Values{"name": {"screenshot.png"}, "content_type": {"image/png"}, "repository_id": {strconv.FormatInt(repoID, 10)}}
	endpoint := "https://uploads.github.com/user-attachments/assets?" + query.Encode()
	remote, err := Gh([]string{"api", "--hostname", "github.com", endpoint, "--method", "POST", "--input", path, "--jq", ".url"},
		"Content-Type: application/octet-stream", "Accept: application/vnd.github+json")
	if err != nil {
		if IsNotFound(err) || strings.Contains(err.Error(), "HTTP 403") {
			return "", fmt.Errorf("GitHub requires write access to attach a screenshot: %w", err)
		}
		return "", err
	}
	remote = strings.TrimSpace(remote)
	if !hostedImage.MatchString(remote) {
		return "", fmt.Errorf("GitHub returned an invalid attachment URL")
	}
	return remote, nil
}
