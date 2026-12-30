package files

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestFileQuickLook(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "sample.txt", "local preview")
	_, tt := newFileTester(t, root)
	tt.ClickAt(pointFor(t, tt, "sample.txt"))
	tt.KeyPress(0, ui.KeySpace)
	tt.Advance(300 * time.Millisecond)
	if !tt.HasExactText(filepath.Join(root, "sample.txt")) || !waitUntil(tt, func() bool { return tt.HasExactText("local preview") }) {
		t.Fatalf("expected metadata: %v", tt.Texts())
	}
	tt.KeyPress(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	if tt.HasExactText(filepath.Join(root, "sample.txt")) {
		t.Fatal("still open")
	}
}
func TestSpringLoadFolder(t *testing.T) {
	root, peer := t.TempDir(), t.TempDir()
	writeFixture(t, root, "sample.txt", "test")
	target := filepath.Join(peer, "nested")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	c, tt := newFileTester(t, root)
	c.SetPaneLocal(c.Right, peer)
	tt.Frame()
	from, to := pointFor(t, tt, "sample.txt"), pointFor(t, tt, "nested")
	tt.Press(from, 0)
	tt.MoveTo(ui.Point{X: from.X + 20, Y: from.Y})
	tt.MoveTo(to)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	if c.Right.CurrentPath.Peek() != peer {
		t.Fatal("opened early")
	}
	tt.Advance(450 * time.Millisecond)
	if c.Right.CurrentPath.Peek() != target {
		t.Fatalf("did not enter: %v", tt.Texts())
	}
	tt.CancelPress()
}

func TestRemotePreviewLimits(t *testing.T) {
	f := newEditorFixture(t)
	e := sftp.FileEntry{Path: "/config", Name: "config", Size: int64(len(f.text))}
	if got := readPreview(e, true, f); got != f.text {
		t.Fatal(got)
	}
	e.IsSymlink = true
	if readPreview(e, true, f) != "" {
		t.Fatal("link preview")
	}
	e.IsSymlink = false
	e.Size = previewLimit + 1
	if readPreview(e, true, f) != "" {
		t.Fatal("oversized preview")
	}
	e.Size = 4
	f.text = "a\x00bc"
	if readPreview(e, true, f) != "" {
		t.Fatal("binary preview")
	}
	if f.writes != 0 {
		t.Fatal("wrote to file")
	}
}

// Replacing the folder listing puts a new child under the same pointer.
// A stationary drop belongs to the directory the user actually hovered.
func TestSpringLoadDropTarget(t *testing.T) {
	for _, source := range []string{"pane", "external"} {
		for _, action := range []string{"hold", "immediate", "move", "cancel", "restart", "leave"} {
			if source == "pane" && (action == "restart" || action == "leave") {
				continue
			}
			t.Run(source+"/"+action, func(t *testing.T) {
				root, peer := t.TempDir(), t.TempDir()
				src := writeFixture(t, root, "src.txt", "sample")
				one := filepath.Join(peer, "one")
				two := filepath.Join(one, "two")
				if err := os.MkdirAll(two, 0700); err != nil {
					t.Fatal(err)
				}
				c, tt := newFileTester(t, root)
				c.SetPaneLocal(c.Right, peer)
				tt.Frame()
				pos := pointFor(t, tt, "one")
				move := func() {
					if source == "external" {
						tt.DragFiles(pos)
					} else {
						tt.MoveTo(pos)
					}
					tt.Frame()
				}
				if source == "pane" {
					from := pointFor(t, tt, "src.txt")
					tt.Press(from, 0)
					tt.MoveTo(ui.Point{X: from.X + 20, Y: from.Y})
				}
				move()
				if action == "cancel" {
					if source == "external" {
						tt.DragFilesOut()
					} else {
						tt.CancelPress()
					}
					tt.Advance(time.Second)
					if c.Right.CurrentPath.Peek() != peer || len(c.QueueJobs.Peek()) != 0 {
						t.Fatal("cancel opened a folder or queued a transfer")
					}
					return
				}
				tt.Advance(800 * time.Millisecond)
				tt.Frame()
				if c.Right.CurrentPath.Peek() != one {
					t.Fatal("first directory not opened")
				}
				want := one
				if action == "restart" || action == "leave" {
					if action == "restart" {
						tt.DragFilesOut()
					} else {
						tt.DragFiles(ui.Point{X: 850, Y: 510})
					}
					tt.Advance(time.Second)
					if next := pointFor(t, tt, "two"); next != pos {
						t.Fatalf("child moved: %v vs %v", next, pos)
					}
					move()
					want = two
				}
				if action == "move" {
					pos.X += 15
					move()
					want = two
				}
				if action == "hold" || action == "move" {
					tt.Advance(time.Second)
					tt.Frame()
				}
				if source == "external" {
					tt.DropFiles(pos, src)
				} else {
					tt.Release(pos)
				}
				if !waitUntil(tt, func() bool { return len(c.QueueJobs.Peek()) == 1 && c.QueueJobs.Peek()[0].State == sftp.StateDone }) {
					t.Fatalf("transfer did not finish: %v", c.QueueJobs.Peek())
				}
				if b, err := os.ReadFile(filepath.Join(want, "src.txt")); err != nil || string(b) != "sample" {
					t.Fatalf("wrong drop destination, wanted %s: %v", want, err)
				}
			})
		}
	}
}

