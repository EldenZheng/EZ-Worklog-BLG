package backend

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The files and folders an answer names are found however it writes them, with
// spaces in their names, and only those that are there.
func TestPathsNamed(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "game")
	saves := filepath.Join(root, "My Saves", "backup (2)")
	for _, dir := range []string{saves, filepath.Join(project, "src"), filepath.Join(project, "save-backups")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	zip, code, old := filepath.Join(root, "saves 2026.zip"), filepath.Join(project, "src", "main.go"), filepath.Join(project, "config.bak")
	for _, file := range []string{zip, code, old} {
		writeTestFile(t, file, "x")
	}
	for text, want := range map[string][]string{
		"I backed the saves up to `" + saves + "`.":                                   {saves},
		"They are in " + saves + " and also zipped at " + zip + ".":                   {saves, zip},
		"See [the copy](" + zip + "), or \"" + zip + "\":":                            {zip},
		"- " + saves + string(filepath.Separator) + "\n- " + saves + ", kept a month": {saves},
		"Changed " + code + ":12 in " + project + ", the old one is " + old:           {old},
		"All in " + filepath.Join(project, "save-backups") + "!":                      {filepath.Join(project, "save-backups")},
		"Nothing at " + filepath.Join(root, "nowhere", "x.zip"):                       nil,
		"Run it with and/or without a/b, or see https://example.com/x":                nil,
	} {
		if got := PathsNamed(text, project); !slices.Equal(got, want) {
			t.Errorf("%q names %q, want %q", text, got, want)
		}
	}
	var cfg Config
	SavePath(&cfg, saves)
	SavePath(&cfg, saves+string(filepath.Separator))
	SavePath(&cfg, filepath.Join(project, "backup (2)"))
	if len(cfg.SavedPaths) != 2 || cfg.SavedPaths[0].Name != "backup (2)" || cfg.SavedPaths[1].Name != "backup (2) (game)" {
		t.Errorf("saved %+v", cfg.SavedPaths)
	}
}
