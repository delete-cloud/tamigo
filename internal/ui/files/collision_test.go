package files_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/files"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestFilesDefaultCollisionIsAskAndPromptsOnConflict(t *testing.T) {
	v, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	st, err := state.NewAppState(state.Options{Vault: v, Catalog: i18n.Default()})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = st.Close() }()
	_ = st.SetLocale(i18n.LocaleEN)

	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "prod-1",
		RemoteAddress: "10.0.0.1",
		RemotePort:    "22",
	}
	if err := st.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	localDir := t.TempDir()
	localFile := filepath.Join(localDir, "notes.txt")
	if err := os.WriteFile(localFile, []byte("hello"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	ctrl := files.NewController(st, files.WithLocalRoot(localDir))
	defer ctrl.CloseAll()

	if got := ctrl.Collision.Peek(); got != sftp.CollisionAsk {
		t.Fatalf("default Collision = %q, want %q", got, sftp.CollisionAsk)
	}

	// Simulate connected remote pane already containing notes.txt and a folder "logs".
	ctrl.Right.Kind.Set(files.PaneRemote)
	ctrl.Right.MachineID.Set(m.ID)
	ctrl.Right.CurrentPath.Set("/srv")
	ctrl.Right.Entries.Set([]sftp.FileEntry{
		{Name: "notes.txt", Path: "/srv/notes.txt", IsDir: false},
		{Name: "logs", Path: "/srv/logs", IsDir: true},
	})

	tt := ui.NewTester(func() {
		st.SetPostFn(ui.Current().Post)
		files.PageWithController(st, ctrl)
	}, 1280, 820)
	defer tt.Close()
	tt.Frame()

	// 1. Transferring colliding file under CollisionAsk must pause and show conflict dialog (NOT enqueue yet).
	id, err := ctrl.TransferEntry(ctrl.Left, ctrl.Right, sftp.FileEntry{
		Name: "notes.txt", Path: localFile, IsDir: false,
	})
	if err != nil {
		t.Fatalf("TransferEntry: %v", err)
	}
	if id != uuid.Nil {
		t.Fatalf("expected deferred transfer (uuid.Nil) on conflict, got %s", id)
	}
	if ctrl.PendingConflict.Peek() == nil {
		t.Fatal("expected PendingConflict to be populated")
	}
	if got := len(st.Transfers().Snapshot()); got != 0 {
		t.Fatalf("expected 0 enqueued jobs before user resolves conflict, got %d", got)
	}

	tt.Frame()
	texts := tt.Texts()
	for _, want := range []string{"Cancel", "Skip", "Keep Both", "Replace"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("conflict modal missing button %q in %v", want, texts)
		}
	}

	// 2. Clicking Cancel aborts transfer with 0 jobs enqueued.
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("Click(Cancel): %v", err)
	}
	tt.Frame()
	if ctrl.PendingConflict.Peek() != nil {
		t.Fatal("expected PendingConflict cleared after Cancel")
	}
	if got := len(st.Transfers().Snapshot()); got != 0 {
		t.Fatalf("expected 0 jobs after Cancel, got %d", got)
	}

	// 3. Re-trigger conflict and click Skip -> still 0 jobs.
	_, err = ctrl.TransferEntry(ctrl.Left, ctrl.Right, sftp.FileEntry{
		Name: "notes.txt", Path: localFile, IsDir: false,
	})
	if err != nil {
		t.Fatalf("TransferEntry 2: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Skip"); err != nil {
		t.Fatalf("Click(Skip): %v", err)
	}
	tt.Frame()
	if got := len(st.Transfers().Snapshot()); got != 0 {
		t.Fatalf("expected 0 jobs after Skip, got %d", got)
	}

	// 4. Re-trigger conflict and click Keep Both -> enqueues with CollisionKeepBoth.
	_, err = ctrl.TransferEntry(ctrl.Left, ctrl.Right, sftp.FileEntry{
		Name: "notes.txt", Path: localFile, IsDir: false,
	})
	if err != nil {
		t.Fatalf("TransferEntry 3: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Keep Both"); err != nil {
		t.Fatalf("Click(Keep Both): %v", err)
	}
	tt.Frame()
	if ctrl.PendingConflict.Peek() != nil {
		t.Fatal("expected PendingConflict cleared after Keep Both")
	}
	if got := len(st.Transfers().Snapshot()); got != 1 {
		t.Fatalf("expected 1 job after Keep Both, got %d", got)
	}

	// 5. Folder copied onto existing folder merges directly without prompting.
	// Use an unmounted controller so step 4's real upload finishing in the background
	// cannot fire SetOnFinish -> RefreshPane and leave Right.Loading true mid-assertion.
	mergeCtrl := files.NewController(st, files.WithLocalRoot(localDir))
	defer mergeCtrl.CloseAll()
	mergeCtrl.Right.Kind.Set(files.PaneRemote)
	mergeCtrl.Right.MachineID.Set(m.ID)
	mergeCtrl.Right.CurrentPath.Set("/srv")
	mergeCtrl.Right.Entries.Set([]sftp.FileEntry{
		{Name: "notes.txt", Path: "/srv/notes.txt", IsDir: false},
		{Name: "logs", Path: "/srv/logs", IsDir: true},
	})
	localSub := filepath.Join(localDir, "logs")
	if err := os.MkdirAll(localSub, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	dirJobID, err := mergeCtrl.TransferEntry(mergeCtrl.Left, mergeCtrl.Right, sftp.FileEntry{
		Name: "logs", Path: localSub, IsDir: true,
	})
	if err != nil {
		t.Fatalf("TransferEntry dir: %v", err)
	}
	if dirJobID == uuid.Nil {
		t.Fatal("expected directory-onto-directory transfer to enqueue immediately (merge) without conflict modal")
	}
	if mergeCtrl.PendingConflict.Peek() != nil {
		t.Fatal("unexpected conflict prompt for directory merge")
	}
}

func TestFilesDisconnectMachineOnDelete(t *testing.T) {
	v, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	st, err := state.NewAppState(state.Options{Vault: v, Catalog: i18n.Default()})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = st.Close() }()

	m := domain.Machine{ID: uuid.New(), Name: "bye-box", RemoteAddress: "10.0.0.9", RemotePort: "22"}
	if err := st.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	ctrl := files.NewController(st, files.WithLocalRoot(t.TempDir()))
	defer ctrl.CloseAll()
	ctrl.Right.Kind.Set(files.PaneRemote)
	ctrl.Right.MachineID.Set(m.ID)
	ctrl.Right.Entries.Set([]sftp.FileEntry{{Name: "a.txt", Path: "/a.txt"}})
	ctrl.Editor.Open.Set(true)
	ctrl.Editor.MachineID.Set(m.ID)

	if err := st.DeleteMachine(m.ID); err != nil {
		t.Fatalf("DeleteMachine: %v", err)
	}

	if got := ctrl.Right.MachineID.Peek(); got != uuid.Nil {
		t.Fatalf("expected Right.MachineID cleared on DeleteMachine, got %s", got)
	}
	if len(ctrl.Right.Entries.Peek()) != 0 {
		t.Fatalf("expected Right.Entries cleared on DeleteMachine, got %d", len(ctrl.Right.Entries.Peek()))
	}
	if ctrl.Editor.Open.Peek() {
		t.Fatal("expected remote Editor closed when its machine is deleted")
	}
}

func TestConflictModalApplyToRemainingSwitchUI(t *testing.T) {
	v, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	st, err := state.NewAppState(state.Options{Vault: v, Catalog: i18n.Default()})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = st.Close() }()
	_ = st.SetLocale(i18n.LocaleEN)

	m := domain.Machine{ID: uuid.New(), Name: "prod-batch", RemoteAddress: "10.0.0.5", RemotePort: "22"}
	if err := st.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	dropDir := t.TempDir()
	f1 := filepath.Join(dropDir, "a.txt")
	f2 := filepath.Join(dropDir, "b.txt")
	_ = os.WriteFile(f1, []byte("1"), 0o644)
	_ = os.WriteFile(f2, []byte("2"), 0o644)

	ctrl := files.NewController(st, files.WithLocalRoot(dropDir))
	ctrl.Right.Kind.Set(files.PaneRemote)
	ctrl.Right.MachineID.Set(m.ID)
	ctrl.Right.CurrentPath.Set("/remote")
	ctrl.Right.Entries.Set([]sftp.FileEntry{
		{Name: "a.txt", Path: "/remote/a.txt", Size: 1},
		{Name: "b.txt", Path: "/remote/b.txt", Size: 1},
	})

	tt := ui.NewTester(func() {
		files.PageWithController(st, ctrl)
	}, 1280, 820)
	defer tt.Close()
	tt.Frame()

	if err := ctrl.HandleFileDrop(ctrl.Right, []string{f1, f2}); err != nil {
		t.Fatalf("HandleFileDrop: %v", err)
	}
	tt.Frame()

	if !slices.Contains(tt.Texts(), "Apply to all 1 remaining items") {
		t.Fatalf("expected 'Apply to all 1 remaining items' in conflict modal, got %v", tt.Texts())
	}
	if err := tt.Click("Apply to remaining"); err != nil {
		t.Fatalf("Click(Apply to remaining): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Skip"); err != nil {
		t.Fatalf("Click(Skip): %v", err)
	}
	tt.Frame()
	if ctrl.PendingConflict.Peek() != nil {
		t.Fatal("expected Apply to remaining + Skip to clear both conflicts without re-prompting")
	}
}
