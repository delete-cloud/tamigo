package settings

import (
	"image/color"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	pluginterm "github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func newParitySettingsTester(t *testing.T, app *state.AppState, w, h float32, dark bool) *ui.Tester {
	t.Helper()
	app.ActiveRoute.Set(state.RouteSettings)
	tt := ui.NewTesterWith(func() {
		th := theme.Light()
		if dark {
			th = theme.Dark()
		}
		ui.Themed(th).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { Page(app) })
	}, w, h, ui.TesterOptions{Dark: dark})
	t.Cleanup(func() { tt.Close() })
	tt.Frame()
	return tt
}

// clickSettingsLabel clicks a labeled/text element, scrolling the detail pane
// (not the sidebar or preview card) when the element is below/above the fold.
func clickSettingsLabel(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	var lastErr error
	var lastRect ui.Rect
	for attempt := 0; attempt < 10; attempt++ {
		err := tt.Click(label)
		if err == nil {
			tt.Frame()
			return
		}
		lastErr = err
		r, ok := tt.Find(label)
		lastRect = r
		if !ok {
			t.Fatalf("label %q not mounted: %v; texts=%v", label, err, tt.Texts())
		}
		if r.X+r.W <= theme.SettingsColumn {
			t.Fatalf("click %q matched sidebar item (rect %+v, err %v)", label, r, err)
		}
		// Precise wheel dy shifts content Y by -dy: positive dy reveals lower rows.
		dy := (r.Y + r.H/2) - 420
		if math.Abs(float64(dy)) < 40 {
			dy = 100
		}
		tt.Scroll(ui.Point{X: 430, Y: 400}, 0, dy)
		tt.Frame()
	}
	t.Fatalf("click %q did not succeed after scrolling: lastRect=%+v lastErr=%v", label, lastRect, lastErr)
}

func rectInsideWindow(r ui.Rect, w, h float32) bool {
	return r.W > 0 && r.H > 0 && r.X >= 0 && r.Y >= 0 && r.X+r.W <= w+0.5 && r.Y+r.H <= h+0.5
}

func swatchPixel(t *testing.T, tt *ui.Tester, label string) color.RGBA {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("swatch %q missing", label)
	}
	img := tt.Image()
	x := int(r.X + r.W/2)
	y := int(r.Y + r.H/2)
	if x < 0 || y < 0 || x >= img.Bounds().Dx() || y >= img.Bounds().Dy() {
		t.Fatalf("swatch %q center (%d,%d) outside image %v", label, x, y, img.Bounds())
	}
	return img.RGBAAt(x, y)
}

func hasPreviewMounted(tt *ui.Tester) bool {
	_, ok := tt.Find("SettingsTerminalPreview")
	return ok
}

func TestNormalizeSettingsTabAndTreeContract(t *testing.T) {
	cases := map[string]string{
		"general":    tabGeneral,
		"connection": tabConnection,
		"backup":     tabBackup,
		"mcp":        tabMCP,
		"text":       tabText,
		"colors":     tabColors,
		"cursor":     tabCursor,
		"window":     tabWindow,
		"input":      tabInput,
		"keyboard":   tabKeyboard,
		"advanced":   tabAdvanced,
		"about":      tabAbout,
		"appearance": tabGeneral,
		"terminal":   tabText,
		"security":   tabConnection,
		"ssh":        tabConnection,
		"":           tabGeneral,
		"  text  ":   tabText,
		"bogus-tab":  tabGeneral,
	}
	for in, want := range cases {
		if got := normalizeSettingsTab(in); got != want {
			t.Errorf("normalizeSettingsTab(%q) = %q, want %q", in, got, want)
		}
	}

	wantOrder := []string{
		tabGeneral, tabConnection, tabBackup, tabMCP,
		tabText, tabColors, tabCursor, tabWindow, tabInput, tabKeyboard, tabAdvanced,
		tabAbout,
	}
	if len(settingsCategories) != len(wantOrder) {
		t.Fatalf("settingsCategories len = %d, want %d", len(settingsCategories), len(wantOrder))
	}
	for i, wantID := range wantOrder {
		if settingsCategories[i].id != wantID {
			t.Fatalf("category[%d].id = %q, want %q", i, settingsCategories[i].id, wantID)
		}
		wantPreviews := wantID == tabText || wantID == tabColors || wantID == tabCursor || wantID == tabWindow
		if settingsCategories[i].previews != wantPreviews || categoryPreviews(wantID) != wantPreviews {
			t.Errorf("category %q previews mismatch: struct=%v fn=%v want=%v",
				wantID, settingsCategories[i].previews, categoryPreviews(wantID), wantPreviews)
		}
		wantSection := sectionApp
		if i >= 4 && i <= 10 {
			wantSection = sectionTerminal
		} else if i == 11 {
			wantSection = ""
		}
		if settingsCategories[i].section != wantSection {
			t.Errorf("category %q section = %q, want %q", wantID, settingsCategories[i].section, wantSection)
		}
	}

	termWant := []struct {
		id     string
		icon   theme.IconName
		en, zh string
	}{
		{tabText, theme.IconType, "Text", "文本"},
		{tabColors, theme.IconPalette, "Colors", "颜色"},
		{tabCursor, theme.IconTextCursor, "Cursor", "光标"},
		{tabWindow, theme.IconAppWindow, "Window", "窗口"},
		{tabInput, theme.IconMousePointer, "Mouse & Clipboard", "鼠标与剪贴板"},
		{tabKeyboard, theme.IconKeyboard, "Keyboard", "键盘"},
		{tabAdvanced, theme.IconSlidersHoriz, "Advanced", "高级"},
	}
	for i, w := range termWant {
		c := settingsCategories[4+i]
		if c.icon != w.icon || c.labelEN != w.en || c.labelZH != w.zh {
			t.Errorf("terminal category %d = {icon:%v en:%q zh:%q}, want {%v %q %q}", i, c.icon, c.labelEN, c.labelZH, w.icon, w.en, w.zh)
		}
	}
	if settingsCategories[2].icon != theme.IconCloud || settingsCategories[2].labelEN != "OpenDAL Backup" || settingsCategories[2].labelZH != "OpenDAL 加密备份" {
		t.Errorf("backup category labels/icons changed: %+v", settingsCategories[2])
	}
	if settingsCategories[3].labelEN != "MCP & Approvals" || settingsCategories[3].labelZH != "MCP 与审批" || settingsCategories[3].icon != theme.IconSparkles {
		t.Errorf("mcp category labels/icons changed: %+v", settingsCategories[3])
	}
	if settingsCategories[0].icon != theme.IconSettings || settingsCategories[1].icon != theme.IconNetwork || settingsCategories[11].icon != theme.IconInfo {
		t.Errorf("general/connection/about icons mismatch")
	}
}

