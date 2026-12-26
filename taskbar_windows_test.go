//go:build cursors && cgo && !ci

package main

import (
	"debug/pe"
	"os"
	"strings"
	"testing"
)

// The off-screen UI tests do not link Fyne's Windows driver. This test runs
// with the native driver and the app's resources, without opening a window.
func TestTaskbarLoadsWithDefaultWindowsControls(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f, err := pe.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	imports, err := f.ImportedSymbols()
	if err != nil {
		t.Fatal(err)
	}
	var hooked bool
	for _, symbol := range imports {
		name, dll, _ := strings.Cut(symbol, ":")
		if !strings.EqualFold(dll, "comctl32.dll") {
			continue
		}
		switch name {
		case "SetWindowSubclass":
			hooked = true
		case "GetWindowSubclass":
			t.Error("GetWindowSubclass prevents startup with Common Controls 5.82")
		}
	}
	if !hooked {
		t.Fatal("native taskbar hook missing from the Windows test executable")
	}
}
