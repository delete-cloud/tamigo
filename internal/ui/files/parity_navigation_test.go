package files

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func frames(tt *ui.Tester, n int) {
	for i := 0; i < n; i++ {
		tt.Frame()
	}
}

func clickRowAt(t *testing.T, tt *ui.Tester, label string, mods ui.Modifiers) {
	t.Helper()
	tt.HoldModifiers(mods)
	tt.ClickAt(pointFor(t, tt, label))
	tt.HoldModifiers(0)
	tt.Frame()
}

func doubleClickRow(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	p := pointFor(t, tt, label)
	tt.ClickCount(p, 1)
	tt.ClickCount(p, 2)
	tt.Frame()
}

func menuItemEnabled(tt *ui.Tester, label string) (bool, bool) {
	m := tt.SystemMenu()
	if m == nil {
		return false, false
	}
	for _, it := range m.Items {
		if it.Label == label {
			return it.Enabled, true
		}
	}
	return false, false
}

func menuItemChecked(tt *ui.Tester, label string) (bool, bool) {
	m := tt.SystemMenu()
	if m == nil {
		return false, false
	}
	for _, it := range m.Items {
		if it.Label == label {
			return it.Checked, true
		}
	}
	return false, false
}

func chooseActionItem(t *testing.T, tt *ui.Tester, paneTitle string, path ...string) {
	t.Helper()
	if err := tt.Click(paneTitle + " Actions"); err != nil {
		t.Fatalf("open %s Actions: %v", paneTitle, err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem(path...); err != nil {
		t.Fatalf("choose %v: %v (menu %v)", path, err, tt.Menu())
	}
	tt.Frame()
}

func newThemedFileTester(t *testing.T, root string, loc i18n.Locale, dark bool) (*Controller, *ui.Tester) {
	t.Helper()
	v, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = v.Close() })
	app, err := state.NewAppState(state.Options{Vault: v})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	if err := app.SetLocale(loc); err != nil {
		t.Fatal(err)
	}
	c := NewController(app, WithLocalRoot(root))
	th := theme.Light()
	if dark {
		th = theme.Dark()
	}
	tt := ui.NewTesterWith(func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(th).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			PageWithController(app, c)
		})
	}, 1280, 820, ui.TesterOptions{Dark: dark})
	t.Cleanup(tt.Close)
	t.Cleanup(c.CloseAll)
	tt.SetSystemMenus(true)
	tt.Frame()
	return c, tt
}

func TestDesktopSingleClickSelectDoubleClickOpenFullRowAndModifiers(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "Documents")
	if err := os.Mkdir(docs, 0700); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(docs, "Nested")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	a := writeFixture(t, root, "alpha.txt", "a")
	b := writeFixture(t, root, "beta.txt", "b")
	g := writeFixture(t, root, "gamma.txt", "g")

	c, tt := newFileTester(t, root)
	c.ShowPane(c.Left)
	tt.Frame()

	// Single click selects only; never navigates into the folder.
	clickRowAt(t, tt, "Documents", 0)
	if c.Left.CurrentPath.Peek() != root {
		t.Fatalf("single click navigated to %q", c.Left.CurrentPath.Peek())
	}
	if !c.Left.SelectedPaths.Peek()[docs] || len(c.Left.SelectedPaths.Peek()) != 1 || c.Left.SelectedPath.Peek() != docs {
		t.Fatalf("single click selection %v anchor %q", c.Left.SelectedPaths.Peek(), c.Left.SelectedPath.Peek())
	}

	// Clicking over the Size column of another row selects that row (full-row hit area).
	nameRect, _ := tt.Find("alpha.txt")
	sizeHdr, ok := tt.Find("left Sort Size")
	if !ok {
		t.Fatal("missing Size column header")
	}
	p := ui.Point{X: sizeHdr.X + 25, Y: nameRect.Center().Y}
	if p.X < nameRect.X+nameRect.W {
		t.Fatalf("test point %v overlaps Name cell %+v", p, nameRect)
	}
	tt.ClickAt(p)
	tt.Frame()
	if c.Left.CurrentPath.Peek() != root || !c.Left.SelectedPaths.Peek()[a] || len(c.Left.SelectedPaths.Peek()) != 1 {
		t.Fatalf("size-column click selection %v path %q", c.Left.SelectedPaths.Peek(), c.Left.CurrentPath.Peek())
	}

	// Shift extends range across visible entries (alpha..gamma), Cmd toggles one.
	clickRowAt(t, tt, "gamma.txt", ui.Shift)
	if len(c.Left.SelectedPaths.Peek()) != 3 || !c.Left.SelectedPaths.Peek()[a] || !c.Left.SelectedPaths.Peek()[b] || !c.Left.SelectedPaths.Peek()[g] {
		t.Fatalf("shift range %v", c.Left.SelectedPaths.Peek())
	}
	clickRowAt(t, tt, "beta.txt", ui.Cmd)
	if len(c.Left.SelectedPaths.Peek()) != 2 || c.Left.SelectedPaths.Peek()[b] || !c.Left.SelectedPaths.Peek()[a] || !c.Left.SelectedPaths.Peek()[g] {
		t.Fatalf("cmd toggle %v", c.Left.SelectedPaths.Peek())
	}

	// Double click enters the folder; double click on parent ".." returns and selects nothing new.
	doubleClickRow(t, tt, "Documents")
	if c.Left.CurrentPath.Peek() != docs {
		t.Fatalf("double click path %q err %q", c.Left.CurrentPath.Peek(), c.Left.Error.Peek())
	}
	if _, ok := tt.Find("Nested"); !ok {
		t.Fatalf("Documents contents not listed: %v", tt.Texts())
	}
	c.NavigateUp(c.Left)
	tt.Frame()
	if c.Left.CurrentPath.Peek() != root {
		t.Fatalf("NavigateUp path %q", c.Left.CurrentPath.Peek())
	}

	// Parent ".." row also opens on double click and single click does not navigate.
	doubleClickRow(t, tt, "Documents")
	tt.Frame()
	if c.Left.CurrentPath.Peek() != docs {
		t.Fatal("did not re-enter Documents")
	}
	clickRowAt(t, tt, "..", 0)
	if c.Left.CurrentPath.Peek() != docs {
		t.Fatal("single click on .. navigated")
	}
	doubleClickRow(t, tt, "..")
	if c.Left.CurrentPath.Peek() != root {
		t.Fatalf("double click on .. path %q", c.Left.CurrentPath.Peek())
	}

	// Compact layout keeps single-tap directory navigation.
	c.Navigate(c.Left, root)
	c.ShowPane(c.Left)
	c.Left.SelectedPaths.Set(map[string]bool{})
	tt.Resize(390, 780)
	frames(tt, 6)
	if err := tt.Click("Documents"); err != nil {
		t.Fatalf("compact click: %v", err)
	}
	tt.Frame()
	if c.Left.CurrentPath.Peek() != docs {
		t.Fatalf("compact single tap did not enter Documents: %q", c.Left.CurrentPath.Peek())
	}
}