func TestSettingsDefaultGeneralAndTreeLabels(t *testing.T) {
	for _, dark := range []bool{false, true} {
		app := newTestApp(t, nil)
		tt := newParitySettingsTester(t, app, 1280, 820, dark)
		if !tt.HasExactText("Appearance & Language") || !tt.HasExactText("Sessions") || !tt.HasExactText("Files") {
			t.Fatalf("default general body missing groups (dark=%v): %v", dark, tt.Texts())
		}
		for _, s := range []string{"App", "Terminal", "General", "Connection", "OpenDAL Backup", "MCP & Approvals", "Text", "Colors", "Cursor", "Window", "Mouse & Clipboard", "Keyboard", "Advanced", "About"} {
			if !tt.HasExactText(s) {
				t.Errorf("missing sidebar label/section %q (dark=%v)", s, dark)
			}
		}
		if hasPreviewMounted(tt) || tt.HasExactText("Preview") {
			t.Fatalf("preview must not mount on general (dark=%v)", dark)
		}

		app.Locale.Set(i18n.LocaleZHCN)
		tt.Frame()
		for _, s := range []string{"应用", "终端", "通用", "连接", "OpenDAL 加密备份", "MCP 与审批", "文本", "颜色", "光标", "窗口", "鼠标与剪贴板", "键盘", "高级", "关于", "外观与语言"} {
			if !tt.HasExactText(s) {
				t.Errorf("missing ZH label %q (dark=%v): %v", s, dark, tt.Texts())
			}
		}
		assertNoReactiveBugs(t, tt)
	}
}

func TestSettingsOpenSettingsTabCompatibility(t *testing.T) {
	cases := []struct {
		req         string
		wantBody    string
		wantPreview bool
	}{
		{"appearance", "Appearance & Language", false},
		{"security", "SSH Connection Defaults", false},
		{"ssh", "SSH Connection Defaults", false},
		{"terminal", "Font family", true},
		{"general", "Appearance & Language", false},
		{"connection", "SSH Connection Defaults", false},
		{"colors", "All Ghostty themes", true},
		{"cursor", "Cursor shape", true},
		{"window", "Background opacity", true},
		{"input", "Right-click action", false},
		{"keyboard", "Built-in Shortcuts (Read-only)", false},
		{"advanced", "Scrollback limit", false},
		{"backup", "End-to-End Encryption (E2EE v3)", false},
		{"mcp", "MCP Server", false},
		{"about", "Runtime & License", false},
	}
	for _, tc := range cases {
		t.Run(tc.req, func(t *testing.T) {
			app := newTestApp(t, nil)
			tt := newParitySettingsTester(t, app, 1280, 820, false)
			app.OpenSettingsTab(tc.req)
			tt.Frame()
			if !tt.HasExactText(tc.wantBody) {
				t.Fatalf("OpenSettingsTab(%q): missing body marker %q", tc.req, tc.wantBody)
			}
			if got := hasPreviewMounted(tt); got != tc.wantPreview {
				t.Fatalf("OpenSettingsTab(%q): preview mounted = %v, want %v", tc.req, got, tc.wantPreview)
			}
			assertNoReactiveBugs(t, tt)
		})
	}

	// Before-mount request path (shell deep link before Settings mounts).
	app := newTestApp(t, nil)
	app.OpenSettingsTab("terminal")
	tt := newParitySettingsTester(t, app, 1280, 820, false)
	if !tt.HasExactText("Font family") || !hasPreviewMounted(tt) {
		t.Fatal("pre-mount OpenSettingsTab(\"terminal\") did not land on Text with preview")
	}
	assertNoReactiveBugs(t, tt)
}

