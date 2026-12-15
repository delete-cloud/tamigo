package i18n

import (
	"errors"
	"regexp"
	"slices"
	"strings"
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

func TestFormatPlaceholdersValidGoSyntaxAndFormatting(t *testing.T) {
	cat, err := NewCatalog()
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}

	cStylePositional := regexp.MustCompile(`%\d+\$`)
	for _, loc := range SupportedLocales() {
		keys, err := cat.Keys(loc)
		if err != nil {
			t.Fatalf("Keys(%q): %v", loc, err)
		}
		for _, k := range keys {
			val, err := cat.Lookup(loc, k)
			if err != nil {
				t.Fatalf("Lookup(%q, %q): %v", loc, k, err)
			}
			if cStylePositional.MatchString(val) {
				t.Errorf("locale %q key %q uses invalid C-style positional specifier: %q", loc, k, val)
			}
		}
	}

	// Verify exact formatting of host-key mismatch and process-kill keys in both locales.
	if err := cat.SetLocale(LocaleZHCN); err != nil {
		t.Fatalf("SetLocale(zh-CN): %v", err)
	}
	mitmZH := cat.Tf(KeyFilesMITMDetail, "ssh-ed25519", "SHA256:abc123", "prod.example.com", 2222)
	wantMITMZH := "服务器 prod.example.com:2222 提供的 ssh-ed25519 SHA256:abc123 与已保存主机密钥不匹配。若服务器已重装，请前往设置 → 已知主机移除旧记录。"
	if strings.Contains(mitmZH, "%!(") || mitmZH != wantMITMZH {
		t.Errorf("zh-CN KeyFilesMITMDetail = %q, want %q", mitmZH, wantMITMZH)
	}

	killPromptZH := cat.Tf(KeyInspectorConfirmKillPrompt, "TERM", 4321)
	wantKillPromptZH := "确定向 PID 4321 发送 SIGTERM？"
	if strings.Contains(killPromptZH, "%!(") || killPromptZH != wantKillPromptZH {
		t.Errorf("zh-CN KeyInspectorConfirmKillPrompt = %q, want %q", killPromptZH, wantKillPromptZH)
	}

	sentSigZH := cat.Tf(KeyInspectorSentSignal, "KILL", 9876)
	wantSentSigZH := "已向 PID 9876 发送 SIGKILL"
	if strings.Contains(sentSigZH, "%!(") || sentSigZH != wantSentSigZH {
		t.Errorf("zh-CN KeyInspectorSentSignal = %q, want %q", sentSigZH, wantSentSigZH)
	}

	if err := cat.SetLocale(LocaleEN); err != nil {
		t.Fatalf("SetLocale(en): %v", err)
	}
	for name, formatted := range map[string]string{
		"en.mitm_detail":         cat.Tf(KeyFilesMITMDetail, "ssh-ed25519", "SHA256:abc123", "prod.example.com", 2222),
		"en.confirm_kill_prompt": cat.Tf(KeyInspectorConfirmKillPrompt, "TERM", 4321),
		"en.sent_signal":         cat.Tf(KeyInspectorSentSignal, "KILL", 9876),
	} {
		if strings.Contains(formatted, "%!(") {
			t.Errorf("%s contains format error: %q", name, formatted)
		}
	}
}
