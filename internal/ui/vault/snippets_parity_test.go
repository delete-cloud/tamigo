package vault

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	gossh "golang.org/x/crypto/ssh"
)

func TestSnippetsParityDesktopGroupsEditorDefaultsAndCardMenu(t *testing.T) {
	app := newTestApp(t, nil)
	a := domain.Snippet{ID: uuid.New(), Name: "alpha", Group: "Ops", Code: "echo alpha"}
	if err := app.SaveSnippet(a); err != nil {
		t.Fatal(err)
	}
	b := domain.Snippet{ID: uuid.New(), Name: "zeta", Group: "Web", Code: "echo zeta\n"}
	b.SetIcon("arrow.clockwise")
	if err := app.SaveSnippet(b); err != nil {
		t.Fatal(err)
	}

	c := newSnippetsController(app)
	tt := ui.NewTester(mountPage(app, func(*state.AppState) ui.Element { return c.page() }), 1280, 820)
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	for _, s := range []string{"Snippets", "All", "Ops", "Web", "alpha", "zeta"} {
		if !tt.HasText(s) {
			t.Fatalf("missing %q in %v", s, tt.Texts())
		}
	}
	tree := tt.Access()
	capH := 0.0
	for i, n := range tree.Nodes {
		if n.Label != "New Snippet" {
			continue
		}
		for idx := i; idx >= 0; idx = tree.Nodes[idx].Parent {
			b := tree.Nodes[idx].Bounds
			if b.W >= 80 && b.W <= 220 && b.H >= 20 && b.H <= 28 {
				capH = b.H
				break
			}
		}
	}
	if capH < 20 || capH > 28 {
		t.Fatalf("New Snippet capsule height = %v", capH)
	}

	tap(t, tt, "Ops")
	if !tt.HasText("alpha") || tt.HasText("zeta") {
		t.Fatalf("Ops filter wrong: %v", tt.Texts())
	}
	tap(t, tt, "Web")
	if !tt.HasText("zeta") || tt.HasText("alpha") {
		t.Fatalf("Web filter wrong: %v", tt.Texts())
	}
	tap(t, tt, "All")
	if !tt.HasText("alpha") || !tt.HasText("zeta") {
		t.Fatalf("All filter wrong: %v", tt.Texts())
	}

	c.query.Set("echo alpha")
	tt.Frame()
	if !tt.HasText("alpha") || tt.HasText("zeta") {
		t.Fatalf("search filter wrong: %v", tt.Texts())
	}
	c.query.Set("no-such-snippet-query")
	tt.Frame()
	if !tt.HasText(app.T(i18n.KeyCommonNoMatches)) {
		t.Fatalf("expected no matches state: %v", tt.Texts())
	}
	c.query.Set("")
	tt.Frame()

	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Menu(); !slices.Equal(got, []string{"Run…", "Edit…", "Duplicate", "Copy Command", "-", "Delete…"}) {
		t.Fatalf("snippet menu = %v", got)
	}
	if err := tt.ChooseMenuItem("Copy Command"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != "echo alpha" {
		t.Fatalf("clipboard = %q", got)
	}
	if err := tt.RightClick("zeta"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Copy Command"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != "echo zeta\n" {
		t.Fatalf("untrimmed clipboard = %q", got)
	}

	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Duplicate"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.Snippets.Peek()) != 3 {
		t.Fatalf("expected 3 snippets after duplicate, got %d", len(app.Snippets.Peek()))
	}
	foundCopy := false
	for _, sn := range app.Snippets.Peek() {
		if sn.Name == "alpha copy" {
			foundCopy = true
		}
	}
	if !foundCopy {
		t.Fatalf("alpha copy missing in %+v", app.Snippets.Peek())
	}

	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Delete…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Delete alpha?") {
		t.Fatalf("expected delete confirm title, got %v", tt.Texts())
	}
	tap(t, tt, "Cancel")
	if len(app.Snippets.Peek()) != 3 {
		t.Fatal("cancel must keep 3 snippets")
	}
	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Delete…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tap(t, tt, "Delete")
	tt.Frame()
	if len(app.Snippets.Peek()) != 2 {
		t.Fatalf("expected 2 snippets after delete, got %d", len(app.Snippets.Peek()))
	}

	tap(t, tt, "New Snippet")
	_ = tt.Click("Create")
	tt.Frame()
	if len(app.Snippets.Peek()) != 2 {
		t.Fatalf("empty name must not create snippet: %v", tt.Texts())
	}
	if err := tt.Focus("Snippet name"); err != nil {
		t.Fatal(err)
	}
	tt.Type("  fresh  ")
	tap(t, tt, "Create")
	tt.Frame()

	var saved domain.Snippet
	found := false
	for _, sn := range app.Snippets.Peek() {
		if sn.Name == "fresh" {
			saved = sn
			found = true
		}
	}
	if !found {
		t.Fatalf("saved snippet with trimmed name missing: %+v", app.Snippets.Peek())
	}
	if saved.Group != "" || saved.Code != "#!/bin/bash\n" || saved.Icon() != "terminal" {
		t.Fatalf("unexpected editor defaults: name=%q group=%q code=%q icon=%q", saved.Name, saved.Group, saved.Code, saved.Icon())
	}

	c.openEdit(saved)
	tt.Frame()
	if err := tt.Click("arrow.clockwise"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	var updated domain.Snippet
	for _, sn := range app.Snippets.Peek() {
		if sn.ID == saved.ID {
			updated = sn
		}
	}
	if updated.Icon() != "arrow.clockwise" {
		t.Fatalf("persisted icon = %q, want arrow.clockwise", updated.Icon())
	}
	if got := resolveSnippetIcon(updated); got != theme.IconRefreshCW || got != snipParityIconForSF("arrow.clockwise") {
		t.Fatalf("resolved icon = %v, want %v", got, theme.IconRefreshCW)
	}

	assertHealthy(t, tt)
}