func TestSettingsPreviewVisibilityMatrixAndWidthThreshold(t *testing.T) {
	app := newTestApp(t, nil)
	tt := newParitySettingsTester(t, app, 1280, 820, false)

	wantPreview := map[string]bool{
		"General": false, "Connection": false, "OpenDAL Backup": false, "MCP & Approvals": false,
		"Text": true, "Colors": true, "Cursor": true, "Window": true,
		"Mouse & Clipboard": false, "Keyboard": false, "Advanced": false, "About": false,
	}
	order := []string{"General", "Text", "Colors", "Cursor", "Window", "Mouse & Clipboard", "Keyboard", "Advanced", "Connection", "OpenDAL Backup", "MCP & Approvals", "About"}
	for _, catLabel := range order {
		if err := tt.Click(catLabel); err != nil {
			t.Fatalf("click sidebar %q: %v", catLabel, err)
		}
		tt.Frame()
		want := wantPreview[catLabel]
		if got := hasPreviewMounted(tt); got != want {
			t.Fatalf("category %q: preview mounted = %v, want %v", catLabel, got, want)
		}
		if want {
			pr, _ := tt.Find("SettingsTerminalPreview")
			if !rectInsideWindow(pr, 1280, 820) || math.Abs(float64(pr.W-320)) > 0.5 {
				t.Fatalf("preview rect out of bounds or wrong width on %q: %+v", catLabel, pr)
			}
			if cr, ok := tt.Find("TerminalPreviewCursor"); !ok || !rectInsideWindow(cr, 1280, 820) {
				t.Fatalf("cursor sample missing/outside on %q: %+v ok=%v", catLabel, cr, ok)
			}
			for _, lbl := range paletteSwatchLabels() {
				if r, ok := tt.Find(lbl); !ok || !rectInsideWindow(r, 1280, 820) {
					t.Fatalf("palette swatch %q missing/outside on %q", lbl, catLabel)
				}
			}
		}
	}

	// Preview hidden during search and restored on clear.
	if err := tt.Click("Text"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Focus("Search settings"); err != nil {
		t.Fatal(err)
	}
	tt.Type("font")
	tt.Frame()
	if hasPreviewMounted(tt) || tt.HasExactText("Preview") {
		t.Fatal("preview should be hidden while searching")
	}
	clickSettingsLabel(t, tt, "Clear search")
	if !hasPreviewMounted(tt) || !tt.HasExactText("Preview") {
		t.Fatal("preview should reappear after clearing search on Text")
	}

	// Width threshold on Page root box: <980 hidden, >=980 shown, non-compact.
	// Element.Size publishes after present, so run a second frame to lay out.
	tt.Resize(979, 820)
	tt.Frame()
	if hasPreviewMounted(tt) {
		t.Fatal("preview must be hidden below 980pt settings root width")
	}
	tt.Resize(980, 820)
	tt.Frame()
	if !hasPreviewMounted(tt) {
		t.Fatal("preview must be shown at 980pt settings root width")
	}
	tt.Resize(390, 844)
	tt.Frame()
	if hasPreviewMounted(tt) {
		t.Fatal("preview must be hidden on compact width")
	}
	tt.Resize(1280, 820)
	tt.Frame()
	if !hasPreviewMounted(tt) {
		t.Fatal("preview must return when widened back to 1280")
	}
	assertNoReactiveBugs(t, tt)
}

func TestSettingsPreviewThresholdUsesSettingsRootBesideShellSidebar(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, loc := range []i18n.Locale{i18n.LocaleEN, i18n.LocaleZHCN} {
			app := newTestApp(t, nil)
			if err := app.SetLocale(loc); err != nil {
				t.Fatal(err)
			}
			app.ActiveRoute.Set(state.RouteSettings)
			app.SettingsTabRequest.Set("colors")
			tt := ui.NewTesterWith(func() {
				th := theme.Light()
				if dark {
					th = theme.Dark()
				}
				ui.Themed(th).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					// Mirror app.Shell's floating sidebar span (232pt) beside Settings.
					ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
						ui.Box().Style(s.Width(theme.SidebarSpan), s.Shrink(0), s.Height(s.Fill))
						Page(app)
					})
				})
			}, 980, 820, ui.TesterOptions{Dark: dark})
			tt.Frame()
			tt.Frame()

			// Window width 980 -> settings root width = 980-232 = 748 (<980): preview hidden,
			// detail keeps wide column with no clipped Preset options.
			if hasPreviewMounted(tt) {
				t.Fatalf("dark=%v loc=%v: preview must not mount at window 980 beside shell sidebar (settings root 748pt)", dark, loc)
			}
			for _, lbl := range []string{presetOptionLabel(loc, "tamigo"), presetOptionLabel(loc, "auto"), presetOptionLabel(loc, "light"), presetOptionLabel(loc, "dark")} {
				r, ok := tt.Find(lbl)
				if !ok || !rectInsideWindow(r, 980, 820) {
					t.Fatalf("dark=%v loc=%v window=980: preset label %q missing or outside window: %+v ok=%v", dark, loc, lbl, r, ok)
				}
			}

			// Just below root threshold (window = 232 + 979 = 1211): still hidden.
			tt.Resize(1211, 820)
			tt.Frame()
			if hasPreviewMounted(tt) {
				t.Fatalf("dark=%v loc=%v: preview shown at settings root 979pt", dark, loc)
			}

			// Exact root threshold (window = 232 + 980 = 1212): shown with 320pt card and
			// all Preset + Window segmented options fitting left of the preview.
			tt.Resize(1212, 820)
			tt.Frame()
			if !hasPreviewMounted(tt) {
				t.Fatalf("dark=%v loc=%v: preview hidden at settings root 980pt", dark, loc)
			}
			pr, _ := tt.Find("SettingsTerminalPreview")
			if math.Abs(float64(pr.W-320)) > 0.5 || !rectInsideWindow(pr, 1212, 820) {
				t.Fatalf("dark=%v loc=%v: preview rect wrong: %+v", dark, loc, pr)
			}
			assertLabelsLeftOfPreview := func(labels []string) {
				t.Helper()
				for _, lbl := range labels {
					r, ok := tt.Find(lbl)
					if !ok || !rectInsideWindow(r, 1212, 820) || r.X+r.W > pr.X+0.5 {
						t.Fatalf("dark=%v loc=%v label %q overlaps preview or outside window: %+v preview=%+v ok=%v", dark, loc, lbl, r, pr, ok)
					}
				}
			}
			assertLabelsLeftOfPreview([]string{
				presetOptionLabel(loc, "tamigo"),
				presetOptionLabel(loc, "auto"),
				presetOptionLabel(loc, "light"),
				presetOptionLabel(loc, "dark"),
			})

			app.SettingsTabRequest.Set("window")
			tt.Frame()
			tt.Frame()
			assertLabelsLeftOfPreview([]string{
				trLoc(loc, "Background", "背景色"),
				trLoc(loc, "Extend", "延伸边缘"),
				trLoc(loc, "Always extend", "始终延伸"),
			})

			app.SettingsTabRequest.Set("text")
			tt.Frame()
			tt.Frame()
			for _, lbl := range []string{"Font family input"} {
				r, ok := tt.Find(lbl)
				if !ok || !rectInsideWindow(r, 1212, 820) || r.X+r.W > pr.X+0.5 {
					t.Fatalf("dark=%v loc=%v font input overlaps preview: %+v ok=%v", dark, loc, r, ok)
				}
			}
			assertNoReactiveBugs(t, tt)
			tt.Close()
		}
	}
}

