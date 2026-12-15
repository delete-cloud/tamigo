package i18n

import (
	"errors"
	"slices"
	"testing"
)

func TestCatalogParityAndTypedKeys(t *testing.T) {
	cat, err := NewCatalog()
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}

	enKeys, err := cat.Keys(LocaleEN)
	if err != nil {
		t.Fatalf("Keys(en): %v", err)
	}
	zhKeys, err := cat.Keys(LocaleZHCN)
	if err != nil {
		t.Fatalf("Keys(zh-CN): %v", err)
	}
	if !slices.Equal(enKeys, zhKeys) {
		t.Fatalf("locale key mismatch:\nen=%v\nzh-CN=%v", enKeys, zhKeys)
	}
	if len(enKeys) < 150 {
		t.Fatalf("expected expanded i18n catalog (>=150 keys), got %d", len(enKeys))
	}
	for _, loc := range SupportedLocales() {
		for _, k := range enKeys {
			v, err := cat.Lookup(loc, k)
			if err != nil || v == "" {
				t.Errorf("Lookup(%q, %q) = (%q, %v)", loc, k, v, err)
			}
		}
	}

	allTypedKeys := []Key{
		KeyAppName, KeyAppTagline,
		KeyNavHome, KeyNavManage, KeyNavSessions, KeyNavServers,
		KeyNavTerminal, KeyNavFiles, KeyNavMonitor,
		KeyNavIdentities, KeyNavSnippets, KeyNavPortForwards,
		KeyNavSettings, KeyNavMore,
		KeyHomeTitle, KeyHomeEmpty,
		KeyServersAdd, KeyServersImportSSHConfig,
		KeyBackupTitle, KeyBackupSyncNow,
		KeyBackupStatusOff, KeyBackupStatusIdle, KeyBackupStatusSyncing,
		KeyBackupStatusSynced, KeyBackupStatusLocked, KeyBackupStatusFailed,
		KeyMCPTitle, KeyMCPApprovalPrompt,
		KeyCommonSave, KeyCommonCancel, KeyCommonDelete,
	}
	for _, loc := range SupportedLocales() {
		for _, k := range allTypedKeys {
			v, err := cat.Lookup(loc, k)
			if err != nil || v == "" {
				t.Errorf("Lookup(%q, %q) = (%q, %v)", loc, k, v, err)
			}
		}
	}

	// Verify strict missing-key and unsupported-locale errors (zero silent fallback).
	if _, err := cat.Lookup(LocaleEN, Key("nonexistent.key")); !errors.Is(err, ErrMissingKey) {
		t.Fatalf("Lookup missing key = %v, want ErrMissingKey", err)
	}
	if err := cat.SetLocale(Locale("fr-FR")); !errors.Is(err, ErrUnsupportedLocale) {
		t.Fatalf("SetLocale(fr-FR) = %v, want ErrUnsupportedLocale", err)
	}

	if got := cat.T(KeyAppName); got != "Tamigo" {
		t.Fatalf("T(KeyAppName) = %q, want Tamigo", got)
	}
	// Verify formatting and locale switching.
	if err := cat.SetLocale(LocaleZHCN); err != nil {
		t.Fatalf("SetLocale(zh-CN): %v", err)
	}
	if got := cat.T(KeyNavServers); got != "服务器" {
		t.Fatalf("T(KeyNavServers) in zh-CN = %q, want 服务器", got)
	}
	if got := cat.Tf(KeyMCPApprovalPrompt, "codex", "run_command"); got != "Agent codex 请求授权执行 run_command" {
		t.Fatalf("Tf(KeyMCPApprovalPrompt) = %q", got)
	}
}

func TestParseLocale(t *testing.T) {
	cases := map[string]Locale{
		"en":         LocaleEN,
		"en-US":      LocaleEN,
		"zh":         LocaleZHCN,
		"zh-CN":      LocaleZHCN,
		"zh_CN":      LocaleZHCN,
		"zh-Hans":    LocaleZHCN,
		"zh-Hans-CN": LocaleZHCN,
	}
	for tag, want := range cases {
		got, err := ParseLocale(tag)
		if err != nil || got != want {
			t.Errorf("ParseLocale(%q) = (%q, %v), want (%q, nil)", tag, got, err, want)
		}
	}
	if _, err := ParseLocale("ja-JP"); !errors.Is(err, ErrUnsupportedLocale) {
		t.Errorf("ParseLocale(ja-JP) = %v, want ErrUnsupportedLocale", err)
	}
}
