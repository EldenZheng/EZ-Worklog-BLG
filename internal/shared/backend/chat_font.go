package backend

import (
	"os"
	"path/filepath"
	"runtime"
)

// ChatFont is a font the chats' messages can be set in, by its files. Bold,
// Italic and BoldItalic are "" where the font has no such face; the regular one
// stands in. Bold is Regular again for a font with every weight in that file.
type ChatFont struct {
	Name                              string
	Regular, Bold, Italic, BoldItalic string
}

// terminalFonts are the fonts of that system's terminals, the first one wanted
// first, by the names of their files: Cascadia Mono in Windows Terminal, where
// PowerShell runs, Consolas in VS Code's, and Monaco on a Mac.
func terminalFonts(goos string) (dirs []string, fonts []ChatFont) {
	switch goos {
	case "windows":
		dirs = []string{filepath.Join(OrDefault(os.Getenv("WINDIR"), `C:\Windows`), "Fonts")}
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			dirs = append(dirs, filepath.Join(local, "Microsoft", "Windows", "Fonts"))
		}
		fonts = []ChatFont{
			{"Cascadia Mono", "CascadiaMono.ttf", "CascadiaMono.ttf", "", ""},
			{"Consolas", "consola.ttf", "consolab.ttf", "consolai.ttf", "consolaz.ttf"},
		}
	case "darwin":
		dirs = []string{"/System/Library/Fonts/Supplemental", "/Library/Fonts", "/System/Library/Fonts"}
		fonts = []ChatFont{{"Monaco", "Monaco.ttf", "", "", ""}}
	}
	return dirs, fonts
}

// TerminalFont is the terminal's font the chats are set in, with the full paths
// of its files. False where none is installed: the app's own is used then.
func TerminalFont() (ChatFont, bool) {
	dirs, fonts := terminalFonts(runtime.GOOS)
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
	for _, f := range fonts {
		if f.Regular = find(f.Regular); f.Regular != "" {
			f.Bold, f.Italic, f.BoldItalic = find(f.Bold), find(f.Italic), find(f.BoldItalic)
			return f, true
		}
	}
	return ChatFont{}, false
}