func paletteSwatchLabels() []string {
	out := make([]string, 16)
	for i := range out {
		out[i] = "PreviewPaletteSwatch" + strconv.Itoa(i)
	}
	return out
}

func TestSettingsSearchFilterClearAndRouteReset(t *testing.T) {
	app := newTestApp(t, nil)
	tt := newParitySettingsTester(t, app, 1280, 820, false)

	if err := tt.Focus("Search settings"); err != nil {
		t.Fatalf("focus search: %v", err)
	}
	tt.Type("keyboard")
	tt.Frame()
	matched := matchingCategories(settingsCategories, "keyboard")
	if len(matched) != 1 || matched[0].id != tabKeyboard {
		t.Fatalf("matchingCategories(keyboard) = %+v, want only keyboard", matched)
	}
	if !tt.HasExactText("Search Results") || !tt.HasExactText("Matching categories") {
		t.Fatalf("expected search results state: %v", tt.Texts())
	}
	// Current category body must NOT be hidden while searching.
	if !tt.HasExactText("Appearance & Language") {
		t.Fatal("current category body hidden during search")
	}

	// Zero-match query still keeps body and Software Updates visible.
	tt.Type("zzzz-no-match")
	tt.Frame()
	if !tt.HasExactText("No matching settings") {
		t.Fatal("expected empty search card for zero-match query")
	}
	if !tt.HasExactText("Appearance & Language") || !tt.HasExactText("Software Updates") {
		t.Fatal("zero-match search hid current body or updates card")
	}

	// Clear search restores normal category body and page title.
	clickSettingsLabel(t, tt, "Clear search")
	if tt.HasText("Search Results") || tt.HasText("Matching categories") {
		t.Fatal("search state not cleared by Clear search button")
	}
	if !tt.HasExactText("Appearance & Language") {
		t.Fatal("general body missing after clearing search")
	}

	// Re-enter search and click sidebar category -> clears search and switches category.
	if err := tt.Focus("Search settings"); err != nil {
		t.Fatal(err)
	}
	tt.Type("font")
	tt.Frame()
	if err := tt.Click("Text"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("Search Results") || !tt.HasExactText("Font family") {
		t.Fatal("sidebar selection during search did not clear search and open category")
	}

	// OpenSettingsTab clears active search.
	if err := tt.Focus("Search settings"); err != nil {
		t.Fatal(err)
	}
	tt.Type("cursor")
	tt.Frame()
	if !tt.HasText("Search Results") {
		t.Fatal("expected active search before OpenSettingsTab")
	}
	app.OpenSettingsTab(tabColors)
	tt.Frame()
	if tt.HasText("Search Results") || !tt.HasExactText("All Ghostty themes") {
		t.Fatal("OpenSettingsTab did not clear search and land on Colors")
	}

	// Leaving Settings route clears search; returning keeps clean state.
	if err := tt.Focus("Search settings"); err != nil {
		t.Fatal(err)
	}
	tt.Type("ssh")
	tt.Frame()
	app.Navigate(state.RouteHome)
	tt.Frame()
	if tt.HasText("Search Results") {
		t.Fatal("leaving Settings route did not clear search")
	}
	app.Navigate(state.RouteSettings)
	tt.Frame()
	if tt.HasText("Search Results") || !tt.HasExactText("All Ghostty themes") {
		t.Fatal("returning to Settings should show clean Colors body without search")
	}
	assertNoReactiveBugs(t, tt)
}

// v0.1.16 regression: searching must never hide Software Updates, its update
// result/release notes/actions, or the current category's body content.
func TestSettingsSearchKeepsUpdatesAndBodyRegression(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, locale := range []i18n.Locale{i18n.LocaleEN, i18n.LocaleZHCN} {
			app := newTestApp(t, nil)
			app.Locale.Set(locale)
			app.SetAvailableUpdate(&UpdateCheckResult{
				UpdateAvailable: true,
				LatestVersion:   "0.2.0",
				ReleaseURL:      "https://github.com/delete-cloud/tamigo/releases/tag/v0.2.0",
				ReleaseNotes:    "Parity regression notes 0.2.0",
			})
			tt := newParitySettingsTester(t, app, 1280, 820, dark)

			checkBtn := "Check for Updates"
			openBtn := "Open Release"
			updatesTitle := "Software Updates"
			updateStatus := "Update available: v0.2.0"
			searchPrompt := "Search settings"
			searchResultsTitle := "Search Results"
			if locale == i18n.LocaleZHCN {
				checkBtn = "检查更新"
				openBtn = "打开下载页"
				updatesTitle = "软件更新"
				updateStatus = "发现新版本：v0.2.0"
				searchPrompt = "搜索设置"
				searchResultsTitle = "搜索结果"
			}

			cases := []struct {
				sidebar, query, bodyMarker string
			}{
				{"General", "cursor", "Appearance & Language"},
				{"Text", "cursor", "Font family"},
				{"About", "cursor", "Runtime & License"},
				{"Keyboard", "cursor", "Built-in Shortcuts (Read-only)"},
			}
			if locale == i18n.LocaleZHCN {
				cases = []struct {
					sidebar, query, bodyMarker string
				}{
					{"通用", "光标", "外观与语言"},
					{"文本", "光标", "字体族"},
					{"关于", "光标", "运行时与协议"},
					{"键盘", "光标", "内置快捷键（只读）"},
				}
			}

			for _, tc := range cases {
				clickSettingsLabel(t, tt, tc.sidebar)
				if tc.sidebar == "About" || tc.sidebar == "关于" {
					if !tt.HasExactText(updatesTitle) || !tt.HasText(updateStatus) {
						t.Fatalf("About page missing Software Updates card/update status before search")
					}
				}

				if err := tt.Focus(searchPrompt); err != nil {
					t.Fatalf("focus search %q: %v", searchPrompt, err)
				}
				tt.Type(tc.query)
				tt.Frame()
				if !tt.HasText(searchResultsTitle) {
					t.Fatalf("expected search results page title %q during search", searchResultsTitle)
				}

				if !tt.HasText(updateStatus) || !tt.HasExactText(updatesTitle) {
					t.Fatalf("REGRESSION: updates status/title hidden during search on %s (dark=%v locale=%s)", tc.sidebar, dark, locale)
				}
				if !tt.HasText("Parity regression notes 0.2.0") {
					t.Fatalf("REGRESSION: update release notes hidden during search on %s", tc.sidebar)
				}
				for _, lbl := range []string{checkBtn, openBtn} {
					r, ok := tt.Find(lbl)
					if !ok || !rectInsideWindow(r, 1280, 820) {
						t.Fatalf("REGRESSION: update action %q not visible on screen during search on %s: rect=%+v ok=%v (dark=%v locale=%s)", lbl, tc.sidebar, r, ok, dark, locale)
					}
				}
				if !tt.HasExactText(tc.bodyMarker) {
					t.Fatalf("REGRESSION: current category body marker %q hidden during search on %s", tc.bodyMarker, tc.sidebar)
				}

				clearLbl := "Clear search"
				if locale == i18n.LocaleZHCN {
					clearLbl = "清除搜索"
				}
				clickSettingsLabel(t, tt, clearLbl)
				if tt.HasText(searchResultsTitle) {
					t.Fatal("search did not clear")
				}
			}
			assertNoReactiveBugs(t, tt)
		}
	}
}

