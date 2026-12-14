package main

import (
	"slices"
	"testing"

	"github.com/delete-cloud/tamio-go/internal/i18n"
	"github.com/egoist/mygo/ui"
)

func TestShellNavigationAndLocaleSwitch(t *testing.T) {
	cat, err := i18n.NewCatalog()
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	st := &shellState{
		catalog: cat,
		locale:  ui.NewSignal(i18n.LocaleEN),
		section: ui.NewSignal(sectionHome),
	}

	tt := ui.NewTester(st.view, 960, 640)
	tt.Frame()

	texts := tt.Texts()
	if !slices.Contains(texts, "Tamio") || !slices.Contains(texts, "Servers") {
		t.Fatalf("expected initial English UI texts, got: %v", texts)
	}

	if err := tt.Click("Servers"); err != nil {
		t.Fatalf("Click(Servers): %v", err)
	}
	tt.Frame()
	if got := st.section.Peek(); got != sectionServers {
		t.Fatalf("section after clicking Servers = %q, want %q", got, sectionServers)
	}

	if err := tt.Click("简体中文"); err != nil {
		t.Fatalf("Click(简体中文): %v", err)
	}
	tt.Frame()
	if got := st.locale.Peek(); got != i18n.LocaleZHCN {
		t.Fatalf("locale after toggle = %q, want %q", got, i18n.LocaleZHCN)
	}
	zhTexts := tt.Texts()
	if !slices.Contains(zhTexts, "服务器") || !slices.Contains(zhTexts, "概览") {
		t.Fatalf("expected Chinese UI texts after toggle, got: %v", zhTexts)
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("unexpected static effects: %v", static)
	}
}
