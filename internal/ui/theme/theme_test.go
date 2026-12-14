package theme

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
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
	if light.Accent != s.Hex("#4B49C8") {
		t.Fatalf("Light accent = %v, want Tamio indigo #4B49C8", light.Accent)
	}
	if dark.Accent != s.Hex("#8583FF") {
		t.Fatalf("Dark accent = %v, want Tamio dark indigo #8583FF", dark.Accent)
	}
	if light.Background != s.Hex("#EEF0F5") || dark.Background != s.Hex("#1B1C1F") {
		t.Fatalf("unexpected window backgrounds: light=%v dark=%v", light.Background, dark.Background)
	}
	if LightGlass().Background != s.Transparent || DarkGlass().Background != s.Transparent {
		t.Fatal("glass themes must keep window background transparent")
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
	if ResolveThemeWith(domain.AppearanceLight, false, true).Background != s.Transparent {
		t.Fatal("ResolveThemeWith(glass=true) must return glass theme")
	}

	if !IsCompact(390) || !IsCompact(719) {
		t.Fatal("widths < 720 must be compact")
	}
	if IsCompact(720) || IsCompact(1280) || IsCompact(0) {
		t.Fatal("widths >= 720 or 0 must not be compact")
	}

	if GaugeTone(20) != ToneOK || GaugeTone(74.9) != ToneOK || GaugeTone(75) != ToneWarn || GaugeTone(89.9) != ToneWarn || GaugeTone(90) != ToneDanger {
		t.Fatalf("unexpected GaugeTone thresholds: 20=%s 74.9=%s 75=%s 89.9=%s 90=%s",
			GaugeTone(20), GaugeTone(74.9), GaugeTone(75), GaugeTone(89.9), GaugeTone(90))
	}
	if UsageColor(50, CSuccess) != CSuccess || UsageColor(75, CSuccess) != CWarning || UsageColor(90, CSuccess) != CDanger {
		t.Fatal("UsageColor must switch at 75% (warning) and 90% (danger)")
	}
}

func TestIconsOSLogosAndFlags(t *testing.T) {
	if len(parsedLucide) < 100 {
		t.Fatalf("expected >= 100 vendored Lucide icons, got %d", len(parsedLucide))
	}
	for name, svg := range parsedLucide {
		w, h := svg.Size()
		if w <= 0 || h <= 0 {
			t.Fatalf("lucide icon %q has invalid size %vx%v", name, w, h)
		}
	}
	if len(parsedOSLogo) != 12 {
		t.Fatalf("expected 12 vendored OS logos, got %d", len(parsedOSLogo))
	}
	for name, svg := range parsedOSLogo {
		w, h := svg.Size()
		if w <= 0 || h <= 0 {
			t.Fatalf("os logo %q has invalid size %vx%v", name, w, h)
		}
	}

	osCases := map[string]string{
		"":                         "",
		"Ubuntu 24.04 LTS":         "os-ubuntu",
		"Debian GNU/Linux 12":      "os-debian",
		"macOS 15.3":               "os-apple",
		"Fedora Linux 41":          "os-fedora",
		"Arch Linux":               "os-archlinux",
		"Alpine Linux v3.20":       "os-alpinelinux",
		"NixOS 24.11":              "os-nixos",
		"Rocky Linux 9.4":          "os-rockylinux",
		"CentOS Stream 9":          "os-centos",
		"FreeBSD 14.1":             "os-freebsd",
		"Windows Server 2022":      "os-windows",
		"Gentoo Custom Kernel 6.8": "os-linux",
	}
	for rel, want := range osCases {
		if got := OSLogoAsset(rel); got != want {
			t.Fatalf("OSLogoAsset(%q) = %q, want %q", rel, got, want)
		}
	}

	if got := Flag("JP Tokyo"); got != "🇯🇵" {
		t.Fatalf("Flag(JP Tokyo) = %q, want 🇯🇵", got)
	}
	if got := Flag("us-sjc-01"); got != "🇺🇸" {
		t.Fatalf("Flag(us-sjc-01) = %q, want 🇺🇸", got)
	}
	if got := Flag("uk-lon-edge"); got != "🇬🇧" {
		t.Fatalf("Flag(uk-lon-edge) = %q, want 🇬🇧", got)
	}
	if got := Flag("prod-web-01"); got != "" {
		t.Fatalf("Flag(prod-web-01) = %q, want empty", got)
	}

	mi := MenuIcon(IconHouse)
	if mi == nil || MenuIcon(IconHouse) != mi {
		t.Fatal("MenuIcon must return cached non-nil ui.MenuIcon")
	}
}