func TestSettingsTextEditsPersistAndScalePreview(t *testing.T) {
	app := newTestApp(t, nil)
	tt := newParitySettingsTester(t, app, 1280, 820, false)
	clickSettingsLabel(t, tt, "Text")

	r0, ok := tt.Find("~/tamigo")
	if !ok {
		t.Fatal("preview prompt ~/tamigo missing")
	}
	font0 := app.Preferences.Peek().TerminalFontSize
	if font0 <= 0 {
		font0 = 13
	}
	clickSettingsLabel(t, tt, "Increase Size")
	if got := app.Preferences.Peek().TerminalFontSize; got != font0+1 {
		t.Fatalf("TerminalFontSize = %d, want %d", got, font0+1)
	}
	r1, ok := tt.Find("~/tamigo")
	if !ok || r1.W <= r0.W || r1.H <= r0.H {
		t.Fatalf("preview prompt did not scale after font size increase: before=%+v after=%+v", r0, r1)
	}

	tt.Focus("Font family input")
	tt.Type("JetBrains Mono")
	tt.Frame()
	if !tt.Focused("Font family input") {
		t.Fatal("font family input lost focus while typing")
	}
	gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig)
	if gs.FontFamily != "JetBrains Mono" || !strings.Contains(string(app.Preferences.Peek().GhosttyConfig), "font-family = JetBrains Mono") {
		t.Fatalf("font-family not persisted: gs=%q cfg=%q", gs.FontFamily, app.Preferences.Peek().GhosttyConfig)
	}
	clickSettingsLabel(t, tt, "Reset Font family")
	if domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig).FontFamily != "" || strings.Contains(string(app.Preferences.Peek().GhosttyConfig), "font-family =") {
		t.Fatal("reset font family did not clear config line")
	}

	// Cell width stepper updates letter spacing in preview without error.
	clickSettingsLabel(t, tt, "Increase Cell width")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); math.Abs(float64(gs.CellWidth-1.05)) > 0.001 {
		t.Fatalf("CellWidth = %v, want 1.05", gs.CellWidth)
	}
	assertNoReactiveBugs(t, tt)
}

