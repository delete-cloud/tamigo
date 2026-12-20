package files_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/sftp"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/ui/files"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/google/uuid"
)

func TestHandleFileDropNavigatesLocalAndUploadsWithCollisionPrompt(t *testing.T) {
	v, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	st, err := state.NewAppState(state.Options{Vault: v, Catalog: i18n.Default()})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = st.Close() }()

	m1 := domain.Machine{
		ID:            uuid.New(),
		Name:          "prod-1",
		RemoteAddress: "10.0.0.1",
		RemotePort:    "22",
	}
	if err := st.SaveMachine(m1); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	ctrl := files.NewController(st, files.WithPostFn(func(fn func()) { fn() }))
	defer ctrl.CloseAll()

	// 1. Dropping a local directory onto a local pane navigates to that directory.
	dropDir := t.TempDir()
	if err := ctrl.HandleFileDrop(ctrl.Left, []string{dropDir}); err != nil {
		t.Fatalf("HandleFileDrop(local dir): %v", err)
	}
	if ctrl.Left.CurrentPath.Peek() != dropDir {
		t.Fatalf("Left.CurrentPath = %q, want %q", ctrl.Left.CurrentPath.Peek(), dropDir)
	}

	// 2. Dropping onto a disconnected remote pane returns a clear error.
	ctrl.Right.Kind.Set(files.PaneRemote)
	ctrl.Right.MachineID.Set(uuid.Nil)
	f1 := filepath.Join(dropDir, "existing.txt")
	f2 := filepath.Join(dropDir, "fresh.txt")
	if err := os.WriteFile(f1, []byte("hello"), 0o644); err != nil {
		t.Fatalf("write f1: %v", err)
	}
	if err := os.WriteFile(f2, []byte("world"), 0o644); err != nil {
		t.Fatalf("write f2: %v", err)
	}
	if err := ctrl.HandleFileDrop(ctrl.Right, []string{f1}); err == nil {
		t.Fatal("expected error when dropping onto disconnected remote pane")
	}

	// 3. Connect remote pane with an existing file colliding with f1; drop [f1, f2].
	ctrl.Right.MachineID.Set(m1.ID)
	ctrl.Right.CurrentPath.Set("/remote")
	ctrl.Right.Entries.Set([]sftp.FileEntry{
		{Name: "existing.txt", Path: "/remote/existing.txt", Size: 10},
	})

	if err := ctrl.HandleFileDrop(ctrl.Right, []string{f1, f2}); err != nil {
		t.Fatalf("HandleFileDrop(remote): %v", err)
	}
	conflict := ctrl.PendingConflict.Peek()
	if conflict == nil {
		t.Fatal("expected PendingConflict for colliding dropped file")
	}
	if conflict.FileName != "existing.txt" || conflict.Remaining != 1 {
		t.Fatalf("conflict = {FileName:%q, Remaining:%d}, want existing.txt + 1 remaining", conflict.FileName, conflict.Remaining)
	}

	// Dropping again while a conflict modal is open must fail fast without clobbering it.
	if err := ctrl.HandleFileDrop(ctrl.Right, []string{f2}); err == nil {
		t.Fatal("expected error when dropping while another conflict is active")
	}
	if ctrl.PendingConflict.Peek() != conflict {
		t.Fatal("active PendingConflict must not be overwritten")
	}

	// Resolving with Skip skips f1 and enqueues f2 cleanly.
	ctrl.ResolveConflict(sftp.CollisionSkip, false)
	if ctrl.PendingConflict.Peek() != nil {
		t.Fatal("conflict should be cleared after resolving")
	}
	if len(ctrl.QueueJobs.Peek()) != 1 {
		t.Fatalf("expected 1 queued job (fresh.txt) after skipping existing.txt, got %d", len(ctrl.QueueJobs.Peek()))
	}

	// 4. Multi-file colliding batch with applyAll=true resolves remaining items without re-prompting,
	//    and DisconnectMachine clears any active PendingConflict referencing the deleted server.
	ctrl.Right.Entries.Set([]sftp.FileEntry{
		{Name: "existing.txt", Path: "/remote/existing.txt", Size: 10},
		{Name: "fresh.txt", Path: "/remote/fresh.txt", Size: 10},
	})
	if err := ctrl.HandleFileDrop(ctrl.Right, []string{f1, f2}); err != nil {
		t.Fatalf("HandleFileDrop(2 colliding): %v", err)
	}
	if ctrl.PendingConflict.Peek() == nil || ctrl.PendingConflict.Peek().Remaining != 1 {
		t.Fatal("expected PendingConflict with Remaining=1 for 2 colliding files")
	}
	ctrl.ResolveConflict(sftp.CollisionReplace, true)
	if ctrl.PendingConflict.Peek() != nil {
		t.Fatal("applyAll=true must resolve remaining colliding files without re-prompting")
	}

	// Trigger conflict again, then disconnect deleted machine -> PendingConflict must clear.
	if err := ctrl.HandleFileDrop(ctrl.Right, []string{f1}); err != nil {
		t.Fatalf("HandleFileDrop(for delete): %v", err)
	}
	if ctrl.PendingConflict.Peek() == nil {
		t.Fatal("expected PendingConflict before delete")
	}
	ctrl.DisconnectMachine(m1.ID)
	if ctrl.PendingConflict.Peek() != nil {
		t.Fatal("DisconnectMachine must clear PendingConflict referencing the deleted server")
	}
}