func TestDesktopNameColumnFloorAndFixedSecondaryColumns(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "zz-last.txt", "x")
	c, tt := newFileTester(t, root)
	c.ShowPane(c.Left)
	tt.Frame()

	for _, w := range []float32{1280, 1100, 960, 720} {
		tt.Resize(w, 600)
		frames(tt, 6)
		nameR, ok1 := tt.Find("left Sort Name")
		modR, ok2 := tt.Find("left Sort Date Modified")
		sizeR, ok3 := tt.Find("left Sort Size")
		kindR, ok4 := tt.Find("left Sort Kind")
		if !ok1 || !ok2 || !ok3 || !ok4 {
			t.Fatalf("header columns missing at %v", w)
		}
		t.Logf("window=%.0f name=%.1f modified=%.1f size=%.1f kind=%.1f gaps=%.1f/%.1f/%.1f",
			w, nameR.W, modR.W, sizeR.W, kindR.W, modR.X-(nameR.X+nameR.W), sizeR.X-(modR.X+modR.W), kindR.X-(sizeR.X+sizeR.W))
		if nameR.W < desktopNameMinW {
			t.Fatalf("Name column %.1f below %d floor at window %.0f", nameR.W, desktopNameMinW, w)
		}
		if modR.W != 132 || sizeR.W != 70 || kindR.W != 68 {
			t.Fatalf("secondary columns resized: mod=%.1f size=%.1f kind=%.1f", modR.W, sizeR.W, kindR.W)
		}
	}
	// At 720pt the floor must engage exactly at 120pt rather than collapsing further.
	tt.Resize(720, 600)
	frames(tt, 6)
	if nameR, _ := tt.Find("left Sort Name"); nameR.W != 120 {
		t.Fatalf("expected exact 120pt floor at 720pt window, got %.2f", nameR.W)
	}
}