func TestSettingsColorsThemeHexPaletteAndFilter(t *testing.T) {
	app := newTestApp(t, nil)
	tt := newParitySettingsTester(t, app, 1280, 820, false)
	clickSettingsLabel(t, tt, "Colors")

	before0 := swatchPixel(t, tt, "PreviewPaletteSwatch0")
	clickSettingsLabel(t, tt, "Dracula")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); gs.Theme != "Dracula" {
		t.Fatalf("Theme = %q, want Dracula", gs.Theme)
	}
	after0 := swatchPixel(t, tt, "PreviewPaletteSwatch0")
	if before0 == after0 {
		t.Fatalf("preview palette swatch 0 did not change after switching to Dracula (%v)", before0)
	}

	// Foreground hex input normalizes case and omits line on reset.
	if err := tt.Focus("Foreground hex value"); err != nil {
		t.Fatal(err)
	}
	tt.Type("#A1B2C3")
	tt.Frame()
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); gs.Foreground != "#a1b2c3" {
		t.Fatalf("Foreground = %q, want #a1b2c3", gs.Foreground)
	}
	if !strings.Contains(string(app.Preferences.Peek().GhosttyConfig), "foreground = #a1b2c3") {
		t.Fatalf("foreground line missing from GhosttyConfig: %q", app.Preferences.Peek().GhosttyConfig)
	}
	// Invalid partial hex must not corrupt persisted value or reset cursor.
	tt.Focus("Foreground hex value")
	tt.Type("zz")
	tt.Frame()
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); gs.Foreground != "#a1b2c3" {
		t.Fatalf("invalid hex edit overwrote persisted Foreground: %q", gs.Foreground)
	}
	clickSettingsLabel(t, tt, "Reset Foreground")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); gs.Foreground != "" || strings.Contains(string(app.Preferences.Peek().GhosttyConfig), "foreground =") {
		t.Fatal("Reset Foreground did not clear persisted foreground")
	}

	// Palette disclosure editor: set index 3 and verify config + preview swatch pixel.
	clickSettingsLabel(t, tt, "Toggle palette editor")
	if err := tt.Focus("Palette 3 hex value"); err != nil {
		t.Fatal(err)
	}
	tt.Type("#112233")
	tt.Frame()
	gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig)
	if gs.Palette[3] != "#112233" || !strings.Contains(string(app.Preferences.Peek().GhosttyConfig), "palette = 3=#112233") {
		t.Fatalf("palette[3] not persisted: gs=%q cfg=%q", gs.Palette[3], app.Preferences.Peek().GhosttyConfig)
	}
	if got := swatchPixel(t, tt, "PreviewPaletteSwatch3"); got.R != 0x11 || got.G != 0x22 || got.B != 0x33 {
		t.Fatalf("preview swatch 3 color = %+v, want #112233", got)
	}
	clickSettingsLabel(t, tt, "Reset all palette colors")
	gs = domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig)
	for i, hexVal := range gs.Palette {
		if hexVal != "" {
			t.Fatalf("palette[%d] = %q after reset all, want empty", i, hexVal)
		}
	}
	if strings.Contains(string(app.Preferences.Peek().GhosttyConfig), "palette =") {
		t.Fatal("palette lines still present after Reset all palette colors")
	}

	// Theme filter: switch preset to light, filter to lowercase "dracula" (unique label),
	// click match button, then clear filter restores popular chips.
	clickSettingsLabel(t, tt, "Light")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); gs.Theme != "light" {
		t.Fatalf("preset Light did not set theme=light, got %q", gs.Theme)
	}
	if err := tt.Focus("Ghostty theme filter"); err != nil {
		t.Fatal(err)
	}
	tt.Type("dracula")
	tt.Frame()
	clickSettingsLabel(t, tt, "Dracula")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); gs.Theme != "Dracula" {
		t.Fatalf("filtered theme click did not set Dracula, got %q", gs.Theme)
	}
	clickSettingsLabel(t, tt, "Clear theme filter")
	// Popular chip "TokyoNight" is hidden while filter non-empty; after clearing it is back.
	clickSettingsLabel(t, tt, "TokyoNight")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); gs.Theme != "TokyoNight" {
		t.Fatalf("popular theme chip TokyoNight click failed, theme=%q", gs.Theme)
	}
	assertNoReactiveBugs(t, tt)
}

