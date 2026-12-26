//go:build !android && !ios

package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Go compilation alone misses unsupported native libraries. MyGo packages
// plugins based on the target's transitive imports, even for unused UI paths.
func TestMobileBuildExcludesDesktopTerminal(t *testing.T) {
	for _, target := range []string{"android", "ios"} {
		t.Run(target, func(t *testing.T) {
			cmd := exec.Command("go", "list", "-deps", ".")
			cmd.Env = append(os.Environ(), "GOOS="+target, "GOARCH=arm64", "CGO_ENABLED=1")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("list mobile dependencies: %v\n%s", err, out)
			}
			for _, pkg := range strings.Fields(string(out)) {
				if pkg == "github.com/egoist/mygo/plugins/terminal" {
					t.Fatalf("%s/arm64 cannot bundle libghostty-vt; use the WebView terminal", target)
				}
			}
		})
	}
}