func TestDesktopLocalRowMenuActionsAndFinderHooks(t *testing.T) {
	root := t.TempDir()
	a := writeFixture(t, root, "alpha.txt", "a")
	sub := filepath.Join(root, "folder")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	c, tt := newFileTester(t, root)
	c.ShowPane(c.Left)
	c.SetPaneLocal(c.Right, t.TempDir())
	var opened, revealed []string
	c.openLocal = func(p string) error { opened = append(opened, p); return nil }
	c.revealLocal = func(p string) error { revealed = append(revealed, p); return nil }
	tt.Frame()

	// Single click on a file does not open it; double click opens via hook.
	clickRowAt(t, tt, "alpha.txt", 0)
	if len(opened) != 0 {
		t.Fatalf("single click opened %v", opened)
	}
	doubleClickRow(t, tt, "alpha.txt")
	if !slices.Equal(opened, []string{a}) {
		t.Fatalf("double click opened %v", opened)
	}

	// Folder right-click has Open and no Edit Remote File.
	if err := tt.RightClick("folder"); err != nil {
		t.Fatal(err)
	}
	wantDirMenu := []string{
		trPeek(c.app, i18n.KeyCommonOpen),
		trfPeek(c.app, i18n.KeyFilesCopyTo, trPeek(c.app, i18n.KeyFilesLocal)),
		"-",
		trPeek(c.app, i18n.KeyFilesRenameEllipsis),
		trPeek(c.app, i18n.KeyFilesCopyPath),
		"-",
		trPeek(c.app, i18n.KeyFilesDeleteEllipsis),
	}
	if got := tt.Menu(); !slices.Equal(got, wantDirMenu) {
		t.Fatalf("dir menu %v want %v", got, wantDirMenu)
	}
	if err := tt.ChooseMenuItem(trPeek(c.app, i18n.KeyCommonOpen)); err != nil {
		t.Fatal(err)
	}
	if c.Left.CurrentPath.Peek() != sub {
		t.Fatalf("menu Open on folder path %q", c.Left.CurrentPath.Peek())
	}
	c.Navigate(c.Left, root)
	tt.Frame()

	// File row menu exact labels and order; Open calls openLocal.
	if err := tt.RightClick("alpha.txt"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Menu(); !slices.Equal(got, wantDirMenu) {
		t.Fatalf("local file menu %v want %v", got, wantDirMenu)
	}
	if err := tt.ChooseMenuItem(trPeek(c.app, i18n.KeyCommonOpen)); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 2 || opened[1] != a {
		t.Fatalf("menu Open opened %v", opened)
	}

	// Rename and Delete enhancements reachable from context menu.
	chooseContextItem(t, tt, "alpha.txt", trPeek(c.app, i18n.KeyFilesRenameEllipsis))
	if c.Left.RenameTarget.Peek() != a || c.Left.RenameName.Peek() != "alpha.txt" {
		t.Fatalf("rename target %q name %q", c.Left.RenameTarget.Peek(), c.Left.RenameName.Peek())
	}
	c.Left.RenameTarget.Set("")
	tt.Frame()

	chooseContextItem(t, tt, "alpha.txt", trPeek(c.app, i18n.KeyFilesDeleteEllipsis))
	if len(c.Left.ConfirmDelete.Peek()) != 1 || c.Left.ConfirmDelete.Peek()[0].Path != a {
		t.Fatalf("confirm delete %v", c.Left.ConfirmDelete.Peek())
	}
	c.Left.ConfirmDelete.Set(nil)
	tt.Frame()

	// Copy Path writes to clipboard and shows confirmation toast.
	chooseContextItem(t, tt, "alpha.txt", trPeek(c.app, i18n.KeyFilesCopyPath))

	// Show in Finder from Actions menu invokes revealLocal with pane's folder.
	c.Left.SelectedPaths.Set(map[string]bool{})
	tt.Frame()
	tt.Click("Left Actions")
	tt.Frame()
	actions := tt.Menu()
	wantLocalActions := []string{
		trPeek(c.app, i18n.KeyFilesNewFolderEllipsis),
		"-",
		trPeek(c.app, i18n.KeyFilesGoToFolderEllipsis),
		trPeek(c.app, i18n.KeyFilesGoToTerminalFolder),
		trPeek(c.app, i18n.KeyCommonRefresh),
		trPeek(c.app, i18n.KeyFilesShowHidden),
		trPeek(c.app, i18n.KeyFilesCopyPath),
		trPeek(c.app, i18n.KeyFilesShowInFinder),
		"-",
		trPeek(c.app, i18n.KeyFilesCollisionPolicy),
		trPeek(c.app, i18n.KeyFilesTransfers),
	}
	if !slices.Equal(actions, wantLocalActions) {
		t.Fatalf("local actions %v want %v", actions, wantLocalActions)
	}
	if en, ok := menuItemEnabled(tt, trPeek(c.app, i18n.KeyFilesGoToTerminalFolder)); !ok || en {
		t.Fatalf("Go to Terminal's Folder should be disabled without OSC7 report (enabled=%v found=%v)", en, ok)
	}
	if err := tt.ChooseMenuItem(trPeek(c.app, i18n.KeyFilesShowInFinder)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(revealed, []string{c.Left.CurrentPath.Peek()}) {
		t.Fatalf("revealLocal calls %v", revealed)
	}

	// ShowHidden Files checkbox state toggles and reveals dotfiles.
	writeFixture(t, root, ".secret", "s")
	tt.Click("Left Actions")
	tt.Frame()
	if chk, _ := menuItemChecked(tt, trPeek(c.app, i18n.KeyFilesShowHidden)); chk {
		t.Fatal("Show Hidden Files initially checked")
	}
	tt.ChooseMenuItem(trPeek(c.app, i18n.KeyFilesShowHidden))
	if !c.ShowHidden.Peek() {
		t.Fatal("Show Hidden Files did not turn on")
	}
	tt.Click("Left Actions")
	tt.Frame()
	if chk, ok := menuItemChecked(tt, trPeek(c.app, i18n.KeyFilesShowHidden)); !ok || !chk {
		t.Fatal("Show Hidden Files should be checked when enabled")
	}
	tt.ChooseMenuItem(trPeek(c.app, i18n.KeyFilesShowHidden))
	if c.ShowHidden.Peek() {
		t.Fatal("Show Hidden Files did not turn off")
	}

	// Collision Policy submenu from Actions menu works.
	chooseActionItem(t, tt, "Left", trPeek(c.app, i18n.KeyFilesCollisionPolicy), trPeek(c.app, i18n.KeyFilesKeepBoth))
	if c.Collision.Peek() != sftp.CollisionKeepBoth {
		t.Fatalf("collision policy %v", c.Collision.Peek())
	}
}

func TestDesktopActionsMenuCopyCountCollisionTransfersAndTopBar(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "a.txt", "a")
	writeFixture(t, root, "b.txt", "b")
	c, tt := newFileTester(t, root)
	peerDir := t.TempDir()
	c.SetPaneLocal(c.Right, peerDir)
	c.ShowPane(c.Left)
	tt.Frame()

	// Permanent toolbar clutter removed.
	for _, gone := range []string{
		trPeek(c.app, i18n.KeyFilesHiddenFiles),
		trPeek(c.app, i18n.KeyFilesNewFolder),
		trPeek(c.app, i18n.KeyFilesCollisionAsk),
	} {
		if _, ok := tt.Find(gone); ok {
			t.Fatalf("legacy permanent toolbar control %q still visible; texts=%v", gone, tt.Texts())
		}
	}

	// Collision submenu works and Transfers toggles the queue even with 0 jobs.
	chooseActionItem(t, tt, "Left", trPeek(c.app, i18n.KeyFilesCollisionPolicy), trPeek(c.app, i18n.KeyFilesKeepBoth))
	if c.Collision.Peek() != sftp.CollisionKeepBoth {
		t.Fatalf("collision policy %v", c.Collision.Peek())
	}
	if c.QueueOpen.Peek() || len(c.QueueJobs.Peek()) != 0 {
		t.Fatalf("unexpected initial queue state open=%v jobs=%d", c.QueueOpen.Peek(), len(c.QueueJobs.Peek()))
	}
	chooseActionItem(t, tt, "Left", trPeek(c.app, i18n.KeyFilesTransfers))
	if !c.QueueOpen.Peek() || !slices.Contains(tt.Texts(), trPeek(c.app, i18n.KeyFilesNoTransfers)) {
		t.Fatalf("Transfers menu did not open empty queue: open=%v texts=%v", c.QueueOpen.Peek(), tt.Texts())
	}
	chooseActionItem(t, tt, "Left", trPeek(c.app, i18n.KeyFilesTransfers))
	if c.QueueOpen.Peek() {
		t.Fatal("Transfers menu did not close queue")
	}

	// Select 2 items -> Actions menu offers "Copy 2 to Local" (peer is local Right).
	clickRowAt(t, tt, "a.txt", 0)
	clickRowAt(t, tt, "b.txt", ui.Cmd)
	tt.Click("Left Actions")
	tt.Frame()
	peerName := paneSourceNamePeek(c, c.Right)
	copyCountLabel := trfPeek(c.app, i18n.KeyFilesCopyCountTo, 2, peerName)
	if en, ok := menuItemEnabled(tt, copyCountLabel); !ok || !en {
		t.Fatalf("missing enabled %q in %v", copyCountLabel, tt.Menu())
	}
	tt.CloseMenu()

	// Choose Copy N to <peer> actually transfers both files and populates the queue.
	chooseActionItem(t, tt, "Left", trfPeek(c.app, i18n.KeyFilesCopyCountTo, 2, paneSourceNamePeek(c, c.Right)))
	if !waitUntil(tt, func() bool {
		_, e1 := os.Stat(filepath.Join(peerDir, "a.txt"))
		_, e2 := os.Stat(filepath.Join(peerDir, "b.txt"))
		return e1 == nil && e2 == nil
	}) {
		t.Fatalf("Copy N to peer failed: %v", c.QueueJobs.Peek())
	}
	if len(c.QueueJobs.Peek()) == 0 || !c.QueueOpen.Peek() {
		t.Fatalf("queue not populated/opened after transfer: %v open=%v", c.QueueJobs.Peek(), c.QueueOpen.Peek())
	}
}

func TestDesktopBlankAreaContextMenu(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "only.txt", "x")
	c, tt := newFileTester(t, root)
	c.ShowPane(c.Left)
	tt.Frame()

	lastR, ok := tt.Find("only.txt")
	if !ok {
		t.Fatal("only.txt missing")
	}
	// Point well below the last row, still inside the left pane's ScrollView.
	p := ui.Point{X: lastR.X + 20, Y: lastR.Center().Y + 120}
	tt.RightClickAt(p)
	tt.Frame()

	want := []string{
		trPeek(c.app, i18n.KeyFilesNewFolderEllipsis),
		"-",
		trPeek(c.app, i18n.KeyFilesGoToFolderEllipsis),
		trPeek(c.app, i18n.KeyFilesGoToTerminalFolder),
		trPeek(c.app, i18n.KeyCommonRefresh),
		trPeek(c.app, i18n.KeyFilesShowHidden),
	}
	if got := tt.Menu(); !slices.Equal(got, want) {
		t.Fatalf("blank menu %v want %v", got, want)
	}
	tt.ChooseMenuItem(trPeek(c.app, i18n.KeyFilesNewFolderEllipsis))
	if !c.Left.NewFolderOpen.Peek() {
		t.Fatal("blank menu New Folder did not open inline bar")
	}
	c.Left.NewFolderOpen.Set(false)
	tt.Frame()

	// Right-click on the parent ".." row also presents blank-area menu.
	tt.RightClick("..")
	tt.Frame()
	if got := tt.Menu(); !slices.Equal(got, want) {
		t.Fatalf("parent-row menu %v want %v", got, want)
	}
	tt.ChooseMenuItem(trPeek(c.app, i18n.KeyFilesGoToFolderEllipsis))
	if !c.GoToFolderOpen.Peek() || c.goToFolderTarget() != c.Left {
		t.Fatalf("blank menu Go to Folder did not target left pane: open=%v target=%v", c.GoToFolderOpen.Peek(), c.goToFolderTarget())
	}
	c.CloseGoToFolder()
	tt.Frame()
}