func TestSnippetsParityBlankCommandAlertAndNoColumnCap(t *testing.T) {
	app := newTestApp(t, nil)
	var first domain.Snippet
	for i := 0; i < 5; i++ {
		sn := domain.Snippet{ID: uuid.New(), Name: fmt.Sprintf("n%d", i), Group: "", Code: "echo ok"}
		if err := app.SaveSnippet(sn); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = sn
		}
	}

	c := newSnippetsController(app)
	tt := ui.NewTester(mountPage(app, func(*state.AppState) ui.Element { return c.page() }), 1280, 820)
	defer tt.Close()
	tt.Frame()

	if tt.HasExactText("All") {
		t.Fatal("group strip must be hidden when all snippets have no group")
	}
	r0, ok0 := tt.Find("n0")
	r3, ok3 := tt.Find("n3")
	r4, ok4 := tt.Find("n4")
	if !ok0 || !ok3 || !ok4 || math.Abs(float64(r0.Y-r3.Y)) > 1 || math.Abs(float64(r0.Y-r4.Y)) <= 1 {
		t.Fatalf("1280 grid expected 4 per row: n0=%v n3=%v n4=%v", r0, r3, r4)
	}

	tt.Resize(1600, 820)
	tt.Frame()
	tt.Frame()
	r0, ok0 = tt.Find("n0")
	r4, ok4 = tt.Find("n4")
	if !ok0 || !ok4 || math.Abs(float64(r0.Y-r4.Y)) > 1 {
		t.Fatalf("1600 grid expected all 5 on one row: n0=%v n4=%v", r0, r4)
	}

	tt.Resize(1180, 820)
	tt.Frame()
	tt.Frame()
	r0, ok0 = tt.Find("n0")
	r4, ok4 = tt.Find("n4")
	if !ok0 || !ok4 || math.Abs(float64(r0.Y-r4.Y)) <= 1 {
		t.Fatalf("1180 grid expected wrap: n0=%v n4=%v", r0, r4)
	}

	c.runSnippet(domain.Snippet{ID: uuid.New(), Name: "Blank", Code: "  \n"})
	tt.Frame()
	if !tt.HasText("This snippet has no command to run.") || c.batchOpen.Peek() || c.batchRun.Peek() != nil {
		t.Fatalf("blank command must alert without batch open: %v", tt.Texts())
	}
	tap(t, tt, "OK")
	if tt.HasText("This snippet has no command to run.") {
		t.Fatalf("alert still visible after OK: %v", tt.Texts())
	}

	c.runSnippet(first)
	tt.Frame()
	if !c.batchOpen.Peek() {
		t.Fatal("non-blank snippet must open batch picker")
	}
	c.closeBatch()
	tt.Frame()

	assertHealthy(t, tt)
}

func TestSnippetsParityBatchMasterDetailSingleHostOutput(t *testing.T) {
	alphaHost, alphaPort, _ := startMockSSHStreamServer(t, func(_ gossh.Channel, _ string) (string, string, uint32) {
		return "OUT-ALPHA", "", 0
	})
	betaHost, betaPort, _ := startMockSSHStreamServer(t, func(_ gossh.Channel, _ string) (string, string, uint32) {
		return "OUT-BETA", "", 0
	})
	app := newTestApp(t, nil)
	tt, c := mountBatch(t, app,
		domain.Machine{ID: uuid.New(), Name: "m-alpha", RemoteAddress: alphaHost, RemotePort: alphaPort},
		domain.Machine{ID: uuid.New(), Name: "m-beta", RemoteAddress: betaHost, RemotePort: betaPort})

	batchClick(t, tt, "Select All")
	batchClick(t, tt, "Execute Batch")
	awaitBatchText(t, tt, "OUT-ALPHA")
	if tt.HasText("OUT-BETA") {
		t.Fatalf("non-selected host output leaked into detail pane: %v", tt.Texts())
	}

	batchClick(t, tt, "m-beta")
	awaitBatchText(t, tt, "OUT-BETA")
	if tt.HasText("OUT-ALPHA") {
		t.Fatalf("previous host output remained after switching: %v", tt.Texts())
	}
	awaitBatchText(t, tt, "2 of 2 succeeded")

	batchClick(t, tt, "Close")
	if c.batchRun.Peek() != nil || c.batchOpen.Peek() {
		t.Fatal("Close after settle must clear run and close sheet")
	}
	assertHealthy(t, tt)
}
