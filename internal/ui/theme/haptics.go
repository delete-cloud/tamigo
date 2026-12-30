package theme

import (
	"runtime"

	"github.com/egoist/mygo"
)

func SelectionHaptic() {
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		mygo.Haptics.Selection()
	}
}

func ConnectedHaptic() {
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		mygo.Haptics.Success()
	}
}