func TestGoToFolderModalAndNavigateToPathAPI(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	docs := filepath.Join(home, "Documents")
	if err := os.Mkdir(docs, 0700); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(home, "Documents", "Work")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	notDir := writeFixture(t, root, "file.txt", "x")
	t.Setenv("HOME", home)

	c, tt := newFileTester(t, root)
	c.ShowPane(c.Left)
	tt.Frame()

	// Open modal from Left Actions; target label is Local.
	tt.Click("Left Actions")
	tt.Frame()
	tt.ChooseMenuItem(trPeek(c.app, i18n.KeyFilesGoToFolderEllipsis))
	if !c.GoToFolderOpen.Peek() {
		t.Fatal("Go to Folder modal did not open")
	}
	if !slices.Contains(tt.Texts(), trPeek(c.app, i18n.KeyFilesGoToFolderTitle)) || !slices.Contains(tt.Texts(), trPeek(c.app, i18n.KeyFilesLocal)) {
		t.Fatalf("Go to Folder sheet content missing: %v", tt.Texts())
	}

	// Invalid path keeps modal open, sets error, and does not move the pane.
	c.GoToFolderPath.Set(filepath.Join(home, "definitely-missing"))
	tt.Frame()
	tt.Click(trPeek(c.app, i18n.KeyFilesOK))
	tt.Frame()
	if !c.GoToFolderOpen.Peek() || c.GoToFolderError.Peek() == "" || c.Left.CurrentPath.Peek() != root {
		t.Fatalf("invalid path state open=%v err=%q path=%q", c.GoToFolderOpen.Peek(), c.GoToFolderError.Peek(), c.Left.CurrentPath.Peek())
	}
	if !slices.Contains(tt.Texts(), c.GoToFolderError.Peek()) {
		t.Fatalf("error text not rendered in sheet: %v", tt.Texts())
	}

	// Cancel closes without navigating and clears error.
	tt.Click(trPeek(c.app, i18n.KeyCommonCancel))
	tt.Frame()
	if c.GoToFolderOpen.Peek() || c.GoToFolderError.Peek() != "" {
		t.Fatalf("cancel did not close cleanly: %v %q", c.GoToFolderOpen.Peek(), c.GoToFolderError.Peek())
	}

	// "~" expansion through modal + Enter/OK navigates to ~/Documents.
	c.OpenGoToFolder(c.Left)
	tt.Frame()
	c.GoToFolderPath.Set("~/Documents")
	tt.Frame()
	tt.Click(trPeek(c.app, i18n.KeyFilesOK))
	tt.Frame()
	if c.GoToFolderOpen.Peek() || c.Left.CurrentPath.Peek() != docs {
		t.Fatalf("tilde navigation path %q open=%v err=%q", c.Left.CurrentPath.Peek(), c.GoToFolderOpen.Peek(), c.GoToFolderError.Peek())
	}

	// Direct NavigateToPath relative, cleaning, errors, nil pane.
	if err := c.NavigateToPath(c.Left, "Work/"); err != nil || c.Left.CurrentPath.Peek() != nested {
		t.Fatalf("relative NavigateToPath err=%v path=%q", err, c.Left.CurrentPath.Peek())
	}
	if err := c.NavigateToPath(c.Left, "  ..  "); err != nil || c.Left.CurrentPath.Peek() != docs {
		t.Fatalf("parent relative NavigateToPath err=%v path=%q", err, c.Left.CurrentPath.Peek())
	}
	if err := c.NavigateToPath(c.Left, notDir); err == nil || c.Left.CurrentPath.Peek() != docs {
		t.Fatalf("file target accepted: err=%v path=%q", err, c.Left.CurrentPath.Peek())
	}
	if err := c.NavigateToPath(c.Left, "   "); err == nil {
		t.Fatal("blank target accepted")
	}
	if err := c.NavigateToPath(nil, "/tmp"); err == nil {
		t.Fatal("nil pane accepted")
	}
	emptyRemote := newPaneState("remote-test", false, PaneRemote, "/tmp")
	if err := c.NavigateToPath(emptyRemote, "/var"); err == nil {
		t.Fatal("remote pane with no machine accepted NavigateToPath")
	}

	// Remote Go to Folder modal + NavigateToPath on loopback SFTP.
	srv := startLoopbackSFTP(t, "loopback")
	remoteSub := filepath.Join(srv.rootDir, "varlog")
	if err := os.Mkdir(remoteSub, 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, remoteSub, "sys.log", "hello")
	if err := c.app.SaveIdentity(srv.identity); err != nil {
		t.Fatal(err)
	}
	if err := c.app.SaveMachine(srv.machine); err != nil {
		t.Fatal(err)
	}
	c.SetPaneRemote(c.Right, srv.machine.ID, srv.rootDir)
	if !waitUntil(tt, func() bool {
		return !c.Right.Loading.Peek() && c.Right.CurrentPath.Peek() == srv.rootDir && len(c.Right.Entries.Peek()) == 1
	}) {
		t.Fatalf("remote load failed: %s", c.Right.Error.Peek())
	}
	c.OpenGoToFolder(c.Right)
	c.GoToFolderPath.Set("varlog")
	tt.Frame()
	tt.Click(trPeek(c.app, i18n.KeyFilesOK))
	if !waitUntil(tt, func() bool {
		return !c.GoToFolderOpen.Peek() && c.Right.CurrentPath.Peek() == remoteSub && !c.Right.Loading.Peek()
	}) {
		t.Fatalf("remote Go to Folder path %q err %q", c.Right.CurrentPath.Peek(), c.Right.Error.Peek())
	}
	// Relative remote navigation resolves against current remote folder.
	if err := c.NavigateToPath(c.Right, ".."); err != nil {
		t.Fatal(err)
	}
	if !waitUntil(tt, func() bool { return c.Right.CurrentPath.Peek() == srv.rootDir && !c.Right.Loading.Peek() }) {
		t.Fatalf("remote relative .. failed: %q %s", c.Right.CurrentPath.Peek(), c.Right.Error.Peek())
	}
}