func TestSettingsCursorShapeBlinkAndColors(t *testing.T) {
	app := newTestApp(t, nil)
	tt := newParitySettingsTester(t, app, 1280, 820, false)
	clickSettingsLabel(t, tt, "Cursor")

	if !domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig).CursorBlink || !tt.HasExactText("Blink on") {
		t.Fatal("cursor blink should default on and preview should show Blink on")
	}
	if cr, ok := tt.Find("TerminalPreviewCursor"); !ok || cr.W < 6 {
		t.Fatalf("default block cursor preview width wrong: %+v ok=%v", cr, ok)
	}

	clickSettingsLabel(t, tt, "Bar")
	gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig)
	if gs.CursorStyle != domain.TerminalCursorBar {
		t.Fatalf("CursorStyle = %q, want bar", gs.CursorStyle)
	}
	if cr, ok := tt.Find("TerminalPreviewCursor"); !ok || math.Abs(float64(cr.W-2.5)) > 0.05 {
		t.Fatalf("bar cursor preview width = %v, want 2.5", cr.W)
	}

	clickSettingsLabel(t, tt, "Cursor blink")
	if domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig).CursorBlink || !tt.HasExactText("Blink off") || tt.HasExactText("Blink on") {
		t.Fatal("cursor blink switch did not persist false / update preview Blink off")
	}
	if !strings.Contains(string(app.Preferences.Peek().GhosttyConfig), "cursor-style-blink = false") {
		t.Fatalf("cursor-style-blink line missing: %q", app.Preferences.Peek().GhosttyConfig)
	}
	if !tt.HasExactText("Blink off") {
		t.Fatal("preview static blink label did not update to Blink off")
	}

	// Cursor underline shape.
	clickSettingsLabel(t, tt, "Underline")
	if domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig).CursorStyle != domain.TerminalCursorUnderline {
		t.Fatal("cursor underline not persisted")
	}
	assertNoReactiveBugs(t, tt)
}

func TestSettingsWindowInputAdvancedControlsAreReal(t *testing.T) {
	app := newTestApp(t, nil)
	tt := newParitySettingsTester(t, app, 1280, 820, false)

	// Window: opacity & padding & padding color persist; preview summary updates.
	clickSettingsLabel(t, tt, "Window")
	if !hasPreviewMounted(tt) {
		t.Fatal("window preview missing")
	}
	clickSettingsLabel(t, tt, "Decrease Background opacity")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); math.Abs(float64(gs.BackgroundOpacity-0.95)) > 0.001 {
		t.Fatalf("BackgroundOpacity = %v, want 0.95", gs.BackgroundOpacity)
	}
	clickSettingsLabel(t, tt, "Increase Padding X")
	clickSettingsLabel(t, tt, "Increase Padding Y")
	gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig)
	if gs.WindowPaddingX != 1 || gs.WindowPaddingY != 1 {
		t.Fatalf("padding steppers did not persist: %+v", gs)
	}
	clickSettingsLabel(t, tt, "Extend")
	if domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig).WindowPaddingColor != "extend" {
		t.Fatal("padding color extend not persisted")
	}

	// Input: OSC 52 secure default deny, copy-on-select false, right-click menu.
	clickSettingsLabel(t, tt, "Mouse & Clipboard")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); gs.AllowClipboardWrite || gs.CopyOnSelect || gs.RightClickAction != "context-menu" {
		t.Fatalf("input defaults wrong: %+v", gs)
	}
	clickSettingsLabel(t, tt, "Allow OSC 52 clipboard writes")
	clickSettingsLabel(t, tt, "Copy on select")
	clickSettingsLabel(t, tt, "Paste")
	clickSettingsLabel(t, tt, "Increase Scroll multiplier")
	gs = domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig)
	if !gs.AllowClipboardWrite || !gs.CopyOnSelect || gs.RightClickAction != "paste" || math.Abs(float64(gs.MouseScrollMultiplier-1.25)) > 0.001 {
		t.Fatalf("input controls did not persist: %+v", gs)
	}
	cfg := string(app.Preferences.Peek().GhosttyConfig)
	for _, line := range []string{"clipboard-write = allow", "copy-on-select = clipboard", "right-click-action = paste", "mouse-scroll-multiplier = 1.25"} {
		if !strings.Contains(cfg, line) {
			t.Fatalf("GhosttyConfig missing %q: %q", line, cfg)
		}
	}
	if hasPreviewMounted(tt) {
		t.Fatal("input category must not show preview")
	}

	// Advanced: scrollback & image limit real persistence, custom row conditional.
	clickSettingsLabel(t, tt, "Advanced")
	clickSettingsLabel(t, tt, "Increase Scrollback limit")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); gs.ScrollbackLimit != 11*1024*1024 {
		t.Fatalf("ScrollbackLimit = %d, want 11 MiB", gs.ScrollbackLimit)
	}
	if tt.HasExactText("Image byte cap") {
		t.Fatal("custom image byte cap row must be hidden in default mode")
	}
	clickSettingsLabel(t, tt, "Custom cap")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); gs.ImageStorageLimit != 64*1024*1024 {
		t.Fatalf("ImageStorageLimit = %d, want 64 MiB", gs.ImageStorageLimit)
	}
	if !tt.HasExactText("Image byte cap") {
		t.Fatal("custom image byte cap row must appear in custom mode")
	}
	clickSettingsLabel(t, tt, "Increase Image byte cap")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); gs.ImageStorageLimit != 80*1024*1024 {
		t.Fatalf("ImageStorageLimit after step = %d, want 80 MiB", gs.ImageStorageLimit)
	}
	clickSettingsLabel(t, tt, "Default 320 MB")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); gs.ImageStorageLimit != 0 || tt.HasExactText("Image byte cap") {
		t.Fatal("switching back to default did not reset image-storage-limit to 0 and hide custom row")
	}
	assertNoReactiveBugs(t, tt)
}

