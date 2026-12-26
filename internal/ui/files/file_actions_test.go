package files

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func writeFixture(t *testing.T, root, name, data string) string {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.WriteFile(p, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func newFileTester(t *testing.T, root string) (*Controller, *ui.Tester) {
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
	_ = app.SetLocale(i18n.LocaleEN)
	c := NewController(app, WithLocalRoot(root))
	tt := ui.NewTester(func() {
		app.SetPostFn(ui.Current().Post)
		PageWithController(app, c)
	}, 1280, 820)
	t.Cleanup(tt.Close)
	t.Cleanup(c.CloseAll)
	tt.SetSystemMenus(true)
	tt.Frame()
	return c, tt
}

func chooseContextItem(t *testing.T, tt *ui.Tester, rowLabel string, path ...string) {
	t.Helper()
	if rowLabel != "" {
		if err := tt.RightClick(rowLabel); err != nil {
			t.Fatalf("RightClick(%q): %v", rowLabel, err)
		}
	}
	if err := tt.ChooseMenuItem(path...); err != nil {
		t.Fatalf("ChooseMenuItem(%v): %v", path, err)
	}
	tt.Frame()
}

func pointFor(t *testing.T, tt *ui.Tester, label string) ui.Point {
	t.Helper()
	row, ok := tt.Find(label)
	if !ok {
		t.Fatalf("%q missing: %v", label, tt.Texts())
	}
	return row.Center()
}

func TestFileMultipleSelectionTrashRefusalAndVisibility(t *testing.T) {
	root := t.TempDir()
	a := writeFixture(t, root, "a.txt", "aa")
	b := writeFixture(t, root, "b.txt", "bb")
	d := writeFixture(t, root, "d.txt", "dd")
	c, tt := newFileTester(t, root)
	click := func(name string, mods ui.Modifiers) {
		tt.HoldModifiers(mods)
		tt.ClickAt(pointFor(t, tt, name))
		tt.HoldModifiers(0)
		tt.Frame()
	}
	click("a.txt", 0)
	click("d.txt", ui.Shift)
	if len(c.Left.SelectedPaths.Peek()) != 3 {
		t.Fatalf("shift range %v", c.Left.SelectedPaths.Peek())
	}
	click("b.txt", ui.Cmd)
	if !c.Left.SelectedPaths.Peek()[a] || !c.Left.SelectedPaths.Peek()[d] || c.Left.SelectedPaths.Peek()[b] {
		t.Fatalf("Cmd toggle %v", c.Left.SelectedPaths.Peek())
	}
	var trashed []string
	bin := t.TempDir()
	c.trash = func(p string) error {
		trashed = append(trashed, p)
		if p == d {
			return errors.New("trash refused")
		}
		return os.Rename(p, filepath.Join(bin, filepath.Base(p)))
	}
	chooseContextItem(t, tt, "a.txt", trPeek(c.app, i18n.KeyFilesDeleteEllipsis))
	if !slices.Contains(tt.Texts(), "Move 2 items to Trash?") {
		t.Fatalf("prompt %v", tt.Texts())
	}
	c.Left.Filter.Set("a.txt")
	tt.Frame()
	click("Move to Trash", 0)
	if len(trashed) != 0 {
		t.Fatalf("deleted hidden selection %v", trashed)
	}
	c.Left.Filter.Set("")
	tt.Frame()
	click("a.txt", 0)
	click("d.txt", ui.Cmd)
	chooseContextItem(t, tt, "d.txt", trPeek(c.app, i18n.KeyFilesDeleteEllipsis))
	click("Move to Trash", 0)
	if !slices.Equal(trashed, []string{a, d}) || !strings.Contains(c.Left.Error.Peek(), "trash refused") {
		t.Fatalf("trash %v %q", trashed, c.Left.Error.Peek())
	}
	for _, p := range []string{filepath.Join(bin, "a.txt"), b, d} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFileDragCopiesSelectionToLocalFolderAndPeer(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "folder")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "first.txt", "1")
	writeFixture(t, root, "second.txt", "2")
	c, tt := newFileTester(t, root)
	peer := t.TempDir()
	c.SetPaneLocal(c.Right, peer)
	tt.Frame()
	first := pointFor(t, tt, "first.txt")
	tt.ClickAt(first)
	tt.HoldModifiers(ui.Cmd)
	tt.ClickAt(pointFor(t, tt, "second.txt"))
	tt.HoldModifiers(0)
	tt.Frame()
	tt.Drag(first, pointFor(t, tt, "folder"))
	if !waitUntil(tt, func() bool {
		return len(c.QueueJobs.Peek()) == 2 && c.QueueJobs.Peek()[0].State == sftp.StateDone && c.QueueJobs.Peek()[1].State == sftp.StateDone
	}) {
		t.Fatalf("folder drop jobs %+v; %s", c.QueueJobs.Peek(), c.Left.Error.Peek())
	}
	for _, dir := range []string{root, sub} {
		for _, name := range []string{"first.txt", "second.txt"} {
			if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	chooseContextItem(t, tt, "first.txt", trfPeek(c.app, i18n.KeyFilesCopyTo, paneSourceNamePeek(c, c.Right)))
	if !waitUntil(tt, func() bool { _, err := os.Stat(filepath.Join(peer, "first.txt")); return err == nil }) {
		t.Fatalf("peer copy %+v", c.QueueJobs.Peek())
	}
}

func TestFileRemoteMoveDropConflictAndPicker(t *testing.T) {
	srv := startLoopbackSFTP(t, "loopback")
	root := t.TempDir()
	p1 := writeFixture(t, root, "picked.txt", "one")
	p2 := writeFixture(t, root, "picked other.txt", "two")
	sub := filepath.Join(srv.rootDir, "folder")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	remote := writeFixture(t, srv.rootDir, "remote.txt", "original")
	writeFixture(t, sub, "picked.txt", "before")
	c, tt := newFileTester(t, root)
	if err := c.app.SaveIdentity(srv.identity); err != nil {
		t.Fatal(err)
	}
	if err := c.app.SaveMachine(srv.machine); err != nil {
		t.Fatal(err)
	}
	c.SetPaneRemote(c.Right, srv.machine.ID, srv.rootDir)
	if !waitUntil(tt, func() bool { return !c.Right.Loading.Peek() && len(c.Right.Entries.Peek()) == 2 }) {
		t.Fatal(c.Right.Error.Peek())
	}
	folder := pointFor(t, tt, "folder")
	if !tt.DropFiles(folder, p1, p2) {
		t.Fatal("folder refused native drop")
	}
	if !waitUntil(tt, func() bool { return c.PendingConflict.Peek() != nil }) {
		t.Fatalf("missing subfolder prompt %q", c.Right.Error.Peek())
	}
	conflict := c.PendingConflict.Peek()
	if conflict.Destination != sub || conflict.Remaining != 1 {
		t.Fatalf("unexpected subfolder conflict %+v", conflict)
	}
	c.CancelConflict()
	tt.Frame()
	tt.Drag(pointFor(t, tt, "remote.txt"), pointFor(t, tt, "folder"))
	if !waitUntil(tt, func() bool { return !c.Right.Loading.Peek() && len(c.Right.Entries.Peek()) == 1 }) {
		t.Fatalf("remote move %q %v", c.Right.Error.Peek(), tt.Texts())
	}
	if _, err := os.Stat(remote); !os.IsNotExist(err) {
		t.Fatalf("source not moved: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(sub, "remote.txt")); err != nil || string(data) != "original" {
		t.Fatalf("%s %v", data, err)
	}
	c.requestUpload(c.Right, func() ([]string, error) { return []string{p1, p2}, nil })
	if !waitUntil(tt, func() bool {
		return len(c.QueueJobs.Peek()) == 2 && !c.Right.Loading.Peek() && len(c.Right.Entries.Peek()) == 3
	}) {
		t.Fatalf("picker %+v %s", c.QueueJobs.Peek(), c.Right.Error.Peek())
	}
	c.readClipboard = func() ([]string, error) { return []string{p1, p2}, nil }
	tt.Key(ui.Cmd, ui.KeyV)
	if !waitUntil(tt, func() bool { return c.PendingConflict.Peek() != nil }) || c.PendingConflict.Peek().Remaining != 1 {
		t.Fatalf("Cmd-V lost files %s", c.Right.Error.Peek())
	}
	c.CancelConflict()
	tt.Frame()
	var picked []sftp.FileEntry
	for _, e := range c.Right.Entries.Peek() {
		if !e.IsDir {
			picked = append(picked, e)
		}
	}
	if len(picked) != 2 {
		t.Fatal(picked)
	}
	if err := c.drop(paneDragItem{source: c.Right.location(), entries: picked}, c.Right, sub); err != nil {
		t.Fatal(err)
	}
	if !waitUntil(tt, func() bool {
		return strings.Contains(c.Right.Error.Peek(), "already exists") || !c.Right.Loading.Peek() && len(c.Right.Entries.Peek()) != 3
	}) {
		t.Fatalf("expected collision on move %v", tt.Texts())
	}
	if data, err := os.ReadFile(filepath.Join(sub, "picked.txt")); err != nil || string(data) != "before" {
		t.Fatalf("overwrote remote file %s %v", data, err)
	}
	if !waitUntil(tt, func() bool { return !c.Right.Loading.Peek() }) {
		t.Fatal("stuck refreshing")
	}
	c.Right.ConfirmDelete.Set(picked)
	tt.Frame()
	if !slices.Contains(tt.Texts(), "Permanently delete 2 items?") {
		t.Fatalf("remote delete prompt %v", tt.Texts())
	}
	c.deleteEntries(c.Right, picked)
	if !waitUntil(tt, func() bool { return !c.Right.Loading.Peek() && len(c.Right.Entries.Peek()) == 1 }) {
		t.Fatalf("multiple delete failed %s", c.Right.Error.Peek())
	}
	c.requestUpload(c.Right, func() ([]string, error) { return []string{p1}, nil })
	c.Right.SessionID.Set(uuid.New())
	if !waitUntil(tt, func() bool { return strings.Contains(c.Right.Error.Peek(), "destination changed") }) || c.PendingConflict.Peek() != nil {
		t.Fatalf("stale picker delivery %s", c.Right.Error.Peek())
	}
}

func TestDirectoryMergeKeepsExistingChildren(t *testing.T) {
	srv := startLoopbackSFTP(t, "fixture")
	root := t.TempDir()
	local := filepath.Join(root, "folder")
	remote := filepath.Join(srv.rootDir, "folder")
	for _, dir := range []string{local, remote} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	before := writeFixture(t, remote, "same.txt", "before")
	writeFixture(t, local, "same.txt", "after")
	c, tt := newFileTester(t, root)
	if err := c.app.SaveIdentity(srv.identity); err != nil {
		t.Fatal(err)
	}
	if err := c.app.SaveMachine(srv.machine); err != nil {
		t.Fatal(err)
	}
	c.SetPaneRemote(c.Right, srv.machine.ID, srv.rootDir)
	if !waitUntil(tt, func() bool { return !c.Right.Loading.Peek() && len(c.Right.Entries.Peek()) == 1 }) {
		t.Fatal(c.Right.Error.Peek())
	}
	if err := c.UploadLocalPaths(c.Right, []string{local}); err != nil {
		t.Fatal(err)
	}
	if !waitUntil(tt, func() bool {
		after, err := os.ReadFile(filepath.Join(remote, "same 2.txt"))
		return err == nil && string(after) == "after"
	}) {
		t.Fatal("missing second copy", c.QueueJobs.Peek())
	}
	data, err := os.ReadFile(before)
	if err != nil || string(data) != "before" {
		t.Fatal("overwrote existing child")
	}
}

func TestPickerRejectsRetargetedServer(t *testing.T) {
	srv := startLoopbackSFTP(t, "fixture")
	root := t.TempDir()
	picked := writeFixture(t, root, "upload.txt", "test")
	c, tt := newFileTester(t, root)
	if err := c.app.SaveIdentity(srv.identity); err != nil {
		t.Fatal(err)
	}
	if err := c.app.SaveMachine(srv.machine); err != nil {
		t.Fatal(err)
	}
	c.SetPaneRemote(c.Right, srv.machine.ID, srv.rootDir)
	if !waitUntil(tt, func() bool { return !c.Right.Loading.Peek() && c.Right.CurrentPath.Peek() == srv.rootDir }) {
		t.Fatal(c.Right.Error.Peek())
	}
	release := make(chan struct{})
	c.requestUpload(c.Right, func() ([]string, error) { <-release; return []string{picked}, nil })
	changed := srv.machine
	b := startLoopbackSFTP(t, "replacement")
	changed.RemotePort = b.machine.RemotePort
	err := c.app.SaveMachine(changed)
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if !waitUntil(tt, func() bool { return c.Right.Error.Peek() != "" || len(c.QueueJobs.Peek()) != 0 }) || len(c.QueueJobs.Peek()) != 0 {
		t.Fatal("queued picker for a changed destination")
	}
}

func TestPickerUploadsBothFilesWithSameBaseName(t *testing.T) {
	srv := startLoopbackSFTP(t, "fixture")
	root := t.TempDir()
	a := writeFixture(t, root, "same.txt", "first")
	b := writeFixture(t, t.TempDir(), "same.txt", "second")
	c, tt := newFileTester(t, root)
	if err := c.app.SaveIdentity(srv.identity); err != nil {
		t.Fatal(err)
	}
	if err := c.app.SaveMachine(srv.machine); err != nil {
		t.Fatal(err)
	}
	c.SetPaneRemote(c.Right, srv.machine.ID, srv.rootDir)
	if !waitUntil(tt, func() bool { return !c.Right.Loading.Peek() && c.Right.CurrentPath.Peek() == srv.rootDir }) {
		t.Fatal(c.Right.Error.Peek())
	}
	c.requestUpload(c.Right, func() ([]string, error) { return []string{a, b}, nil })
	if !waitUntil(tt, func() bool {
		for name, want := range map[string]string{"same.txt": "first", "same 2.txt": "second"} {
			got, err := os.ReadFile(filepath.Join(srv.rootDir, name))
			if err != nil || string(got) != want {
				return false
			}
		}
		return true
	}) {
		t.Fatal("lost one of the selected files", c.QueueJobs.Peek())
	}
}

func TestEvictedClientDoesNotRetargetEditor(t *testing.T) {
	a, b := startLoopbackSFTP(t, "original"), startLoopbackSFTP(t, "different")
	f := writeFixture(t, a.rootDir, "draft.txt", "original")
	c, tt := newFileTester(t, t.TempDir())
	if err := c.app.SaveIdentity(a.identity); err != nil {
		t.Fatal(err)
	}
	if err := c.app.SaveMachine(a.machine); err != nil {
		t.Fatal(err)
	}
	c.SetPaneRemote(c.Right, a.machine.ID, a.rootDir)
	if !waitUntil(tt, func() bool { return !c.Right.Loading.Peek() && c.Right.connectedClient() != nil }) {
		t.Fatal(c.Right.Error.Peek())
	}
	c.Right.evictRemoteClient(c.Right.connectedClient())
	changed := a.machine
	changed.RemotePort = b.machine.RemotePort
	if err := c.app.SaveMachine(changed); err != nil {
		t.Fatal(err)
	}
	c.OpenRemoteEditor(c.Right, f)
	if !waitUntil(tt, func() bool { return !c.Editor.Loading.Peek() }) || c.Editor.Loaded.Peek() || len(c.app.Vault().KnownHosts()) != 1 || c.Editor.Error.Peek() == "" {
		t.Fatal("editor used a different SSH endpoint")
	}
}