func TestRemoteDoubleClickNoOpAndRemoteRowMenu(t *testing.T) {
	srv := startLoopbackSFTP(t, "loopback")
	writeFixture(t, srv.rootDir, "notes.txt", "remote")
	sub := filepath.Join(srv.rootDir, "subdir")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	c, tt := newFileTester(t, t.TempDir())
	if err := c.app.SaveIdentity(srv.identity); err != nil {
		t.Fatal(err)
	}
	if err := c.app.SaveMachine(srv.machine); err != nil {
		t.Fatal(err)
	}
	var opened []string
	c.openLocal = func(p string) error { opened = append(opened, p); return nil }
	c.SetPaneRemote(c.Left, srv.machine.ID, srv.rootDir)
	if !waitUntil(tt, func() bool { return !c.Left.Loading.Peek() && len(c.Left.Entries.Peek()) == 2 }) {
		t.Fatalf("remote entries: %s", c.Left.Error.Peek())
	}
	tt.Frame()

	// Double-click on remote file is a no-op (neither local open nor navigation).
	doubleClickRow(t, tt, "notes.txt")
	frames(tt, 5)
	if c.Left.CurrentPath.Peek() != srv.rootDir || len(opened) != 0 {
		t.Fatalf("remote file double click side effect: path=%q opened=%v", c.Left.CurrentPath.Peek(), opened)
	}

	// Remote file row menu: no Open, includes peer Copy, Edit Remote File, Rename, Copy Path, Delete.
	if err := tt.RightClick("notes.txt"); err != nil {
		t.Fatal(err)
	}
	peerName := paneSourceNamePeek(c, c.Right)
	want := []string{
		trfPeek(c.app, i18n.KeyFilesCopyTo, peerName),
		"-",
		trPeek(c.app, i18n.KeyFilesRenameEllipsis),
		trPeek(c.app, i18n.KeyFilesCopyPath),
		"-",
		trPeek(c.app, i18n.KeyFilesEditRemoteFile),
		"-",
		trPeek(c.app, i18n.KeyFilesDeleteEllipsis),
	}
	if got := tt.Menu(); !slices.Equal(got, want) {
		t.Fatalf("remote file menu %v want %v", got, want)
	}
	tt.CloseMenu()

	// Remote Actions menu has Upload Files and Open Terminal Here, not Show in Finder.
	c.ShowPane(c.Left)
	tt.Click("Left Actions")
	tt.Frame()
	actions := tt.Menu()
	if !slices.Contains(actions, trPeek(c.app, i18n.KeyFilesUploadFiles)) || !slices.Contains(actions, trPeek(c.app, i18n.KeyFilesOpenTerminalHere)) {
		t.Fatalf("remote actions missing upload/terminal: %v", actions)
	}
	if slices.Contains(actions, trPeek(c.app, i18n.KeyFilesShowInFinder)) {
		t.Fatalf("remote actions should not have Show in Finder: %v", actions)
	}
	tt.CloseMenu()

	// Remote file double-click in compact is still handled without touching local open hook; edit action opens editor.
	chooseContextItem(t, tt, "notes.txt", trPeek(c.app, i18n.KeyFilesEditRemoteFile))
	if !waitUntil(tt, func() bool { return c.Editor.Loaded.Peek() && !c.Editor.Loading.Peek() }) {
		t.Fatalf("remote editor did not load: %s", c.Editor.Error.Peek())
	}
}

