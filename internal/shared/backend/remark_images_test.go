package backend

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestRemarkImagesPushAndRetry(t *testing.T) {
	store := NewStore(t.TempDir())
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 2, 1))); err != nil {
		t.Fatal(err)
	}
	ref, err := store.SaveRemarkImage(imageBytes.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	source := "before ![demo](" + ref + ") after"
	row := Row{"issue": "org/repo#3", "remarks": source, "issue_body": source}
	old := Gh
	defer func() { Gh = old }()
	const hosted = "https://github.com/user-attachments/assets/example"
	uploads := 0
	Gh = func(args []string, headers ...string) (string, error) {
		if slices.Contains(args, "repos/org/repo") {
			return "12", nil
		}
		path := store.RemarkImagePath(ref)
		if !slices.Contains(args, "https://uploads.github.com/user-attachments/assets?content_type=image%2Fpng&name=screenshot.png&repository_id=12") ||
			!slices.Contains(args, path) || !slices.Contains(args, "--input") || !slices.Contains(headers, "Content-Type: application/octet-stream") {
			t.Fatalf("upload arguments: %v %v", args, headers)
		}
		contents, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(contents, imageBytes.Bytes()) {
			t.Fatal("incorrect attachment bytes")
		}
		uploads++
		if uploads == 1 {
			return "", fmt.Errorf("network offline")
		}
		return hosted, nil
	}
	if _, err := store.ResolveRemarkImages(Config{}, row); err == nil {
		t.Fatal("upload failure must stop push")
	}
	for range 2 {
		out, err := NewStore(store.Dir).ResolveRemarkImages(Config{}, row)
		want := strings.ReplaceAll(source, ref, hosted)
		if err != nil || out["remarks"] != want || out["issue_body"] != want || row["remarks"] != source {
			t.Fatalf("resolved row: %v, %v", out, err)
		}
	}
	existing := "Remote edit\n\n" + worklogAppSection + "\nmetadata"
	updated := addMissingRemarkImages(existing, "![example]("+hosted+")")
	if !strings.Contains(updated, "Remote edit\n\n![Screenshot]("+hosted+")\n\n"+worklogAppSection) || addMissingRemarkImages(updated, updated) != updated {
		t.Fatalf("re-push did not preserve issue body: %q", updated)
	}
	path, err := store.LoadRemarkImage(hosted)
	if err != nil || path != store.RemarkImagePath(ref) {
		t.Fatalf("hosted preview lost its local screenshot: %s, %v", path, err)
	}
	if uploads != 2 {
		t.Fatalf("expected one failed upload and one successful upload, got %d", uploads)
	}
	downloads := 0
	Gh = func(args []string, headers ...string) (string, error) {
		if !slices.Equal(args, []string{"api", hosted}) {
			t.Fatalf("download arguments: %v", args)
		}
		downloads++
		return imageBytes.String(), nil
	}
	other := NewStore(t.TempDir())
	for range 2 {
		path, err := other.LoadRemarkImage(hosted)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(raw, imageBytes.Bytes()) {
			t.Fatalf("downloaded screenshot: %v", err)
		}
	}
	if downloads != 1 {
		t.Fatalf("expected one download, got %d", downloads)
	}
	if got := store.RemarkImagePath("worklog-image:../../secret"); got != "" {
		t.Fatal("accepted arbitrary path")
	}
}