func TestComponentsRenderInteractAndHaveZeroUntrackedReads(t *testing.T) {
	cpu := ui.NewSignal(42.0)
	activeTab := ui.NewSignal("overview")
	segVal := ui.NewSignal("overview")
	tabVal := ui.NewSignal("all")
	searchVal := ui.NewSignal("")
	inputVal := ui.NewSignal("10.0.0.1")
	switchVal := ui.NewSignal(true)
	pickerVal := ui.NewSignal("s3")
	toneSig := ui.NewSignal(ToneOK)
	clicks := 0
	var selectedTab string

	view := func() {
		ui.Themed(Dark()).Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
			PageScaffold("Tamigo Design", ToolbarSpec{
				Leading: func() {
					Picker(pickerVal, []Option[string]{
						{Value: "s3", Label: "All Servers", Icon: IconServer},
						{Value: "prod", Label: "Production", Icon: IconLayers},
					})
				},
				Primary: &ToolbarAction{
					Title:   "New",
					Icon:    IconPlus,
					Primary: true,
					OnClick: func() { clicks++ },
				},
				Search:       searchVal,
				SearchPrompt: "Search servers",
			}, true, nil, func() {
				SectionHeader("Fleet", "Live telemetry", func() {
					Button("Refresh", ButtonPrimary, func() { clicks++ })
					SmallButton("Small", ButtonSecondary, nil)
					ButtonWith("Run", IconPlay, ButtonDanger, ButtonSmall, nil)
					IconButton(IconSettings, "Settings", ButtonGhost, ButtonRegular, nil)
				})
				ui.Row().Style(s.Gap(S3), s.Align(s.Center)).Children(func() {
					Segmented(segVal, []Option[string]{
						{Value: "overview", Label: "Overview"},
						{Value: "processes", Label: "Processes"},
						{Value: "containers", Label: "Containers"},
					}, false)
					Tabs(tabVal, []Option[string]{
						{Value: "all", Label: "All"},
						{Value: "prod", Label: "Prod"},
					})
				})
				TabStrip([]TabItem{
					{ID: "overview", Label: "OverviewTab"},
					{ID: "processes", Label: "ProcessesTab"},
				}, activeTab, func(id string) { selectedTab = id })

				Card(func() {
					CardHead("JP TOKYO-01", func() {
						OSLogo("Ubuntu 24.04 LTS", 12)
						Tag("Production", IconServer, TagAccent)
						Badge("Online", ToneOK)
					})
					ui.Row().Style(s.Gap(S4), s.Align(s.Center)).Children(func() {
						StatusDot(ToneOK, 8)
						DynamicStatusDot(func() Tone { return toneSig.Get() }, 8)
						StatusDotHalo(func() Tone { return toneSig.Get() })
						SymbolTile(IconKeyRound, 28, true)
						KeyHint("⌘K")
						RingGauge(func() float64 { return cpu.Get() / 100 }, func() float64 { return 0.12 }, nil)
						LoadRings(func() [3]float64 { return [3]float64{1.2, 0.9, 0.6} }, func() int { return 4 })
						ShareRing(func() float64 { return 300 }, func() float64 { return 700 })
						FillPill(func() float64 { return 0.68 })
					})
					Box(func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(S3)).Children(func() {
							Fact("Sys", func() string { return "12" }, func() string { return "%" }, CDanger)
							Fact("User", func() string { return "30" }, func() string { return "%" }, CSuccess)
							MetricView(func() string { return "42" }, func() string { return "%" }, false)
						})
						HistoryPills(func() []float64 { return []float64{12, 24, 42, 65, 80, 92, 35, 28} })
						Sparkline(func() []float64 { return []float64{10, 22, 18, 45, 38, 60, 52} }, CAccent, CAccentFill)
						SplitBar(func() []Part {
							return []Part{{Value: 50, Color: CAccent}, {Value: 30, Color: CSeries2}, {Value: 20, Color: CSuccess}}
						})
						Legend("Used", "4.2 GB", CSuccess)
						CoreTile(0, func() float64 { return cpu.Get() })
					})
					GaugeBar("CPU", func() float64 { return cpu.Get() }, func() string {
						return fmt.Sprintf("%.0f%%", cpu.Get())
					})
					DividedStack(
						func() { KeyValueRow("Host", "tokyo-01") },
						func() {
							FormRow("Address", "IP or hostname", func() {
								TextField(inputVal, "10.0.0.1", true)
							})
						},
						func() { SwitchRow("Frosted glass", "Show desktop behind window.", switchVal) },
					)
				})
				EmptyStateIcon(IconContainer, "No containers", "Docker is not installed.", "Retry", func() { clicks += 10 })
			})
		})
	}

	tt := ui.NewTester(view, 1000, 960)
	tt.Frame()

	texts := tt.Texts()
	for _, want := range []string{"Tamigo Design", "Fleet", "Live telemetry", "Online", "42%", "tokyo-01", "No containers", "JP TOKYO-01"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("missing expected text %q in %v", want, texts)
		}
	}

	if err := tt.Click("Refresh"); err != nil {
		t.Fatalf("Click(Refresh): %v", err)
	}
	if err := tt.Click("ProcessesTab"); err != nil {
		t.Fatalf("Click(ProcessesTab): %v", err)
	}
	if err := tt.Click("Containers"); err != nil {
		t.Fatalf("Click(Containers): %v", err)
	}
	if err := tt.Click("Prod"); err != nil {
		t.Fatalf("Click(Prod): %v", err)
	}
	tt.Frame()

	if clicks != 1 {
		t.Fatalf("clicks = %d, want 1", clicks)
	}
	if activeTab.Peek() != "processes" || selectedTab != "processes" {
		t.Fatalf("activeTab=%q selectedTab=%q, want processes", activeTab.Peek(), selectedTab)
	}
	if segVal.Peek() != "containers" {
		t.Fatalf("segVal = %q, want containers", segVal.Peek())
	}
	if tabVal.Peek() != "prod" {
		t.Fatalf("tabVal = %q, want prod", tabVal.Peek())
	}

	cpu.Set(91.0)
	toneSig.Set(ToneDanger)
	tt.Frame()
	if !slices.Contains(tt.Texts(), "91%") {
		t.Fatalf("expected reactive gauges to update to 91%%, got %v", tt.Texts())
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("static effects: %v", static)
	}
}

