package tests

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// Remote control is off until it is ticked in Settings > EZ Chats. The tick is
// saved, reaches the chat an agent is running, and goes with the next to start.
func TestRemoteControlIsOffUntilTicked(t *testing.T) {
	ui, agents, _ := sessionsPage(t)
	tick := func(on bool) {
		t.Helper()
		ui.Tabs.SelectName(shell.SettingsTabName)
		ui.Win.Resize(fyne.NewSize(1500, 4000))
		remote, _ := findObject(ui.Win.Content(), func(o fyne.CanvasObject) bool {
			c, ok := o.(*widget.Check)
			return ok && c.Text == "Remote control"
		}).(*widget.Check)
		if remote == nil || remote.Checked == on {
			t.Fatalf("Settings has no tick to turn remote control %v", on)
		}
		snapshot(t, ui, "settings-remote")
		remote.SetChecked(on)
		if cfg, _ := ui.Store.LoadConfig(); cfg.AgentRemote != on {
			t.Errorf("ticked %v, saved %v", on, cfg.AgentRemote)
		}
		ui.Win.Resize(fyne.NewSize(1300, 800))
		ui.Tabs.SelectName(shell.SessionsTabName)
	}
	offered := func() bool {
		return findObject(ui.Win.Canvas().Content(), func(o fyne.CanvasObject) bool {
			b, ok := o.(*widget.Button)
			return ok && b.Text == "Go remote" && b.Visible()
		}) != nil
	}

	openChat(t, ui, "Fix the sales total")
	if offered() {
		t.Error("a chat offers to go remote while remote control is off")
	}
	test.Type(messageBox(t, ui), "And with two lines?")
	messageBox(t, ui).TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if len(*agents) != 1 || (*agents)[0].options.Remote {
		t.Fatalf("%d agents started, the first within reach of remote control", len(*agents))
	}
	first := (*agents)[0]
	first.answer("Two lines are fine.")

	tick(true)
	if !slices.Equal(first.remotes, []bool{true}) {
		t.Errorf("ticked, the running chat was told %v", first.remotes)
	}
	first.say(backend.ChatEvent{Kind: backend.ChatRemote, On: true, URL: "https://claude.ai/code/session_x"})
	tick(false)
	if !slices.Equal(first.remotes, []bool{true, false}) {
		t.Errorf("unticked, the running chat was told %v", first.remotes)
	}
	first.say(backend.ChatEvent{Kind: backend.ChatRemote})

	tick(true)
	openChat(t, ui, "How does stock work?")
	if !offered() {
		t.Fatal("ticked, a chat nothing runs does not offer to go remote")
	}
	test.Type(messageBox(t, ui), "And returns?")
	messageBox(t, ui).TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if len(*agents) != 2 || !(*agents)[1].options.Remote {
		t.Errorf("%d agents started, the second out of reach of remote control", len(*agents))
	}
}

// An older build's config file holds no choice about remote control, so it is
// off. Where the app is built it was on, and stays on. Once the file is saved
// again it holds the choice, and where it is no longer matters.
func TestRemoteControlInAnOlderConfig(t *testing.T) {
	old := backend.ExecutablePath
	t.Cleanup(func() { backend.ExecutablePath = old })
	downloaded, built := tempDir(t), tempDir(t)
	if err := os.MkdirAll(filepath.Join(built, "worklog-go"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(built, "worklog-go", "go.mod"), []byte("module worklog\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runIn := func(dir string) {
		backend.ExecutablePath = func() (string, error) { return filepath.Join(dir, "Worklog.exe"), nil }
	}
	for _, c := range []struct {
		name, dir, file string
		want            bool
	}{
		{"new, downloaded", downloaded, "", false},
		{"new, built here", built, "", false},
		{"older, downloaded", downloaded, `{"chat_font": "Consolas"}`, false},
		{"older, built here", built, `{"chat_font": "Consolas"}`, true},
		{"older and turned off, built here", built, `{"agent_remote_off": true}`, false},
		{"turned off, built here", built, `{"agent_remote": false}`, false},
		{"turned on, downloaded", downloaded, `{"agent_remote": true}`, true},
		{"cut short, built here", built, `{"chat_font": "Cons`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := backend.NewStore(tempDir(t))
			if c.file != "" {
				if err := os.WriteFile(filepath.Join(store.Dir, "config.json"), []byte(c.file), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			runIn(c.dir)
			cfg, _ := store.LoadConfig()
			if cfg.AgentRemote != c.want {
				t.Fatalf("remote control is %v", cfg.AgentRemote)
			}
			if err := store.SaveConfig(cfg); err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{downloaded, built} {
				runIn(dir)
				if cfg, _ := store.LoadConfig(); cfg.AgentRemote != c.want {
					t.Errorf("saved as %v, it came back %v", c.want, cfg.AgentRemote)
				}
			}
		})
	}
}
