package files

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// Explicitly drain UI posts in the desired order, including same-path reopens.
type editorFixture struct {
	RemoteClient
	*Controller
	t                 *testing.T
	posts             chan func()
	text              string
	readErr, writeErr error
	writes            int
}

func newEditorFixture(t *testing.T) *editorFixture {
	f := &editorFixture{t: t, posts: make(chan func(), 16), text: "port: 8080\r\nflag: on\n"}
	f.Controller = NewController(nil, WithLocalRoot(t.TempDir()), WithPostFn(func(fn func()) { f.posts <- fn }))
	t.Cleanup(f.CloseAll)
	f.remoteOpener = func(context.Context, uuid.UUID) (RemoteClient, error) { return f, nil }
	p := f.Right
	p.MachineID.Set(uuid.New())
	p.snapshot.ID = p.MachineID.Peek()
	p.SessionID.Set(uuid.New())
	p.remoteID, p.remoteClient = p.MachineID.Peek(), f
	return f
}

func (f *editorFixture) Close() error                               { return nil }
func (f *editorFixture) ListDir(string) ([]sftp.FileEntry, error)   { return nil, nil }
func (f *editorFixture) ReadTextFile(string, int64) ([]byte, error) { return []byte(f.text), f.readErr }
func (f *editorFixture) WriteTextFile(_ string, data []byte) error {
	f.writes++
	if f.writeErr == nil {
		f.text = string(data)
	}
	return f.writeErr
}

func (f *editorFixture) postNext() func() {
	f.t.Helper()
	select {
	case fn := <-f.posts:
		return fn
	case <-time.After(3 * time.Second):
		f.t.Fatal("missing editor callback")
	}
	return nil
}

func (f *editorFixture) open() {
	f.t.Helper()
	f.OpenRemoteEditor(f.Right, "/config.yaml")
	f.postNext()()
	if !f.Editor.Loaded.Peek() {
		f.t.Fatal(f.Editor.Error.Peek())
	}
}

func TestEditorBlocksUnloadedUnsafeAndUnchangedSaves(t *testing.T) {
	f := newEditorFixture(t)
	e := f.Editor
	for _, text := range []string{"failed", strings.Repeat("x", 3<<20), "a\x00b", "\xff"} {
		f.text = text
		if text == "failed" {
			f.readErr = errors.New("failed")
		} else {
			f.readErr = nil
		}
		f.OpenRemoteEditor(f.Right, "/bad")
		e.Content.Set("typed while loading")
		f.SaveEditor()
		if e.Saving.Peek() {
			t.Fatal("saving during read")
		}
		f.postNext()()
		e.Content.Set("")
		f.SaveEditor()
		e.Content.Set("typed after failure")
		f.RevertEditor()
		f.SaveEditor()
		if e.Loaded.Peek() || e.Saving.Peek() || e.Error.Peek() == "" || f.writes != 0 {
			t.Fatal("unsafe save or lost load error")
		}
	}
	f.text = "ok"
	f.open()
	f.SaveEditor()
	if e.Saving.Peek() {
		t.Fatal("unchanged save")
	}
	for _, text := range []string{"\x00", "\xff", strings.Repeat("界", 1<<20)} {
		e.Content.Set(text)
		f.SaveEditor()
		if e.Saving.Peek() || e.Error.Peek() == "" || f.writes != 0 {
			t.Fatal("unsafe edit")
		}
	}
	e.Content.Set("")
	f.SaveEditor()
	f.SaveEditor()
	f.postNext()()
	f.postNext()()
	if e.dirty() || f.writes != 1 || f.text != "" {
		t.Fatal("intentional clear must save exactly once")
	}
}

func TestEditorLateReadSuccessAndErrorIgnored(t *testing.T) {
	f := newEditorFixture(t)
	e := f.Editor
	f.OpenRemoteEditor(f.Right, "/a")
	first := f.postNext()
	f.CloseEditor()
	f.readErr = errors.New("late")
	f.OpenRemoteEditor(f.Right, "/b")
	second := f.postNext()
	f.text, f.readErr = "latest", nil
	f.OpenRemoteEditor(f.Right, "/a")
	f.postNext()()
	first()
	second()
	if !e.Loaded.Peek() || e.Content.Peek() != "latest" || e.Error.Peek() != "" {
		t.Fatal("superseded callback touched draft")
	}
}

