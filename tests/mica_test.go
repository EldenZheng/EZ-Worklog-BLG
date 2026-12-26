package tests

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/menus/settings"
	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// micaWindow is a window as the app's own Fyne makes one: it can be asked for
// Mica, which it has only on Windows 11.
type micaWindow struct {
	fyne.Window
	ready, asked bool
}

func (w *micaWindow) WorklogMicaReady() bool { return w.ready }
func (w *micaWindow) WorklogMica()           { w.asked = true }

// Settings offers Mica only where Windows has it. It is off until ticked, and
// is put behind the window as the app next starts.
func TestMicaIsOffUntilTickedAndTheAppStartsAgain(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(shell.GoldTheme{Theme: theme.DefaultTheme()})
	for _, ready := range []bool{false, true} {
		win := &micaWindow{Window: a.NewWindow("mica"), ready: ready}
		ui := &shell.UI{Store: backend.NewStore(tempDir(t)), Win: win, HasCfg: true,
			CalMonth: shell.ThisMonth(), RepMonth: shell.CurrentPeriod(),
			Cfg: backend.Config{Repos: []string{"exampleorg"}, ArchiveDir: tempDir(t)}}
		win.SetContent(settings.BuildSettingsTab(ui))
		win.Resize(fyne.NewSize(1500, 4600))
		black, _ := findObject(win.Content(), func(o fyne.CanvasObject) bool {
			c, ok := o.(*widget.Check)
			return ok && c.Text == "Black"
		}).(*widget.Check)
		if black == nil || black.Checked {
			t.Fatal("Settings should offer Black as an unchecked option")
		}
		found := findObject(win.Content(), func(o fyne.CanvasObject) bool {
			c, ok := o.(*widget.Check)
			return ok && c.Text == "Transparent background"
		})
		if !ready {
			if found != nil {
				t.Fatal("Mica is offered where Windows has none")
			}
			shell.ShowMica(win, backend.Config{Mica: true})
			if win.asked {
				t.Fatal("Mica was asked for where Windows has none")
			}
			continue
		}
		if found == nil {
			t.Fatal("Settings has no tick for Mica")
		}
		snapshot(t, ui, "mica-settings")
		mica := found.(*widget.Check)
		shell.ShowMica(win, ui.Cfg)
		if mica.Checked || win.asked {
			t.Fatal("Mica should be off until it is ticked")
		}
		mica.SetChecked(true)
		cfg, _ := ui.Store.LoadConfig()
		if !cfg.Mica || !ui.Cfg.Mica {
			t.Fatal("the tick is not saved")
		}
		if win.asked {
			t.Fatal("Mica cannot be put behind a window already open")
		}
		if shell.ShowMica(win, cfg); !win.asked {
			t.Fatal("the app started without Mica")
		}
		black.SetChecked(true)
		if cfg, _ := ui.Store.LoadConfig(); !cfg.BlackTheme || cfg.Mica || mica.Checked {
			t.Fatal("Black should be saved as the solid background")
		}
		win.asked = false
		shell.ShowMica(win, backend.Config{BlackTheme: true, Mica: true})
		if win.asked {
			t.Fatal("Black should take precedence over Mica")
		}
		black.SetChecked(false)
		if cfg, _ := ui.Store.LoadConfig(); cfg.BlackTheme || cfg.Mica {
			t.Fatal("turning Black off is not saved")
		}
		black.SetChecked(true)
		mica.SetChecked(true)
		if cfg, _ := ui.Store.LoadConfig(); cfg.BlackTheme || !cfg.Mica || black.Checked {
			t.Fatal("Mica should replace Black as the saved background")
		}
	}
}

// The app opens in Black until its owner picks another look, which has to last.
func TestBlackIsTheDefaultUntilTurnedOff(t *testing.T) {
	for _, c := range []struct {
		file        string
		black, mica bool
	}{
		{"", true, false},
		{`{"lookback_days": 7}`, true, false},
		{`{"mica": true}`, false, true}, // saved before Black was the default
		{`{"black_theme": false}`, false, false},
	} {
		store := backend.NewStore(tempDir(t))
		if c.file != "" {
			if err := os.WriteFile(filepath.Join(store.Dir, "config.json"), []byte(c.file), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, when := range []string{"read", "saved and read again"} {
			cfg, _ := store.LoadConfig()
			if cfg.BlackTheme != c.black || cfg.Mica != c.mica {
				t.Errorf("%q %s: Black %v, Transparent background %v", c.file, when, cfg.BlackTheme, cfg.Mica)
			}
			if err := store.SaveConfig(cfg); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestBlackThemeUsesAnOpaqueBlackWindow(t *testing.T) {
	base := theme.DefaultTheme()
	black := shell.GoldTheme{Theme: base, Black: true}
	for _, variant := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight} {
		r, g, b, a := black.Color(theme.ColorNameBackground, variant).RGBA()
		if r != 0 || g != 0 || b != 0 || a != 0xffff {
			t.Fatalf("background is (%v, %v, %v, %v)", r, g, b, a)
		}
		if black.Color(theme.ColorNameForeground, variant) != base.Color(theme.ColorNameForeground, theme.VariantDark) {
			t.Fatal("Black should use light ink under either system theme")
		}
	}
}

// Painted in the theme's background, what hides content by looking like the
// bare window is a solid patch on Mica. shell.WindowBackground is not.
func TestTheBareWindowIsNeverPainted(t *testing.T) {
	painted := regexp.MustCompile(`(FillColor\s*[:=]+\s*|NewRectangle\()theme\.Color\(theme\.ColorNameBackground\)`)
	for _, root := range []string{filepath.Join("..", "main.go"), filepath.Join("..", "internal")} {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			src, err := os.ReadFile(path)
			if err == nil && painted.Match(src) {
				t.Errorf("%s fills a shape with the theme's background; use shell.WindowBackground()", path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
