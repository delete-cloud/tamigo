package files

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const longFile = "release-notes-很长很长的中文文件名-for-the-production-cluster-2026-12-24.tar.gz"

func compactFiles(t *testing.T, loc i18n.Locale, w, h float32) (*Controller, *ui.Tester) {
	t.Helper()
	vault, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatal(err)
	}
	app, err := state.NewAppState(state.Options{Vault: vault})
	if err != nil {
		t.Fatal(err)
	}
	app.Locale.Set(loc)
	ctrl := NewController(app, WithLocalRoot(t.TempDir()))
	id := uuid.New()
	if err := app.SaveMachine(domain.Machine{ID: id, Name: "box", RemoteAddress: "box.example", RemotePort: "22", Group: "Production"}); err != nil {
		t.Fatal(err)
	}
	ctrl.Right.Kind.Set(PaneRemote)
	ctrl.Right.MachineID.Set(id)
	ctrl.Right.CurrentPath.Set("/srv/www")
	ctrl.Right.Entries.Set([]sftp.FileEntry{
		{Name: "logs", Path: "/srv/www/logs", IsDir: true},
		{Name: "a.txt", Path: "/srv/www/a.txt", Size: 1536},
		{Name: longFile, Path: "/srv/www/" + longFile, Size: 5 << 20},
	})
	ctrl.ShowPane(ctrl.Right)
	tt := ui.NewTester(func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { PageWithController(app, ctrl) })
	}, w, h)
	t.Cleanup(func() {
		app.SetPostFn(nil)
		tt.Close()
		_ = app.Close()
		_ = vault.Close()
	})
	tt.SetSystemMenus(true)
	tt.Frame()
	return ctrl, tt
}

func tap(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
}

func TestCompactFilesSelectThenAct(t *testing.T) {
	ctrl, tt := compactFiles(t, i18n.LocaleEN, 360, 740)
	pane := ctrl.Right

	// One menu per row, and none of the desktop's four tiny buttons.
	for _, name := range []string{"a.txt", longFile} {
		row, ok := tt.Find(name)
		more, moreOK := tt.Find("More actions for " + name)
		if !ok || !moreOK {
			t.Fatalf("%s: row %v, menu %v in %v", name, ok, moreOK, tt.Texts())
		}
		if row.H < theme.TouchTarget || more.H < theme.TouchTarget || row.X+row.W > more.X+0.5 || more.X+more.W > 360 {
			t.Errorf("%s: row %v, menu %v", name, row, more)
		}
	}
	for _, gone := range []string{"Delete a.txt", "Rename a.txt", "Transfer a.txt"} {
		if _, ok := tt.Find(gone); ok {
			t.Errorf("%q is still on the row", gone)
		}
	}

	tap(t, tt, "a.txt")
	if !tt.HasExactText("1 selected") || !tt.HasText("Copy to ") {
		t.Fatalf("no selection bar: %v", tt.Texts())
	}
	// With a selection started, a folder joins it instead of opening.
	tap(t, tt, "logs")
	if !tt.HasExactText("2 selected") || pane.CurrentPath.Peek() != "/srv/www" {
		t.Fatalf("folder was opened during selection: %q %v", pane.CurrentPath.Peek(), tt.Texts())
	}
	tap(t, tt, "Delete…")
	if got := len(pane.ConfirmDelete.Peek()); got != 2 || !tt.HasText("Permanently delete 2 items?") {
		t.Fatalf("delete must ask first, for both: %d %v", got, tt.Texts())
	}
	tap(t, tt, "Cancel")
	tap(t, tt, "Clear Selection")
	if tt.HasText("selected") || len(pane.SelectedPaths.Peek()) != 0 {
		t.Fatalf("selection not cleared: %v", tt.Texts())
	}

	// Hiding the filter also ends it, or files would stay hidden unexplained.
	tap(t, tt, "Filter files")
	pane.Filter.Set("a.t")
	tt.Frame()
	if tt.HasExactText("logs") {
		t.Fatal("filter not applied")
	}
	tap(t, tt, "Filter files")
	if pane.Filter.Peek() != "" || !tt.HasExactText("logs") {
		t.Fatal("closing the filter left it active")
	}
	if u, e := tt.Untracked(), tt.StaticEffects(); len(u)+len(e) > 0 {
		t.Fatalf("reactive diagnostics: %v %v", u, e)
	}
}

func TestCompactFilesMenusAndBarsFit(t *testing.T) {
	for _, tc := range []struct {
		loc          i18n.Locale
		w, h         float32
		menu, cancel string
		want         []string
	}{
		{i18n.LocaleEN, 360, 740, "More actions for a.txt", "Cancel", []string{"Rename…", "Delete…"}},
		{i18n.LocaleZHCN, 430, 932, "更多操作：a.txt", "取消", nil},
		{i18n.LocaleZHCN, 844, 390, "更多操作：a.txt", "取消", nil},
	} {
		ctrl, tt := compactFiles(t, tc.loc, tc.w, tc.h)
		tap(t, tt, tc.menu)
		for _, item := range tc.want {
			if !slices.Contains(tt.Menu(), item) {
				t.Errorf("row menu lacks %q: %v", item, tt.Menu())
			}
		}
		tt.CloseMenu()

		ctrl.Right.ConfirmDelete.Set([]sftp.FileEntry{{Name: longFile, Path: "/srv/www/" + longFile}})
		ctrl.QueueJobs.Set([]sftp.TransferProgress{{JobID: uuid.New(), State: sftp.StateRunning, CurrentFile: longFile, TotalBytes: 100, DoneBytes: 40, BytesPerSecond: 2048, ETASeconds: 30}})
		tt.Frame()
		for _, label := range []string{tc.cancel, "Transfer Queue", "Cancel Active Transfer"} {
			r, ok := tt.Find(label)
			if !ok || r.X < 0 || r.X+r.W > tc.w+0.5 || r.Y+r.H > tc.h+0.5 {
				t.Errorf("%v×%v: %q at %v, %v", tc.w, tc.h, label, r, ok)
			}
		}
		// The name of what is deleted is wrapped, not cut.
		found := false
		for _, text := range tt.Texts() {
			if strings.Contains(text, longFile) && text != longFile {
				if r, ok := tt.Find(text); ok && r.X >= 0 && r.X+r.W <= tc.w+0.5 {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("%v×%v: delete question leaves the screen: %v", tc.w, tc.h, tt.Texts())
		}
	}
}

func TestCompactRemoteEditorStaysAboveKeyboard(t *testing.T) {
	ctrl, tt := compactFiles(t, i18n.LocaleEN, 390, 844)
	ctrl.Editor.Open.Set(true)
	tt.Frame()
	tt.SetInsets(47, 0, 336, 0)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	r, ok := tt.Find("Close Editor")
	if !ok || r.Y < 47 || r.Y+r.H > 844-336 {
		t.Fatalf("Close Editor at %v, %v; the keyboard starts at %v", r, ok, 844-336)
	}
}

func TestCompactFilesPicksServerFromList(t *testing.T) {
	ctrl, tt := compactFiles(t, i18n.LocaleEN, 360, 740)
	ctrl.Right.MachineID.Set(uuid.Nil)
	tt.Frame()
	r, ok := tt.Find("Right box")
	if !ok || r.H < theme.TouchTarget || r.W < 280 {
		t.Fatalf("server row %v, %v in %v", r, ok, tt.Texts())
	}
	if tt.HasText("box.example") {
		t.Error("the list exposes the address")
	}
}
