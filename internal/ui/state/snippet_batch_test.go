package state

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/delete-cloud/tamigo/internal/domain"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/google/uuid"
)

func TestSnippetBatchRejectsStaleOrDuplicateSelectionsBeforeDial(t *testing.T) {
	app := newTestAppState(t, nil)
	var dials atomic.Int32
	app.dialFn = func(context.Context, tssh.DialOptions) (*tssh.Client, error) {
		dials.Add(1)
		return nil, errors.New("unexpected dial")
	}
	sn := domain.Snippet{ID: uuid.New(), Name: "preview", Code: "fixture"}
	if err := app.SaveSnippet(sn); err != nil {
		t.Fatal(err)
	}
	m := domain.Machine{ID: uuid.New(), Name: "node", RemoteAddress: "original.invalid", RemotePort: "22"}
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	other := m
	other.ID = uuid.New()
	if err := app.SaveMachine(other); err != nil {
		t.Fatal(err)
	}
	other.RemoteAddress = "stale.invalid"
	for _, tc := range []struct {
		code    string
		targets []domain.Machine
	}{
		{sn.Code, nil},
		{"changed", []domain.Machine{m}},
		{sn.Code, []domain.Machine{m, m}},
		{sn.Code, []domain.Machine{m, other}},
	} {
		if jobs, err := app.StartSnippetBatch(t.Context(), sn.ID, tc.code, tc.targets); !errors.Is(err, ErrSnippetBatchChanged) || jobs != nil {
			t.Fatalf("accepted invalid selection: %v %v", jobs, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := app.StartSnippetBatch(ctx, sn.ID, sn.Code, []domain.Machine{m}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	if dials.Load() != 0 {
		t.Fatal("unexpected dial")
	}
}

func TestSnippetBatchTailBoundedAcrossUTF8Chunks(t *testing.T) {
	var job SnippetJob
	payload := []byte(strings.Repeat("x", snippetTailBytes+10))
	if n, err := job.stdout.Write(payload); err != nil || n != len(payload) {
		t.Fatalf("write %d: %v", n, err)
	}
	runeBytes := []byte("好")
	job.stdout.Write(runeBytes[:1])
	if !utf8.ValidString(job.Snapshot().Stdout) {
		t.Fatal("invalid UTF-8 in partial output")
	}
	job.stdout.Write(runeBytes[1:])
	job.stderr.Write([]byte("other stream"))
	p := job.Snapshot()
	if !p.Truncated || len(p.Stdout) != snippetTailBytes || !strings.HasSuffix(p.Stdout, "好") || p.Stderr != "other stream" {
		t.Fatalf("incorrect stream tail: bytes=%d, truncated=%v", len(p.Stdout), p.Truncated)
	}
}