func TestSettingsKeyboardReadOnlyNoFreeTextKeybinds(t *testing.T) {
	app := newTestApp(t, nil)
	tt := newParitySettingsTester(t, app, 1280, 820, false)
	clickSettingsLabel(t, tt, "Keyboard")

	if !tt.HasExactText("Built-in Shortcuts (Read-only)") || !tt.HasExactText("Read-only") || !tt.HasExactText("Modifier Keys") {
		t.Fatalf("keyboard read-only structure missing: %v", tt.Texts())
	}
	if hasPreviewMounted(tt) {
		t.Fatal("keyboard category must not show preview")
	}
	binds := pluginterm.DefaultKeybinds()
	if len(binds) == 0 {
		t.Fatal("DefaultKeybinds returned empty")
	}
	texts := tt.Texts()
	for _, kb := range binds {
		hint := formatKeybind(kb)
		if hint == "" {
			t.Fatalf("empty formatted keybind for %+v", kb)
		}
		found := false
		for _, s := range texts {
			if s == hint {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("keybind hint %q not rendered", hint)
		}
	}

	// No free-text inputs on keyboard shortcuts section: hex/font labels absent.
	for _, inputLbl := range []string{"Font family input", "Foreground hex value", "Palette 3 hex value"} {
		if err := tt.Focus(inputLbl); err == nil {
			t.Fatalf("unexpected text input %q focusable on keyboard page", inputLbl)
		}
	}

	// Option-as-Alt is a real persisted Ghostty setting.
	clickSettingsLabel(t, tt, "Option key as Alt / Meta")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); !gs.OptionAsAlt {
		t.Fatal("OptionAsAlt did not persist true")
	}
	if !strings.Contains(string(app.Preferences.Peek().GhosttyConfig), "macos-option-as-alt = true") {
		t.Fatalf("macos-option-as-alt line missing: %q", app.Preferences.Peek().GhosttyConfig)
	}
	assertNoReactiveBugs(t, tt)
}

func TestSettingsDarkLightAndZHAcrossTerminalCategories(t *testing.T) {
	app := newTestApp(t, nil)
	tt := newParitySettingsTester(t, app, 1280, 820, true)
	app.Locale.Set(i18n.LocaleZHCN)
	tt.Frame()

	zhTabs := []struct {
		sidebar, marker string
		preview         bool
	}{
		{"文本", "字体", true},
		{"颜色", "全部 Ghostty 主题", true},
		{"光标", "光标形状", true},
		{"窗口", "背景不透明度", true},
		{"鼠标与剪贴板", "右键操作", false},
		{"键盘", "修饰键", false},
		{"高级", "回滚缓冲上限", false},
	}
	for _, tc := range zhTabs {
		clickSettingsLabel(t, tt, tc.sidebar)
		if !tt.HasExactText(tc.marker) {
			t.Fatalf("ZH dark category %q missing marker %q", tc.sidebar, tc.marker)
		}
		if got := hasPreviewMounted(tt); got != tc.preview {
			t.Fatalf("ZH dark category %q preview = %v, want %v", tc.sidebar, got, tc.preview)
		}
		if tc.preview && !tt.HasExactText("实时预览") {
			t.Fatalf("ZH preview title missing on %q", tc.sidebar)
		}
	}

	// Narrow non-compact width with preview shown: labels and inputs stay inside window.
	app.Locale.Set(i18n.LocaleEN)
	tt.Frame()
	tt.Resize(1000, 820)
	clickSettingsLabel(t, tt, "Colors")
	if !hasPreviewMounted(tt) {
		t.Fatal("preview expected at 1000pt width on colors")
	}
	for _, lbl := range []string{"Colors", "SettingsTerminalPreview"} {
		r, ok := tt.Find(lbl)
		if !ok || r.X < 0 || r.X+r.W > 1000 {
			t.Fatalf("%q outside 1000pt window: %+v", lbl, r)
		}
	}
	assertNoReactiveBugs(t, tt)
}