type blockedPreview struct {
	*editorFixture
	started, release chan struct{}
}

func (b *blockedPreview) ReadTextFile(path string, limit int64) ([]byte, error) {
	close(b.started)
	<-b.release
	return b.editorFixture.ReadTextFile(path, limit)
}

func TestRemotePreviewLifetime(t *testing.T) {
	for _, reason := range []string{"selected", "round trip", "retarget", "lock", "disconnect", "visible"} {
		t.Run(reason, func(t *testing.T) {
			c, tt := newFileTester(t, t.TempDir())
			m := domain.Machine{ID: uuid.New(), Name: "fixture", RemoteAddress: "one.example", RemotePort: "22"}
			if err := c.app.SaveMachine(m); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			p := c.Right
			p.snapshot, _ = c.app.MachineByID(m.ID)
			p.MachineID.Set(m.ID)
			p.SessionID.Set(uuid.New())
			p.CurrentPath.Set("/")
			b := &blockedPreview{newEditorFixture(t), make(chan struct{}), make(chan struct{})}
			b.text = "only for first"
			p.remoteID, p.remoteClient = m.ID, b
			first := sftp.FileEntry{Name: "first", Path: "/first", Size: int64(len(b.text))}
			next := sftp.FileEntry{Name: "next", Path: "/next"}
			p.Entries.Set([]sftp.FileEntry{first, next})
			tt.Frame()
			tt.ClickAt(pointFor(t, tt, first.Name))
			tt.KeyPress(0, ui.KeySpace)
			tt.Advance(260 * time.Millisecond)
			select {
			case <-b.started:
			case <-time.After(2 * time.Second):
				close(b.release)
				t.Fatal("read did not start")
			}
			switch reason {
			case "selected":
				c.selectEntry(p, next, 0)
			case "round trip":
				p.CurrentPath.Set("/sub")
				tt.Frame()
				p.CurrentPath.Set("/")
			case "retarget":
				m.RemoteAddress = "two.example"
				if err := c.app.SaveMachine(m); err != nil {
					close(b.release)
					t.Fatal(err)
				}
			case "lock":
				c.app.SetLocked(true)
			case "disconnect":
				c.DisconnectMachine(m.ID)
			}
			tt.Frame()
			close(b.release)
			if reason == "visible" {
				if !waitUntil(tt, func() bool { return tt.HasExactText(b.text) }) {
					t.Fatal("valid preview missing")
				}
				c.selectEntry(p, next, 0)
			}
			tt.Advance(400 * time.Millisecond)
			if tt.HasExactText(b.text) || tt.HasExactText(first.Path) {
				t.Fatal("invalidated preview is still visible")
			}
		})
	}
}

// Scrolling changes the folder below an external drag without generating
// another pointer move. Both the drop and the hover timer follow that row.
func TestFileDropAfterScroll(t *testing.T) {
	for _, mode := range []string{"wheel", "momentum", "hold"} {
		t.Run(mode, func(t *testing.T) {
			root, peer := t.TempDir(), t.TempDir()
			src := writeFixture(t, root, "input.txt", "payload")
			for i := 0; i < 32; i++ {
				if err := os.Mkdir(filepath.Join(peer, fmt.Sprintf("row-%02d", i)), 0700); err != nil {
					t.Fatal(err)
				}
			}
			c, tt := newFileTester(t, root)
			c.SetPaneLocal(c.Right, peer)
			tt.Frame()
			pos := pointFor(t, tt, "row-01")
			dy := pointFor(t, tt, "row-05").Y - pos.Y
			tt.DragFiles(pos)
			tt.Advance(550 * time.Millisecond)
			if mode == "momentum" {
				tt.SendScroll(pos, ui.ScrollEvent{DY: dy, Precise: true, Momentum: true})
			} else {
				tt.Scroll(pos, 0, dy)
			}
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			if c.Right.CurrentPath.Peek() != peer || pointFor(t, tt, "row-05").Y != pos.Y {
				t.Fatal("scroll did not retarget hover or previous timer fired")
			}
			dest := filepath.Join(peer, "row-05")
			if mode == "hold" {
				tt.Advance(550 * time.Millisecond)
				if c.Right.CurrentPath.Peek() != dest {
					t.Fatal("hover opened the wrong directory")
				}
			}
			tt.DropFiles(pos, src)
			if !waitUntil(tt, func() bool { return len(c.QueueJobs.Peek()) == 1 && c.QueueJobs.Peek()[0].State == sftp.StateDone }) {
				t.Fatal("transfer did not finish")
			}
			if data, err := os.ReadFile(filepath.Join(dest, "input.txt")); err != nil || string(data) != "payload" {
				t.Fatal("wrong drop destination", err)
			}
		})
	}
}
