package backend

import (
	"os"
	"path/filepath"
	"runtime"
)

// ChatFont is a font the chat's messages can be set in, by its files. Bold,
// Italic and BoldItalic are "" where the font has no such face; the regular one
// stands in.
type ChatFont struct {
	Name                              string
	Regular, Bold, Italic, BoldItalic string
}

// ChatFontApp is the choice that sets the messages in the app's own font.
const ChatFontApp = "App font"

// chatFontsFor are the fonts offered, most readable first, with the names of
// their files on that system. Each is one the system ships with.
func chatFontsFor(goos string) (dirs []string, fonts []ChatFont) {
	switch goos {
	case "windows":
		dirs = []string{filepath.Join(OrDefault(os.Getenv("WINDIR"), `C:\Windows`), "Fonts")}
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			dirs = append(dirs, filepath.Join(local, "Microsoft", "Windows", "Fonts"))
		}
		fonts = []ChatFont{
			{"Segoe UI", "segoeui.ttf", "segoeuib.ttf", "segoeuii.ttf", "segoeuiz.ttf"},
			{"Verdana", "verdana.ttf", "verdanab.ttf", "verdanai.ttf", "verdanaz.ttf"},
			{"Tahoma", "tahoma.ttf", "tahomabd.ttf", "", ""},
			{"Calibri", "calibri.ttf", "calibrib.ttf", "calibrii.ttf", "calibriz.ttf"},
			{"Arial", "arial.ttf", "arialbd.ttf", "ariali.ttf", "arialbi.ttf"},
		}
	case "darwin":
		dirs = []string{"/System/Library/Fonts/Supplemental", "/Library/Fonts"}
		fonts = []ChatFont{
			{"Verdana", "Verdana.ttf", "Verdana Bold.ttf", "Verdana Italic.ttf", "Verdana Bold Italic.ttf"},
			{"Tahoma", "Tahoma.ttf", "Tahoma Bold.ttf", "", ""},
			{"Arial", "Arial.ttf", "Arial Bold.ttf", "Arial Italic.ttf", "Arial Bold Italic.ttf"},
		}
	}
	return dirs, fonts
}

// ChatFonts are the fonts offered for the messages that are installed here,
// with the full paths of their files. The first is the one used unless
// Settings names another.
func ChatFonts() []ChatFont {
	dirs, fonts := chatFontsFor(runtime.GOOS)
	find := func(name string) string {
		if name == "" {
			return ""
		}
		for _, dir := range dirs {
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return path
			}
		}
		return ""
	}
	var found []ChatFont
	for _, f := range fonts {
		if f.Regular = find(f.Regular); f.Regular == "" {
			continue
		}
		f.Bold, f.Italic, f.BoldItalic = find(f.Bold), find(f.Italic), find(f.BoldItalic)
		found = append(found, f)
	}
	return found
}

// ChatFontNamed is the installed font Settings picked, the first installed when
// it picked none, and false for the app's own font or one no longer installed.
func ChatFontNamed(name string) (ChatFont, bool) {
	if name == ChatFontApp {
		return ChatFont{}, false
	}
	fonts := ChatFonts()
	for _, f := range fonts {
		if name == "" || f.Name == name {
			return f, true
		}
	}
	return ChatFont{}, false
}