func renderComponentSheet(t *testing.T, dark bool) {
	t.Helper()
	seg := ui.NewSignal("overview")
	tab := ui.NewSignal("all")
	search := ui.NewSignal("")
	host := ui.NewSignal("10.0.24.10")
	glass := ui.NewSignal(true)
	group := ui.NewSignal("all")

	th := Light()
	if dark {
		th = Dark()
	}

	view := func() {
		ui.Themed(th).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(s.Palette.Background),
		).Children(func() {
			PageScaffold("Tamigo Components", ToolbarSpec{
				Leading: func() {
					Picker(group, []Option[string]{
						{Value: "all", Label: "All Servers", Icon: IconServer},
						{Value: "prod", Label: "Production", Icon: IconLayers},
					})
				},
				Center: func() {
					Tabs(tab, []Option[string]{
						{Value: "all", Label: "Terminal", Icon: IconSquareTerminal},
						{Value: "files", Label: "Files", Icon: IconFolder},
						{Value: "mon", Label: "Monitor", Icon: IconActivity},
					})
				},
				Trailing: func() {
					IconButton(IconImport, "Import", ButtonGhost, ButtonRegular, nil)
					IconButton(IconEye, "Redact", ButtonGhost, ButtonRegular, nil)
				},
				Primary:      &ToolbarAction{Title: "New", Icon: IconPlus, Primary: true},
				Search:       search,
				SearchPrompt: "Search servers",
			}, false, nil, func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(S4), s.Align(s.Start)).Children(func() {
					// Left column: StatusCard specimen + Controls card.
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(S3)).Children(func() {
						Card(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(S2)).Children(func() {
								StatusDot(ToneOK, 7)
								ui.Text("🇯🇵").Style(s.FontSize(15))
								ui.Text("JP TOKYO-01").Style(s.FontSize(13), s.FontWeight(s.Bold), s.LetterSpacing(0.3), s.TextColor(s.Palette.Text))
								OSLogo("Ubuntu 24.04 LTS", 12)
								ui.Text("Ubuntu 24.04 · up 41d 3h").Style(FHelp)
								ui.Spacer()
								IconButton(IconSquareTerminal, "Terminal", ButtonGhost, ButtonSmall, nil)
								IconButton(IconEllipsis, "More", ButtonGhost, ButtonSmall, nil)
							})
							ui.Row().Style(s.Width(s.Fill), s.Height(60), s.Align(s.Center), s.Justify(s.SpaceAround)).Children(func() {
								for _, g := range []struct {
									label string
									used  float64
									cache float64
								}{
									{"CPU", 0.28, 0},
									{"MEM", 0.64, 0.18},
									{"DISK", 0.82, 0},
								} {
									item := g
									ui.Column().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
										RingGauge(func() float64 { return item.used }, func() float64 { return item.cache }, nil)
										ui.Text(item.label).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted))
									})
								}
							})
						}, s.PaddingX(S3), s.PaddingTop(S3), s.PaddingBottom(S2))

						Card(func() {
							CardHead("Controls & Tags", func() { KeyHint("⌘N") })
							ui.Row().Style(s.Gap(S2), s.Align(s.Center), s.Wrap(true)).Children(func() {
								Button("Connect", ButtonPrimary, nil)
								Button("Save", ButtonSecondary, nil)
								Button("Delete", ButtonDanger, nil)
								Button("Cancel", ButtonGhost, nil)
								SmallButton("Edit Server", ButtonSecondary, nil)
							})
							ui.Row().Style(s.Gap(S2), s.Align(s.Center), s.Wrap(true)).Children(func() {
								Tag("Production", IconServer, TagAccent)
								Tag("Tokyo", "", TagNeutral)
								Tag("78% Disk", IconTriangleAlert, TagWarning)
								Tag("Synced", IconCircleCheck, TagSuccess)
								SymbolTile(IconKeyRound, 28, true)
								SymbolTile(IconCloud, 28, false)
							})
							DividedStack(
								func() {
									FormRow("Address", "Hostname or IP address", func() {
										ui.Box().Style(s.Width(180)).Children(func() {
											TextField(host, "10.0.0.1", true)
										})
									})
								},
								func() {
									SwitchRow("Frosted glass", "Desktop shows through cards.", glass)
								},
							)
						})
					})

					// Right column: Inspector-style telemetry card.
					ui.Column().Style(s.Width(440), s.Shrink(0), s.Gap(S3)).Children(func() {
						Card(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(S2)).Children(func() {
								ui.Text("🇯🇵").Style(s.FontSize(14))
								ui.Text("JP TOKYO-01").Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
								ui.Spacer()
								IconButton(IconX, "Close", ButtonGhost, ButtonSmall, nil)
							})
							Segmented(seg, []Option[string]{
								{Value: "overview", Label: "Overview"},
								{Value: "processes", Label: "Processes"},
								{Value: "containers", Label: "Containers"},
								{Value: "activity", Label: "Activity"},
							}, false)
							Box(func() {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(S2)).Children(func() {
									ui.Row().Style(s.Width(84), s.Align(s.Baseline), s.Gap(2)).Children(func() {
										ui.Text("28").Style(s.FontSize(30), s.FontWeight(s.Semibold), FTabular, s.TextColor(s.Palette.Text))
										ui.Text("%").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
									})
									Fact("Sys", func() string { return "6" }, func() string { return "%" }, CDanger)
									Fact("User", func() string { return "21" }, func() string { return "%" }, CSuccess)
									Fact("IO", func() string { return "1" }, func() string { return "%" }, CPurple)
								})
								HistoryPills(func() []float64 {
									return []float64{12, 18, 22, 30, 48, 52, 76, 92, 64, 41, 33, 28, 25, 29, 34, 28}
								})
								ui.Row().Style(s.Width(s.Fill), s.Align(s.End)).Children(func() {
									Fact("Cores", func() string { return "8" }, nil, s.Color{})
									Fact("Idle", func() string { return "72" }, func() string { return "%" }, s.Color{})
									Fact("Uptime", func() string { return "41d 3h" }, nil, s.Color{})
									LoadRings(func() [3]float64 { return [3]float64{1.6, 2.4, 3.1} }, func() int { return 8 })
								})
							})
							Box(func() {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
									Fact("↑/s", func() string { return "1.4" }, func() string { return "MB/s" }, s.Color{})
									Fact("↓/s", func() string { return "8.2" }, func() string { return "MB/s" }, s.Color{})
									ShareRing(func() float64 { return 240 }, func() float64 { return 760 })
								})
								Sparkline(func() []float64 {
									return []float64{18, 24, 32, 28, 44, 62, 54, 71, 48, 59, 64, 52}
								}, CAccent, CAccentFill)
							})
							Box(func() {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(S3)).Children(func() {
									ui.Text("/").Style(s.FontSize(14), s.FontWeight(s.Bold), s.Font("monospace"), s.TextColor(s.Palette.Text))
									UsageBar(func() float64 { return 0.82 }, CSuccess, true, 6)
									FillPill(func() float64 { return 0.82 })
								})
							})
						})
					})
				})
			})
		})
	}

	tt := ui.NewTesterWith(view, 1080, 680, ui.TesterOptions{Dark: dark})
	tt.SetScale(2)
	tt.Frame()

	img := tt.Image()
	if img == nil || img.Bounds().Dx() != 2160 || img.Bounds().Dy() != 1360 {
		t.Fatalf("unexpected rendered image bounds: %v", img.Bounds())
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("component sheet untracked reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("component sheet static effects: %v", static)
	}

	if outDir := os.Getenv("TAMIGO_SHEET_DIR"); outDir != "" {
		name := "component-sheet-light.png"
		if dark {
			name = "component-sheet-dark.png"
		}
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", outDir, err)
		}
		p := filepath.Join(outDir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatalf("create %s: %v", p, err)
		}
		if err := png.Encode(f, img); err != nil {
			_ = f.Close()
			t.Fatalf("encode %s: %v", p, err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close %s: %v", p, err)
		}
	}
}

func TestComponentSheetLightAndDark(t *testing.T) {
	renderComponentSheet(t, false)
	renderComponentSheet(t, true)
}
