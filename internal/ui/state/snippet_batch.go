package state

import (
	"context"
	"errors"
	"net"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/google/uuid"
)

// SnippetProgress is a point-in-time view of a single target.
type SnippetProgress struct {
	SnippetRunResult
	Address                            string
	Running, Done, Canceled, Truncated bool
}

// SnippetJob is owned by one batch only. Polling snapshots keeps a noisy
// server from queuing an unbounded number of UI updates.
type SnippetJob struct {
	mu             sync.Mutex
	status         SnippetProgress
	start          time.Time
	stdout, stderr snippetTail
}

// Keep a bounded tail per stream, including when a command never exits.
const snippetTailBytes = 32 << 10

type snippetTail struct {
	mu               sync.Mutex
	buf              []byte
	truncated, dirty bool
	text             string
}

func (w *snippetTail) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	if excess := len(w.buf) + n - snippetTailBytes; excess > 0 {
		w.truncated = true
		if n >= snippetTailBytes {
			p = p[n-snippetTailBytes:]
			w.buf = w.buf[:0]
		} else {
			w.buf = w.buf[excess:]
		}
	}
	w.buf = append(w.buf, p...)
	w.dirty = true
	return n, nil
}

func (w *snippetTail) snapshot() (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dirty {
		w.text = strings.ToValidUTF8(string(w.buf), "�")
		w.dirty = false
	}
	return w.text, w.truncated
}

func (j *SnippetJob) Snapshot() SnippetProgress {
	j.mu.Lock()
	defer j.mu.Unlock()
	p := j.status
	if p.Running {
		p.Duration = time.Since(j.start)
	}
	out, truncatedOut := j.stdout.snapshot()
	errOut, truncatedErr := j.stderr.snapshot()
	p.Stdout, p.Stderr = out, errOut
	p.Truncated = truncatedOut || truncatedErr
	return p
}

var ErrSnippetBatchChanged = errors.New("snippet or selected servers changed")

// StartSnippetBatch checks the entire selection against the preview before
// starting any connections. Keep RunSnippetOnMachines' full-output API separate.
func (s *AppState) StartSnippetBatch(ctx context.Context, id uuid.UUID, code string, machines []domain.Machine) ([]*SnippetJob, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sn, err := s.vault.Snippet(id)
	if err != nil || sn.Code != code || strings.TrimSpace(code) == "" || len(machines) == 0 {
		return nil, ErrSnippetBatchChanged
	}
	seen := make(map[uuid.UUID]bool, len(machines))
	jobs := make([]*SnippetJob, len(machines))
	targets := make([]domain.Machine, len(machines))
	for i, m := range machines {
		current, ok := s.MachineByID(m.ID)
		if !ok || seen[m.ID] || !reflect.DeepEqual(current.SyncContent(), m.SyncContent()) {
			return nil, ErrSnippetBatchChanged
		}
		seen[m.ID] = true
		targets[i] = current
		jobs[i] = &SnippetJob{status: SnippetProgress{
			SnippetRunResult: SnippetRunResult{MachineID: m.ID, MachineName: m.Name, ExitCode: -1},
			Address:          net.JoinHostPort(m.RemoteAddress, m.RemotePort),
		}}
	}
	for i, job := range jobs {
		go job.run(ctx, s, targets[i], code)
	}
	return jobs, nil
}

// Use the verified machine snapshot with foreground TOFU. A fresh lookup by
// ID in DialMachine could silently switch the destination after confirmation.
func (s *AppState) dialSnippetTarget(ctx context.Context, m domain.Machine) (*tssh.Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	client, err := s.dialSnapshot(ctx, m, s.tofu, true)
	s.recordConnection("SSH batch", err)
	return client, err
}

func (j *SnippetJob) run(ctx context.Context, s *AppState, target domain.Machine, code string) {
	j.mu.Lock()
	j.start = time.Now()
	j.status.Running = true
	j.mu.Unlock()

	exit := -1
	client, err := s.dialSnippetTarget(ctx, target)
	if err == nil {
		exit, err = client.RunSnippetStream(ctx, code, &j.stdout, &j.stderr)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.status.Duration = time.Since(j.start)
	j.status.Running, j.status.Done = false, true
	j.status.ExitCode = exit
	if err != nil {
		j.status.Canceled = ctx.Err() != nil
		if !j.status.Canceled {
			j.status.Err = err.Error()
		}
	}
}