func TestGoToTerminalFolderManualSyncDecoupledFromAutoFollow(t *testing.T) {
	srv := startLoopbackSFTP(t, "loopback")
	oscDir := filepath.Join(srv.rootDir, "osc-target")
	if err := os.Mkdir(oscDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, oscDir, "marker.txt", "m")
	c, tt := newFileTester(t, t.TempDir())
	if err := c.app.SaveIdentity(srv.identity); err != nil {
		t.Fatal(err)
	}
	if err := c.app.SaveMachine(srv.machine); err != nil {
		t.Fatal(err)
	}
	c.SetPaneRemote(c.Right, srv.machine.ID, srv.rootDir)
	if !waitUntil(tt, func() bool {
		return !c.Right.Loading.Peek() && c.Right.CurrentPath.Peek() == srv.rootDir && c.Right.connectedClient() != nil
	}) {
		t.Fatalf("remote pane load: %s", c.Right.Error.Peek())
	}
	clientBefore := c.Right.connectedClient()

	c.terminalDir = func(p *PaneState) (string, func() bool, bool) {
		return oscDir, func() bool { return true }, true
	}
	tt.Frame()

	// Menu item is enabled and navigates on existing SFTP connection.
	tt.Click("Right Actions")
	tt.Frame()
	label := trPeek(c.app, i18n.KeyFilesGoToTerminalFolder)
	if en, ok := menuItemEnabled(tt, label); !ok || !en {
		t.Fatalf("Go to Terminal's Folder disabled when report available")
	}
	tt.ChooseMenuItem(label)
	if !waitUntil(tt, func() bool { return c.Right.CurrentPath.Peek() == oscDir && !c.Right.Loading.Peek() }) {
		t.Fatalf("manual terminal folder sync failed: path=%q err=%q", c.Right.CurrentPath.Peek(), c.Right.Error.Peek())
	}
	if c.Right.connectedClient() != clientBefore {
		t.Fatal("Go to Terminal's Folder redialed SFTP connection")
	}
	if _, ok := tt.Find("marker.txt"); !ok {
		t.Fatalf("target dir contents not listed: %v", tt.Texts())
	}

	// Stale report (current() == false) leaves folder unchanged and does not list.
	otherDir := filepath.Join(srv.rootDir, "other")
	if err := os.Mkdir(otherDir, 0700); err != nil {
		t.Fatal(err)
	}
	c.terminalDir = func(p *PaneState) (string, func() bool, bool) {
		return otherDir, func() bool { return false }, true
	}
	tt.Frame()
	c.GoToTerminalFolder(c.Right)
	frames(tt, 10)
	if c.Right.CurrentPath.Peek() != oscDir {
		t.Fatalf("stale terminal report navigated to %q", c.Right.CurrentPath.Peek())
	}

	// No report disables menu item and GoToTerminalFolder is a safe no-op.
	c.terminalDir = func(p *PaneState) (string, func() bool, bool) { return "", nil, false }
	tt.Frame()
	tt.Click("Right Actions")
	tt.Frame()
	if en, ok := menuItemEnabled(tt, label); !ok || en {
		t.Fatalf("expected disabled Go to Terminal's Folder, got enabled=%v found=%v", en, ok)
	}
	tt.CloseMenu()
	c.GoToTerminalFolder(c.Right)
	if c.Right.CurrentPath.Peek() != oscDir {
		t.Fatal("GoToTerminalFolder without report moved pane")
	}

	// Local panes never offer an enabled terminal-folder target.
	c.terminalDir = func(p *PaneState) (string, func() bool, bool) { return oscDir, func() bool { return true }, true }
	c.ShowPane(c.Left)
	tt.Frame()
	tt.Click("Left Actions")
	tt.Frame()
	if en, _ := menuItemEnabled(tt, label); en {
		t.Fatal("local pane should not enable Go to Terminal's Folder")
	}
	tt.CloseMenu()
}

