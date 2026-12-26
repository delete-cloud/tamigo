package files

import (
	"slices"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/sftp"
)

type deleteScopeRemote struct {
	RemoteClient
	removed chan string
	entries []sftp.FileEntry
}

func (r *deleteScopeRemote) Remove(path string) error { r.removed <- path; return nil }
func (r *deleteScopeRemote) ListDir(string) ([]sftp.FileEntry, error) {
	return r.entries, nil
}
func (r *deleteScopeRemote) Close() error { return nil }

func TestCompactContextDeleteSingleRowUnderMultiSelect(t *testing.T) {
	ctrl, tt := compactFiles(t, i18n.LocaleEN, 390, 844)
	pane := ctrl.Right
	r := &deleteScopeRemote{removed: make(chan string, 4), entries: pane.Entries.Peek()}
	pane.mu.Lock()
	pane.remoteID, pane.remoteClient = pane.MachineID.Peek(), r
	pane.mu.Unlock()

	const a = "/srv/www/a.txt"
	b := "/srv/www/" + longFile
	pane.SelectedPaths.Set(map[string]bool{a: true, b: true})
	tt.Frame()

	longPressRow(t, tt, "a.txt")
	mswipeParityChoose(t, tt, "Delete")
	if !tt.HasExactText("Are you sure you want to delete " + a + "?") {
		t.Fatalf("context Delete confirmation should name pressed entry only, got %v", tt.Texts())
	}
	mswipeParityClick(t, tt, "Continue")

	var removed []string
	for {
		select {
		case path := <-r.removed:
			removed = append(removed, path)
			if slices.Contains(removed, b) {
				t.Fatalf("context Delete removed unpressed selected entry %s (removed=%v)", b, removed)
			}
		case <-time.After(400 * time.Millisecond):
			if !slices.Contains(removed, a) {
				t.Fatalf("pressed entry %s was not deleted (removed=%v)", a, removed)
			}
			mswipeParityAssertClean(t, tt)
			return
		}
	}
}
