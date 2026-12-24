package sftp

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
)

// Run on both kinds of volumes. A listing-only check would clobber README
// on default macOS volumes. A blanket EqualFold would rename readme on Linux.
func TestCaseAwareTransferPlacement(t *testing.T) {
	a, b := startTestSFTPServer(t, "source"), startTestSFTPServer(t, "destination")
	opener := func(ctx context.Context, m domain.Machine) (*Client, error) {
		server := a
		if m.ID == b.machine.ID {
			server = b
		}
		checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
		sc, err := tssh.Dial(ctx, tssh.DialOptions{Machine: server.machine, Identity: server.identity, HostKeyChecker: checker})
		if err != nil {
			return nil, err
		}
		return NewClientOwnedContext(ctx, sc)
	}
	queue, err := NewTransferQueue(opener, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	for _, direction := range []TransferDirection{DirectionUpload, DirectionDownload, DirectionRelay} {
		for _, policy := range []CollisionPolicy{CollisionKeepBoth, CollisionMerge} {
			t.Run(string(direction)+"/"+string(policy), func(t *testing.T) {
				src, dst := t.TempDir(), t.TempDir()
				req := TransferRequest{Direction: direction, Destination: dst, Collision: policy}
				if direction != DirectionUpload {
					req.From = &a.machine
				}
				if direction != DirectionDownload {
					req.To = &b.machine
				}
				if policy == CollisionMerge {
					req.Sources = []string{filepath.Join(src, "docs")}
					src, dst = filepath.Join(src, "docs"), filepath.Join(dst, "docs")
					for _, dir := range []string{src, dst} {
						if err := os.Mkdir(dir, 0700); err != nil {
							t.Fatal(err)
						}
					}
				} else {
					req.Sources = []string{filepath.Join(src, "readme")}
				}
				for p, data := range map[string]string{filepath.Join(src, "readme"): "new", filepath.Join(dst, "README"): "old", filepath.Join(dst, "ReadMe 2"): "other"} {
					if err := os.WriteFile(p, []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
				}
				want := "readme"
				if _, err := os.Lstat(filepath.Join(dst, want)); err == nil {
					want = "readme 3"
				} else if !os.IsNotExist(err) {
					t.Fatal(err)
				}
				id, err := queue.Enqueue(req)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				job, err := queue.Wait(ctx, id)
				if err != nil || job.State != StateDone {
					t.Fatalf("transfer: %+v, %v", job, err)
				}
				for name, data := range map[string]string{"README": "old", "ReadMe 2": "other", want: "new"} {
					if got, err := os.ReadFile(filepath.Join(dst, name)); err != nil || string(got) != data {
						t.Fatalf("%s = %q %v, want %q", name, got, err, data)
					}
				}
			})
		}
	}
}

func TestRemoteCommitRejectsLateCollision(t *testing.T) {
	server := startTestSFTPServer(t, "destination")
	ssh, client := server.dialSFTP(t)
	defer ssh.Close()
	defer client.Close()
	dst, tmp := filepath.Join(server.rootDir, "item"), filepath.Join(server.rootDir, "staged")
	if err := os.WriteFile(dst, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []CollisionPolicy{CollisionKeepBoth, CollisionMerge, CollisionSkip} {
		if err := commitRemoteFile(client, policy, tmp, dst); !os.IsExist(err) {
			t.Fatalf("%s: %v", policy, err)
		}
		if got, err := os.ReadFile(dst); err != nil || string(got) != "old" {
			t.Fatalf("changed target %q %v", got, err)
		}
	}
	if err := commitRemoteFile(client, CollisionReplace, tmp, dst); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "new" {
		t.Fatalf("replace failed %q %v", got, err)
	}
}
