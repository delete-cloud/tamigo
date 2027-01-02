package ssh

import "testing"

func TestIsRouterOSVersion(t *testing.T) {
	for version, want := range map[string]bool{
		"SSH-2.0-ROSSSH":                  true,
		"SSH-2.0-ROSSSH\r\n":              true,
		"SSH-2.0-ROSSSH 7.25":             true,
		"SSH-2.0-OpenSSH_9.9":             false,
		"SSH-2.0-OpenSSH_9.9 ROSSSH":      false,
		"SSH-2.0-OpenSSH_for_Windows_9.5": false,
		"SSH-2.0-ROSSSHD":                 false,
		"":                                false,
	} {
		if got := isRouterOSVersion(version); got != want {
			t.Errorf("isRouterOSVersion(%q) = %v, want %v", version, got, want)
		}
	}
}

func TestIsWindowsVersion(t *testing.T) {
	for version, want := range map[string]bool{
		"SSH-2.0-OpenSSH_for_Windows_9.5":     true,
		"SSH-2.0-OpenSSH_for_Windows_9.5\r\n": true,
		"SSH-2.0-OpenSSH_9.9":                 false,
		"SSH-2.0-OpenSSH_9.9 for_Windows":     false,
		"SSH-2.0-ROSSSH":                      false,
		"":                                    false,
	} {
		if got := isWindowsVersion(version); got != want {
			t.Errorf("isWindowsVersion(%q) = %v, want %v", version, got, want)
		}
	}
}
