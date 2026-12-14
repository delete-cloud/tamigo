package theme

import (
	"fmt"
	"slices"
	"testing"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestThemeTokensAndBreakpoints(t *testing.T) {
	light := Light()
	dark := Dark()
	if light.Dark {
		t.Fatal("Light().Dark must be false")
	}
	if !dark.Dark {
		t.Fatal("Dark().Dark must be true")
	}
	if ResolveTheme(domain.AppearanceLight, true).Dark {
		t.Fatal("AppearanceLight must resolve to light theme even when systemDark=true")
	}
	if !ResolveTheme(domain.AppearanceDark, false).Dark {
		t.Fatal("AppearanceDark must resolve to dark theme even when systemDark=false")
	}
	if !ResolveTheme(domain.AppearanceSystem, true).Dark || ResolveTheme(domain.AppearanceSystem, false).Dark {
		t.Fatal("AppearanceSystem must follow systemDark")
	}

	if !IsCompact(390) || !IsCompact(719) {
		t.Fatal("widths < 720 must be compact")
	}
	if IsCompact(720) || IsCompact(1280) || IsCompact(0) {
		t.Fatal("widths >= 720 or 0 must not be compact")
	}

	if GaugeTone(20) != ToneOK || GaugeTone(75) != ToneWarn || GaugeTone(92) != ToneDanger {
		t.Fatalf("unexpected GaugeTone thresholds: 20=%s 75=%s 92=%s", GaugeTone(20), GaugeTone(75), GaugeTone(92))
	}
}

func TestComponentsRenderInteractAndHaveZeroUntrackedReads(t *testing.T) {
	cpu := ui.NewSignal(42.0)
	activeTab := ui.NewSignal("overview")
	toneSig := ui.NewSignal(ToneOK)
	clicks := 0
	var selectedTab string

	view := func() {
		ui.Themed(Dark()).Style(PageStyle).Children(func() {
			SectionHeader("Fleet", "Live telemetry", func() {
				Button("Refresh", ButtonPrimary, func() { clicks++ })
				Button("Danger", ButtonDanger, nil)
				Button("Ghost", ButtonGhost, nil)
			})
			TabStrip([]TabItem{
				{ID: "overview", Label: "Overview"},
				{ID: "processes", Label: "Processes"},
			}, activeTab, func(id string) { selectedTab = id })
			Card(func() {
				ui.Row().Style(s.Gap(SpaceSM), s.Align(s.Center)).Children(func() {
					StatusDot(ToneOK, 8)
					DynamicStatusDot(func() Tone { return toneSig.Get() }, 8)
					Badge("Online", ToneOK)
				})
				GaugeBar("CPU", func() float64 { return cpu.Get() }, func() string {
					return fmt.Sprintf("%.0f%%", cpu.Get())
				})
				KeyValueRow("Host", "tokyo-01")
			})
			EmptyState("No containers", "Docker is not installed.", func() {
				Button("Retry", ButtonSecondary, func() { clicks += 10 })
			})
		})
	}

	tt := ui.NewTester(view, 900, 700)
	tt.Frame()

	texts := tt.Texts()
	for _, want := range []string{"Fleet", "Live telemetry", "Online", "42%", "tokyo-01", "No containers"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("missing expected text %q in %v", want, texts)
		}
	}

	if err := tt.Click("Refresh"); err != nil {
		t.Fatalf("Click(Refresh): %v", err)
	}
	if err := tt.Click("Processes"); err != nil {
		t.Fatalf("Click(Processes): %v", err)
	}
	tt.Frame()

	if clicks != 1 {
		t.Fatalf("clicks = %d, want 1", clicks)
	}
	if activeTab.Peek() != "processes" || selectedTab != "processes" {
		t.Fatalf("activeTab=%q selectedTab=%q, want processes", activeTab.Peek(), selectedTab)
	}

	cpu.Set(91.0)
	toneSig.Set(ToneDanger)
	tt.Frame()
	if !slices.Contains(tt.Texts(), "91%") {
		t.Fatalf("expected reactive GaugeBar to update to 91%%, got %v", tt.Texts())
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("static effects: %v", static)
	}
}
