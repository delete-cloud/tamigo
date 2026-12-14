//go:build (darwin && !ios) || (linux && !android) || windows

// Package desktopffi isolates the desktop-only mygo-plugin.json manifest and
// Rust cdylib crate so mobile builds (iOS/Android) never pull desktop Cargo
// cdylib packaging into their dependency graph.
package desktopffi

import (
	_ "embed"
	"path/filepath"
	"runtime"
)

//go:embed mygo-plugin.json
var Manifest []byte

// Dir returns the absolute package directory containing mygo-plugin.json.
func Dir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return ""
	}
	return filepath.Dir(file)
}