func TestEntryKindTextMatchesTamioKinds(t *testing.T) {
	cases := []struct {
		name string
		dir  bool
		sym  bool
		want string
	}{
		{"Documents", true, false, "folder"},
		{"archive.tar.gz", false, false, "archive"},
		{"notes.TXT", false, false, "txt"},
		{"deploy.sh", false, false, "script"},
		{"main.go", false, false, "script"},
		{"logo.svg", false, false, "image"},
		{"clip.mov", false, false, "video"},
		{"song.flac", false, false, "audio"},
		{"spec.pdf", false, false, "pdf"},
		{"README", false, false, "file"},
		{"shortcut", false, true, "alias"},
		{"custom.xyz", false, false, "xyz"},
	}
	for _, tc := range cases {
		got := entryKindText(sftp.FileEntry{Name: tc.name, IsDir: tc.dir, IsSymlink: tc.sym})
		if got != tc.want {
			t.Errorf("entryKindText(%q)=%q want %q", tc.name, got, tc.want)
		}
	}
}

func TestFilesLightDarkZhCNReactiveAndNoBranding(t *testing.T) {
	for _, loc := range []i18n.Locale{i18n.LocaleEN, i18n.LocaleZHCN} {
		for _, dark := range []bool{false, true} {
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "Documents"), 0700); err != nil {
				t.Fatal(err)
			}
			writeFixture(t, root, "release-notes-production-2026-12-26.tar.gz", "mock")
			c, tt := newThemedFileTester(t, root, loc, dark)
			c.ShowPane(c.Left)
			tt.SetSystemMenus(false)
			tt.Frame()
			frames(tt, 3)

			assertClean := func(stage string) {
				t.Helper()
				for _, txt := range tt.Texts() {
					if strings.Contains(strings.ToLower(txt), "tamio") {
						t.Fatalf("%s: UI rendered forbidden brand text %q", stage, txt)
					}
				}
				if u := tt.Untracked(); len(u) != 0 {
					t.Fatalf("%s: untracked reactive reads: %v", stage, u)
				}
				if st := tt.StaticEffects(); len(st) != 0 {
					t.Fatalf("%s: static effects re-ran: %v", stage, st)
				}
			}
			assertClean("initial")

			// Open drawn row context menu and Go to Folder sheet in both themes/locales.
			if err := tt.RightClick("Documents"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !slices.Contains(tt.Texts(), trLoc(c.app, loc, i18n.KeyFilesCopyPath)) {
				t.Fatalf("%s %v: drawn row menu not rendered: %v", loc, dark, tt.Texts())
			}
			assertClean("row menu")
			tt.Key(0, ui.KeyEscape)
			tt.Frame()

			c.OpenGoToFolder(c.Left)
			tt.Frame()
			if !slices.Contains(tt.Texts(), trLoc(c.app, loc, i18n.KeyFilesGoToFolderTitle)) {
				t.Fatalf("%s %v: localized sheet title missing: %v", loc, dark, tt.Texts())
			}
			if loc == i18n.LocaleZHCN {
				if trPeek(c.app, i18n.KeyFilesGoToFolderEllipsis) != "前往文件夹…" || trPeek(c.app, i18n.KeyFilesShowInFinder) != "在访达中显示" {
					t.Fatalf("zh-CN strings not applied: %q", trPeek(c.app, i18n.KeyFilesGoToFolderEllipsis))
				}
			}
			assertClean("go to folder sheet")
		}
	}
}