func TestEditorUnavailableAndReplacedClient(t *testing.T) {
	f := newEditorFixture(t)
	e := f.Editor
	f.Right.closeRemote()
	f.remoteOpener = func(context.Context, uuid.UUID) (RemoteClient, error) {
		return nil, errors.New("unavailable")
	}
	f.OpenRemoteEditor(f.Right, "/config.yaml")
	f.postNext()()
	e.Content.Set("unloaded")
	f.SaveEditor()
	if e.Saving.Peek() || e.Loaded.Peek() || e.Error.Peek() == "" {
		t.Fatal("unavailable client allowed save")
	}
	f.remoteOpener = func(context.Context, uuid.UUID) (RemoteClient, error) {
		return f, nil
	}
	f.OpenRemoteEditor(f.Right, "/config.yaml")
	late := f.postNext()
	f.Right.closeRemote()
	late()
	if e.Loaded.Peek() || e.Loading.Peek() || e.Error.Peek() == "" {
		t.Fatal("load accepted an evicted client")
	}
	f.open()
	e.Content.Set("unsaved")
	f.Right.closeRemote()
	f.SaveEditor()
	if e.Saving.Peek() || !e.dirty() || e.Error.Peek() == "" || f.writes != 0 {
		t.Fatal("save reconnected after losing the original client")
	}
}

func TestEditorSavePreflightAndSnapshot(t *testing.T) {
	f := newEditorFixture(t)
	f.open()
	e := f.Editor
	saved := f.text
	e.Content.Set("draft")
	f.text = "changed remotely"
	f.SaveEditor()
	f.postNext()()
	if f.writes != 0 || !e.dirty() || e.Error.Peek() == "" {
		t.Fatal("overwrote remote changes")
	}
	f.text = saved
	f.writeErr = errors.New("write failed")
	f.CloseEditor()
	f.SaveEditor()
	f.postNext()()
	f.postNext()()
	if !e.Open.Peek() || !e.dirty() || e.Saving.Peek() || e.Error.Peek() == "" {
		t.Fatal("save failure lost draft")
	}
	f.writeErr = nil
	f.CloseEditor()
	f.SaveEditor()
	f.postNext()()
	complete := f.postNext()
	f.CloseEditor()
	f.OpenRemoteEditor(f.Right, "/other")
	e.Content.Set("newer")
	complete()
	if !e.Open.Peek() || !e.dirty() || e.OriginalContent.Peek() != "draft" || e.Content.Peek() != "newer" || e.FilePath.Peek() != "/config.yaml" {
		t.Fatal("save acknowledgement clobbered newer edits")
	}
}

func TestEditorRefusesStaleSession(t *testing.T) {
	for _, stage := range []string{"before save", "during preflight", "after write"} {
		t.Run(stage, func(t *testing.T) {
			f := newEditorFixture(t)
			f.open()
			e := f.Editor
			e.Content.Set("new")
			if stage != "before save" {
				f.SaveEditor()
			}
			if stage == "after write" {
				f.postNext()()
			}
			f.Right.SessionID.Set(uuid.New())
			if stage == "before save" {
				f.SaveEditor()
			} else {
				f.postNext()()
			}
			if stage != "after write" && f.writes != 0 {
				t.Fatal("stale write")
			}
			if !e.dirty() || e.Saving.Peek() || e.Error.Peek() == "" {
				t.Fatal("accepted stale save")
			}
			f.DisconnectMachine(f.Right.MachineID.Peek())
			f.postNext()()
			if !e.ConfirmClose.Peek() || e.Content.Peek() != "new" {
				t.Fatal("disconnect lost draft")
			}
		})
	}
}

func TestEditorLanguages(t *testing.T) {
	for file, want := range map[string]string{
		"foo.YAML": "YAML", "Pipfile": "TOML", ".bashrc": "Shell", "Cargo.lock": "TOML",
		"/a/.env": "Shell", "app.tsx": "TypeScript", "a.pl": "Perl", "foo.kt": "Java", "deploy": "Python",
	} {
		got := detectEditorLanguage(file, "#!/usr/bin/env python3\n")
		if got != want || editorLanguage(got) == nil {
			t.Errorf("%s: got %q want %q", file, got, want)
		}
	}
	if detectEditorLanguage("nginx.conf", "text\n#!/bin/sh") != "" || editorLanguage("") != nil {
		t.Fatal("plain text fallback")
	}
	if detectEditorLanguage("run", "#!/bin/sh") != "Shell" {
		t.Fatal("shell shebang")
	}
}

func TestEditorSheetDirtyDismissAndControls(t *testing.T) {
	f := newEditorFixture(t)
	e := f.Editor
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { renderEditorSheet(f.Controller) })
	}, 390, 844)
	defer tt.Close()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %s: %v %v", label, err, tt.Texts())
		}
	}
	f.readErr = errors.New("failed")
	f.OpenRemoteEditor(f.Right, "/config.yaml")
	f.postNext()()
	tt.Frame()
	if _, ok := tt.Find("Save File"); ok {
		t.Fatal("failed load offered save")
	}
	if f.Right.connectedClient() != nil {
		t.Fatal("retained failed transport")
	}
	f.readErr = nil
	click("Try Again")
	f.postNext()()
	tt.Frame()
	click("Wrap lines")
	click("Language")
	if err := tt.ChooseMenuItem("Python"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !e.Wrap.Peek() || e.Language.Peek() != "Python" || e.dirty() {
		t.Fatal("view controls changed draft or ignored")
	}
	if err := tt.Focus("Remote file contents"); err != nil {
		t.Fatal(err)
	}
	tt.Type("x")
	tt.Frame()
	if !e.dirty() || !strings.Contains(e.Content.Peek(), "\r\nflag: on\n") {
		t.Fatalf("bad typed draft: %q", e.Content.Peek())
	}
	draft := e.Content.Peek()
	for _, action := range []func(){
		func() { click("Close Editor") }, func() { tt.Key(0, ui.KeyEscape) }, func() { tt.ClickAt(ui.Point{X: 1, Y: 1}) },
		func() { f.OpenRemoteEditor(f.Right, "/other") },
	} {
		action()
		tt.Frame()
		if !e.Open.Peek() || !e.ConfirmClose.Peek() {
			t.Fatalf("dirty dismissal bypassed confirmation: %v", tt.Texts())
		}
		click("Cancel")
		if e.ConfirmClose.Peek() || !e.Open.Peek() || e.Content.Peek() != draft {
			t.Fatal("cancel lost draft")
		}
	}
	click("Close Editor")
	click("Save")
	tt.Key(0, ui.KeyEscape)
	tt.ClickAt(ui.Point{X: 1, Y: 1})
	if !e.Open.Peek() || !e.Saving.Peek() {
		t.Fatal("dismissed a pending save")
	}
	f.postNext()()
	f.postNext()()
	tt.Frame()
	if e.Open.Peek() || f.text != draft || f.writes != 1 {
		t.Fatal("save and close failed")
	}
	f.postNext()() // directory refresh
	f.open()
	e.Content.Set("discard me")
	tt.Frame()
	f.OpenRemoteEditor(f.Right, "/next.py")
	tt.Frame()
	click("Discard")
	f.postNext()()
	tt.Frame()
	if e.FilePath.Peek() != "/next.py" || e.Language.Peek() != "Python" || e.dirty() || e.Wrap.Peek() {
		t.Fatal("confirmed switch retained previous document state")
	}
	e.Content.Set("discard again")
	tt.Frame()
	click("Close Editor")
	click("Discard")
	if e.Open.Peek() || f.writes != 1 {
		t.Fatal("discard failed")
	}
}

func TestOpenDisplayedFileDuringDirectoryRefresh(t *testing.T) {
	f := newEditorFixture(t)
	p := f.Right
	p.CurrentPath.Set("/")
	p.Entries.Set([]sftp.FileEntry{{Path: "/config.yaml", Name: "config.yaml"}})
	p.Loading.Set(true)
	f.OpenRemoteEditor(p, "/config.yaml")
	if !f.Editor.Open.Peek() {
		t.Fatal("ignored click during directory refresh")
	}
	f.postNext()()
	if !f.Editor.Loaded.Peek() || f.Editor.Content.Peek() != f.text {
		t.Fatal("missing text")
	}
}
