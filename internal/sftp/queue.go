package sftp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/delete-cloud/tamigo/internal/domain"
)

// DefaultConcurrentTransfers matches Tamio's TransferQueue.concurrent = 2.
const DefaultConcurrentTransfers = 2

const maxTransferDepth = 64

// TransferDirection identifies local copies, uploads, downloads, or relays between servers.
type TransferDirection string

const (
	DirectionLocal    TransferDirection = "local copy"
	DirectionUpload   TransferDirection = "upload"
	DirectionDownload TransferDirection = "download"
	DirectionRelay    TransferDirection = "relay"
)

// TransferState describes a transfer job's lifecycle state.
type TransferState string

const (
	StateQueued    TransferState = "queued"
	StateRunning   TransferState = "running"
	StateDone      TransferState = "done"
	StateFailed    TransferState = "failed"
	StateCancelled TransferState = "cancelled"
)

// TransferRequest defines a new transfer job submitted to TransferQueue.
type TransferRequest struct {
	Direction   TransferDirection
	Sources     []string
	From        *domain.Machine // Required for download and relay.
	To          *domain.Machine // Required for upload and relay.
	Destination string
	TrashLocal  func(context.Context, string, os.FileInfo) error // Required to replace an existing item during a local copy.
	Collision   CollisionPolicy                                  // Defaults to CollisionReplace if empty.
}

// Validate checks required TransferRequest invariants fail-fast.
func (r TransferRequest) Validate() error {
	if len(r.Sources) == 0 {
		return fmt.Errorf("sftp: transfer request requires at least one source path")
	}
	for _, s := range r.Sources {
		if strings.TrimSpace(s) == "" {
			return fmt.Errorf("sftp: transfer request contains empty source path")
		}
	}
	if strings.TrimSpace(r.Destination) == "" {
		return fmt.Errorf("sftp: transfer request requires destination path")
	}
	col := r.Collision
	if col == "" {
		col = CollisionReplace
	}
	if err := col.Validate(); err != nil {
		return err
	}
	switch r.Direction {
	case DirectionLocal:
		if len(r.Sources) != 1 {
			return fmt.Errorf("sftp: local copy requires one source per job")
		}
	case DirectionUpload:
		if r.To == nil {
			return fmt.Errorf("sftp: upload transfer requires destination machine")
		}
	case DirectionDownload:
		if r.From == nil {
			return fmt.Errorf("sftp: download transfer requires source machine")
		}
	case DirectionRelay:
		if r.From == nil || r.To == nil {
			return fmt.Errorf("sftp: relay transfer requires both source and destination machines")
		}
	default:
		return fmt.Errorf("sftp: invalid transfer direction %q", r.Direction)
	}
	return nil
}

// TransferProgress is an immutable snapshot of a job's progress and status.
type TransferProgress struct {
	JobID          uuid.UUID         `json:"jobId"`
	Direction      TransferDirection `json:"direction"`
	State          TransferState     `json:"state"`
	CurrentFile    string            `json:"currentFile"`
	DoneBytes      int64             `json:"doneBytes"`
	TotalBytes     int64             `json:"totalBytes"`
	BytesPerSecond float64           `json:"bytesPerSecond"`
	ETASeconds     float64           `json:"etaSeconds"`
	FinishedFiles  int               `json:"finishedFiles"`
	TotalFiles     int               `json:"totalFiles"`
	Error          string            `json:"error,omitempty"`
}

// Fraction returns job completion in [0, 1].
func (p TransferProgress) Fraction() float64 {
	if p.TotalBytes > 0 {
		f := float64(p.DoneBytes) / float64(p.TotalBytes)
		if f > 1 {
			return 1
		}
		if f < 0 {
			return 0
		}
		return f
	}
	if p.State == StateDone {
		return 1
	}
	return 0
}

// ClientOpener opens an isolated SFTP client for a transfer job.
type ClientOpener func(ctx context.Context, machine domain.Machine) (*Client, error)

type transferJob struct {
	id       uuid.UUID
	req      TransferRequest
	progress TransferProgress
	cancel   context.CancelFunc
	doneCh   chan struct{}
}

// TransferQueue schedules SFTP upload, download, and remote-to-remote stream
// relay jobs with bounded concurrency (default 2).
type TransferQueue struct {
	opener        ClientOpener
	maxConcurrent int

	mu       sync.Mutex
	jobs     []*transferJob
	byID     map[uuid.UUID]*transferJob
	running  int
	closed   bool
	onUpdate func(TransferProgress)
	onFinish func(TransferProgress)

	wg sync.WaitGroup
}

// NewTransferQueue constructs a TransferQueue with up to maxConcurrent workers
// (defaults to DefaultConcurrentTransfers = 2 when <= 0).
func NewTransferQueue(opener ClientOpener, maxConcurrent int) (*TransferQueue, error) {
	if opener == nil {
		return nil, fmt.Errorf("sftp: client opener must not be nil")
	}
	if maxConcurrent <= 0 {
		maxConcurrent = DefaultConcurrentTransfers
	}
	return &TransferQueue{
		opener:        opener,
		maxConcurrent: maxConcurrent,
		byID:          make(map[uuid.UUID]*transferJob),
	}, nil
}

// SetOnUpdate registers a callback invoked when job progress or state changes.
func (q *TransferQueue) SetOnUpdate(fn func(TransferProgress)) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.onUpdate = fn
}

// SetOnFinish registers a callback invoked once when a job reaches a terminal state.
func (q *TransferQueue) SetOnFinish(fn func(TransferProgress)) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.onFinish = fn
}

// Enqueue validates req, adds a new job to the queue, and starts it immediately
// if a worker slot is available.
func (q *TransferQueue) Enqueue(req TransferRequest) (uuid.UUID, error) {
	if err := req.Validate(); err != nil {
		return uuid.Nil, err
	}
	if req.Collision == "" {
		req.Collision = CollisionReplace
	}
	// Copy sources slice so caller mutations cannot affect queued jobs.
	sourcesCopy := make([]string, len(req.Sources))
	copy(sourcesCopy, req.Sources)
	req.Sources = sourcesCopy

	id := uuid.New()
	job := &transferJob{
		id:  id,
		req: req,
		progress: TransferProgress{
			JobID:     id,
			Direction: req.Direction,
			State:     StateQueued,
		},
		doneCh: make(chan struct{}),
	}

	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return uuid.Nil, fmt.Errorf("sftp: transfer queue is closed")
	}
	q.jobs = append(q.jobs, job)
	q.byID[id] = job
	q.pumpLocked()
	q.mu.Unlock()

	return id, nil
}

// Cancel cancels a queued or running transfer job.
func (q *TransferQueue) Cancel(jobID uuid.UUID) error {
	q.mu.Lock()
	job, ok := q.byID[jobID]
	if !ok {
		q.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrJobNotFound, jobID)
	}

	var finishCb func(TransferProgress)
	var updateCb func(TransferProgress)
	var snap TransferProgress
	switch job.progress.State {
	case StateQueued:
		job.progress.State = StateCancelled
		job.progress.BytesPerSecond = 0
		job.progress.ETASeconds = 0
		snap = job.progress
		finishCb = q.onFinish
		updateCb = q.onUpdate
		close(job.doneCh)
		q.pumpLocked()
	case StateRunning:
		if job.cancel != nil {
			job.cancel()
		}
	default:
		// Already terminal.
	}
	q.mu.Unlock()

	if updateCb != nil {
		updateCb(snap)
	}
	if finishCb != nil {
		finishCb(snap)
	}
	return nil
}

// Retry re-queues a failed or cancelled job with its original parameters and
// removes the old failed/cancelled entry (matching Tamio's TransferQueue.retry).
func (q *TransferQueue) Retry(jobID uuid.UUID) (uuid.UUID, error) {
	q.mu.Lock()
	job, ok := q.byID[jobID]
	if !ok {
		q.mu.Unlock()
		return uuid.Nil, fmt.Errorf("%w: %s", ErrJobNotFound, jobID)
	}
	if job.progress.State != StateFailed && job.progress.State != StateCancelled {
		state := job.progress.State
		q.mu.Unlock()
		return uuid.Nil, fmt.Errorf("sftp: cannot retry job %s in state %s", jobID, state)
	}
	req := job.req
	delete(q.byID, jobID)
	for i, j := range q.jobs {
		if j.id == jobID {
			q.jobs = append(q.jobs[:i], q.jobs[i+1:]...)
			break
		}
	}
	q.mu.Unlock()

	return q.Enqueue(req)
}

// ClearFinished removes all done and cancelled jobs from the queue list.
func (q *TransferQueue) ClearFinished() {
	q.mu.Lock()
	defer q.mu.Unlock()
	kept := q.jobs[:0]
	for _, job := range q.jobs {
		if job.progress.State == StateDone || job.progress.State == StateCancelled {
			delete(q.byID, job.id)
			continue
		}
		kept = append(kept, job)
	}
	q.jobs = kept
}

// Snapshot returns a copy of all tracked jobs' progress in enqueue order.
func (q *TransferQueue) Snapshot() []TransferProgress {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]TransferProgress, len(q.jobs))
	for i, j := range q.jobs {
		out[i] = j.progress
	}
	return out
}

// Job returns the current progress snapshot for jobID.
func (q *TransferQueue) Job(jobID uuid.UUID) (TransferProgress, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	j, ok := q.byID[jobID]
	if !ok {
		return TransferProgress{}, false
	}
	return j.progress, true
}

// OverallFraction returns aggregate completion [0, 1] across active (queued/running) jobs.
func (q *TransferQueue) OverallFraction() float64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	var done, total int64
	for _, j := range q.jobs {
		if j.progress.State == StateQueued || j.progress.State == StateRunning {
			done += j.progress.DoneBytes
			total += j.progress.TotalBytes
		}
	}
	if total <= 0 {
		return 0
	}
	f := float64(done) / float64(total)
	if f > 1 {
		return 1
	}
	return f
}

// Wait blocks until jobID reaches a terminal state or ctx expires.
func (q *TransferQueue) Wait(ctx context.Context, jobID uuid.UUID) (TransferProgress, error) {
	q.mu.Lock()
	job, ok := q.byID[jobID]
	if !ok {
		q.mu.Unlock()
		return TransferProgress{}, fmt.Errorf("%w: %s", ErrJobNotFound, jobID)
	}
	doneCh := job.doneCh
	q.mu.Unlock()

	select {
	case <-doneCh:
		q.mu.Lock()
		snap := job.progress
		q.mu.Unlock()
		return snap, nil
	case <-ctx.Done():
		return TransferProgress{}, ctx.Err()
	}
}

// Close cancels all queued and active jobs and waits for all workers to terminate.
func (q *TransferQueue) Close() {
	q.mu.Lock()
	q.closed = true
	for _, job := range q.jobs {
		switch job.progress.State {
		case StateQueued:
			job.progress.State = StateCancelled
			close(job.doneCh)
		case StateRunning:
			if job.cancel != nil {
				job.cancel()
			}
		}
	}
	q.mu.Unlock()
	q.wg.Wait()
}

// Keep Both and directory merges can generate new names in the destination.
// Order those jobs so they see earlier placements. Explicitly named,
// disjoint replacements can still transfer concurrently.
func placementConflict(a, b TransferRequest) bool {
	if a.To == nil || b.To == nil {
		if a.To != nil || b.To != nil || !strings.EqualFold(filepath.Clean(a.Destination), filepath.Clean(b.Destination)) {
			return false
		}
	} else if !sameMachine(*a.To, *b.To) || !strings.EqualFold(path.Clean(a.Destination), path.Clean(b.Destination)) {
		return false
	}
	if a.Collision == CollisionKeepBoth || a.Collision == CollisionMerge || b.Collision == CollisionKeepBoth || b.Collision == CollisionMerge {
		return true
	}
	for _, x := range a.Sources {
		for _, y := range b.Sources {
			if strings.EqualFold(filepath.Base(x), filepath.Base(y)) {
				return true
			}
		}
	}
	return false
}

func (q *TransferQueue) pumpLocked() {
	if q.closed {
		return
	}
	if q.running >= q.maxConcurrent {
		return
	}
	var active []*transferJob
	for _, job := range q.jobs {
		if job.progress.State == StateRunning {
			active = append(active, job)
		}
	}
next:
	for _, job := range q.jobs {
		if q.running >= q.maxConcurrent {
			return
		}
		if job.progress.State != StateQueued {
			continue
		}
		for _, other := range active {
			if placementConflict(other.req, job.req) {
				continue next
			}
		}
		active = append(active, job)
		ctx, cancel := context.WithCancel(context.Background())
		job.cancel = cancel
		job.progress.State = StateRunning
		q.running++
		q.wg.Add(1)
		go q.runJob(ctx, cancel, job)
	}
}

func (q *TransferQueue) emitUpdate(job *transferJob, mutate func(*TransferProgress)) {
	q.mu.Lock()
	mutate(&job.progress)
	snap := job.progress
	cb := q.onUpdate
	q.mu.Unlock()
	if cb != nil {
		cb(snap)
	}
}

func (q *TransferQueue) runJob(ctx context.Context, cancel context.CancelFunc, job *transferJob) {
	defer q.wg.Done()
	defer cancel()

	tracker := newProgressTracker(func(curFile string, doneBytes, totalBytes int64, bps, eta float64, finishedFiles, totalFiles int) {
		q.emitUpdate(job, func(p *TransferProgress) {
			p.CurrentFile = curFile
			p.DoneBytes = doneBytes
			p.TotalBytes = totalBytes
			p.BytesPerSecond = bps
			p.ETASeconds = eta
			p.FinishedFiles = finishedFiles
			p.TotalFiles = totalFiles
		})
	})

	var err error
	switch job.req.Direction {
	case DirectionLocal:
		err = execLocalCopy(ctx, job.req, tracker)
	case DirectionUpload:
		err = q.execUpload(ctx, job.req, tracker)
	case DirectionDownload:
		err = q.execDownload(ctx, job.req, tracker)
	case DirectionRelay:
		err = q.execRelay(ctx, job.req, tracker)
	default:
		err = fmt.Errorf("sftp: unsupported direction %q", job.req.Direction)
	}

	q.mu.Lock()
	q.running--
	job.progress.BytesPerSecond = 0
	job.progress.ETASeconds = 0
	if errors.Is(err, context.Canceled) || errors.Is(err, ErrTransferCancelled) || ctx.Err() != nil {
		job.progress.State = StateCancelled
		job.progress.Error = ""
	} else if err != nil {
		job.progress.State = StateFailed
		job.progress.Error = err.Error()
	} else {
		job.progress.State = StateDone
		if job.progress.TotalBytes > 0 {
			job.progress.DoneBytes = job.progress.TotalBytes
		}
		job.progress.Error = ""
	}
	snap := job.progress
	updateCb := q.onUpdate
	finishCb := q.onFinish
	close(job.doneCh)
	q.pumpLocked()
	q.mu.Unlock()

	if updateCb != nil {
		updateCb(snap)
	}
	if finishCb != nil {
		finishCb(snap)
	}
}

type progressTracker struct {
	mu            sync.Mutex
	startTime     time.Time
	lastEmit      time.Time
	currentFile   string
	doneBytes     int64
	totalBytes    int64
	finishedFiles int
	totalFiles    int
	onReport      func(curFile string, doneBytes, totalBytes int64, bps, eta float64, finishedFiles, totalFiles int)
}

func newProgressTracker(onReport func(string, int64, int64, float64, float64, int, int)) *progressTracker {
	now := time.Now()
	return &progressTracker{
		startTime: now,
		onReport:  onReport,
	}
}

func (t *progressTracker) setTotals(totalBytes int64, totalFiles int) {
	t.mu.Lock()
	t.totalBytes = totalBytes
	t.totalFiles = totalFiles
	t.emitLocked(true)
	t.mu.Unlock()
}

func (t *progressTracker) startFile(name string) {
	t.mu.Lock()
	t.currentFile = name
	t.emitLocked(true)
	t.mu.Unlock()
}

func (t *progressTracker) addBytes(n int64) {
	t.mu.Lock()
	t.doneBytes += n
	t.emitLocked(false)
	t.mu.Unlock()
}

func (t *progressTracker) finishFile() {
	t.mu.Lock()
	t.finishedFiles++
	t.emitLocked(true)
	t.mu.Unlock()
}

func (t *progressTracker) emitLocked(force bool) {
	now := time.Now()
	if !force && now.Sub(t.lastEmit) < 50*time.Millisecond {
		return
	}
	t.lastEmit = now
	elapsed := now.Sub(t.startTime).Seconds()
	var bps, eta float64
	if elapsed > 0 && t.doneBytes > 0 {
		bps = float64(t.doneBytes) / elapsed
		if t.totalBytes > t.doneBytes && bps > 0 {
			eta = float64(t.totalBytes-t.doneBytes) / bps
		}
	}
	t.onReport(t.currentFile, t.doneBytes, t.totalBytes, bps, eta, t.finishedFiles, t.totalFiles)
}

func copyWithProgress(ctx context.Context, dst io.Writer, src io.Reader, tracker *progressTracker) error {
	buf := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return ErrTransferCancelled
		}
		nr, rerr := src.Read(buf)
		if nr > 0 {
			nw, werr := dst.Write(buf[:nr])
			if nw > 0 {
				tracker.addBytes(int64(nw))
			}
			if werr != nil {
				return werr
			}
			if nw != nr {
				return io.ErrShortWrite
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return nil
			}
			return rerr
		}
	}
}

func (q *TransferQueue) execUpload(ctx context.Context, req TransferRequest, tracker *progressTracker) error {
	dstClient, err := q.opener(ctx, *req.To)
	if err != nil {
		return fmt.Errorf("sftp: open upload destination: %w", err)
	}
	defer dstClient.Close()
	stopWatch := closeOnCancel(ctx, dstClient)
	defer stopWatch()

	// Ensure destination folder exists and list existing names for collision handling.
	if err := dstClient.Mkdir(req.Destination); err != nil {
		return err
	}
	existing, err := remoteNameMap(dstClient, req.Destination)
	if err != nil {
		return err
	}

	// Pre-scan local sources to calculate total bytes & file count.
	var totalBytes int64
	var totalFiles int
	for _, src := range req.Sources {
		b, f, err := measureLocalPath(ctx, src)
		if err != nil {
			return err
		}
		totalBytes += b
		totalFiles += f
	}
	tracker.setTotals(totalBytes, totalFiles)

	for _, src := range req.Sources {
		if err := ctx.Err(); err != nil {
			return ErrTransferCancelled
		}
		info, err := os.Lstat(src)
		if err != nil {
			return fmt.Errorf("sftp: stat local %q: %w", src, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		baseName := filepath.Base(src)
		if err := ValidateEntryName(baseName); err != nil {
			return err
		}
		name, needsClear, skip, err := resolveDestination(dstClient, req.Destination, baseName, info.IsDir(), existing, req.Collision)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		if err := ValidateEntryName(name); err != nil {
			return err
		}
		target := path.Join(req.Destination, name)
		if needsClear {
			if err := dstClient.Remove(target); err != nil {
				return fmt.Errorf("sftp: clear %q before replace: %w", target, err)
			}
		}
		if info.IsDir() {
			if err := uploadDir(ctx, dstClient, src, target, req.Collision, tracker, 1); err != nil {
				return err
			}
		} else {
			if err := uploadFile(ctx, req.Collision, dstClient, src, target, tracker); err != nil {
				return err
			}
		}
	}
	return nil
}

func uploadDir(ctx context.Context, dstClient *Client, localDir, remoteDir string, policy CollisionPolicy, tracker *progressTracker, depth int) error {
	if err := ctx.Err(); err != nil {
		return ErrTransferCancelled
	}
	if depth > maxTransferDepth {
		return fmt.Errorf("%w: directory depth exceeds limit (%d) at %q", ErrInvalidPath, maxTransferDepth, localDir)
	}
	if err := dstClient.Mkdir(remoteDir); err != nil {
		return err
	}
	existing, err := remoteNameMap(dstClient, remoteDir)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(localDir)
	if err != nil {
		return fmt.Errorf("sftp: read local dir %q: %w", localDir, err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return ErrTransferCancelled
		}
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		if err := ValidateEntryName(entry.Name()); err != nil {
			return err
		}
		srcChild := filepath.Join(localDir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("sftp: stat local %q: %w", srcChild, err)
		}
		name, needsClear, skip, err := resolveDestination(dstClient, remoteDir, entry.Name(), info.IsDir(), existing, policy)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		if err := ValidateEntryName(name); err != nil {
			return err
		}
		dstChild := path.Join(remoteDir, name)
		if needsClear {
			if err := dstClient.Remove(dstChild); err != nil {
				return err
			}
		}
		if info.IsDir() {
			if err := uploadDir(ctx, dstClient, srcChild, dstChild, policy, tracker, depth+1); err != nil {
				return err
			}
		} else {
			if err := uploadFile(ctx, policy, dstClient, srcChild, dstChild, tracker); err != nil {
				return err
			}
		}
	}
	return nil
}

func uploadFile(ctx context.Context, policy CollisionPolicy, dstClient *Client, localPath, remotePath string, tracker *progressTracker) error {
	tracker.startFile(path.Base(remotePath))
	src, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("sftp: open local %q: %w", localPath, err)
	}
	defer src.Close()

	tmpPath := remoteTempSibling(remotePath)
	dst, err := dstClient.raw.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("sftp: create remote temp %q: %w", tmpPath, err)
	}
	if err := copyWithProgress(ctx, dst, src, tracker); err != nil {
		_ = dst.Close()
		_ = dstClient.raw.Remove(tmpPath)
		return err
	}
	if err := dst.Close(); err != nil {
		_ = dstClient.raw.Remove(tmpPath)
		return fmt.Errorf("sftp: close remote temp %q: %w", tmpPath, err)
	}
	if err := commitRemoteFile(dstClient, policy, tmpPath, remotePath); err != nil {
		_ = dstClient.raw.Remove(tmpPath)
		return fmt.Errorf("sftp: commit remote %q: %w", remotePath, err)
	}
	tracker.finishFile()
	return nil
}

func (q *TransferQueue) execDownload(ctx context.Context, req TransferRequest, tracker *progressTracker) error {
	srcClient, err := q.opener(ctx, *req.From)
	if err != nil {
		return fmt.Errorf("sftp: open download source: %w", err)
	}
	defer srcClient.Close()
	stopWatch := closeOnCancel(ctx, srcClient)
	defer stopWatch()

	if err := os.MkdirAll(req.Destination, 0o755); err != nil {
		return fmt.Errorf("sftp: mkdir local %q: %w", req.Destination, err)
	}
	existing, err := localNameMap(req.Destination)
	if err != nil {
		return err
	}

	var totalBytes int64
	var totalFiles int
	for _, src := range req.Sources {
		b, f, err := measureRemotePath(ctx, srcClient, src, 0)
		if err != nil {
			return err
		}
		totalBytes += b
		totalFiles += f
	}
	tracker.setTotals(totalBytes, totalFiles)

	for _, src := range req.Sources {
		if err := ctx.Err(); err != nil {
			return ErrTransferCancelled
		}
		cleanedSrc := path.Clean(src)
		baseName := path.Base(cleanedSrc)
		if err := ValidateEntryName(baseName); err != nil {
			return err
		}
		info, err := srcClient.raw.Lstat(src)
		if err != nil {
			return fmt.Errorf("sftp: stat remote %q: %w", src, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		name, needsClear, skip, err := resolveDestination(nil, req.Destination, baseName, info.IsDir(), existing, req.Collision)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		if err := ValidateEntryName(name); err != nil {
			return err
		}
		target := filepath.Join(req.Destination, name)
		if err := EnsureContainedLocalPath(req.Destination, target); err != nil {
			return err
		}
		if err := rejectLocalSymlink(target); err != nil {
			return err
		}
		if needsClear {
			if err := os.RemoveAll(target); err != nil {
				return fmt.Errorf("sftp: clear local %q before replace: %w", target, err)
			}
		}
		if info.IsDir() {
			if err := downloadDir(ctx, srcClient, src, target, req.Collision, tracker, 1); err != nil {
				return err
			}
		} else {
			if err := downloadFile(ctx, req.Collision, srcClient, src, target, tracker); err != nil {
				return err
			}
		}
	}
	return nil
}

func downloadDir(ctx context.Context, srcClient *Client, remoteDir, localDir string, policy CollisionPolicy, tracker *progressTracker, depth int) error {
	if err := ctx.Err(); err != nil {
		return ErrTransferCancelled
	}
	if depth > maxTransferDepth {
		return fmt.Errorf("%w: directory depth exceeds limit (%d) at %q", ErrInvalidPath, maxTransferDepth, remoteDir)
	}
	if err := rejectLocalSymlink(localDir); err != nil {
		return err
	}
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		return fmt.Errorf("sftp: mkdir local %q: %w", localDir, err)
	}
	existing, err := localNameMap(localDir)
	if err != nil {
		return err
	}
	entries, err := srcClient.raw.ReadDir(remoteDir)
	if err != nil {
		return fmt.Errorf("sftp: list remote %q: %w", remoteDir, err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return ErrTransferCancelled
		}
		if entry.Name() == "." || entry.Name() == ".." {
			continue
		}
		if err := ValidateEntryName(entry.Name()); err != nil {
			return err
		}
		if entry.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		srcChild := path.Join(remoteDir, entry.Name())
		name, needsClear, skip, err := resolveDestination(nil, localDir, entry.Name(), entry.IsDir(), existing, policy)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		if err := ValidateEntryName(name); err != nil {
			return err
		}
		dstChild := filepath.Join(localDir, name)
		if err := EnsureContainedLocalPath(localDir, dstChild); err != nil {
			return err
		}
		if err := rejectLocalSymlink(dstChild); err != nil {
			return err
		}
		if needsClear {
			if err := os.RemoveAll(dstChild); err != nil {
				return err
			}
		}
		if entry.IsDir() {
			if err := downloadDir(ctx, srcClient, srcChild, dstChild, policy, tracker, depth+1); err != nil {
				return err
			}
		} else {
			if err := downloadFile(ctx, policy, srcClient, srcChild, dstChild, tracker); err != nil {
				return err
			}
		}
	}
	return nil
}

func downloadFile(ctx context.Context, policy CollisionPolicy, srcClient *Client, remotePath, localPath string, tracker *progressTracker) error {
	if err := rejectLocalSymlink(localPath); err != nil {
		return err
	}
	tracker.startFile(filepath.Base(localPath))
	src, err := srcClient.raw.Open(remotePath)
	if err != nil {
		return fmt.Errorf("sftp: open remote %q: %w", remotePath, err)
	}
	defer src.Close()

	dst, err := os.CreateTemp(filepath.Dir(localPath), ".tamio-part-*")
	if err != nil {
		return fmt.Errorf("sftp: create local temp for %q: %w", localPath, err)
	}
	tmpPath := dst.Name()
	if err := copyWithProgress(ctx, dst, src, tracker); err != nil {
		_ = dst.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("sftp: close local temp %q: %w", tmpPath, err)
	}
	if err := rejectLocalSymlink(localPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	commit := publishLocalCopy
	if policy == CollisionReplace {
		commit = os.Rename
	}
	if err := commit(tmpPath, localPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("sftp: commit local %q: %w", localPath, err)
	}
	tracker.finishFile()
	return nil
}

func hasDotDotSegment(p string) bool {
	for _, seg := range strings.Split(strings.ReplaceAll(p, "\\", "/"), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// execRelay streams files directly from source SFTP to destination SFTP without
// buffering whole files to local disk.
func (q *TransferQueue) execRelay(ctx context.Context, req TransferRequest, tracker *progressTracker) error {
	isSameServer := sameMachine(*req.From, *req.To)
	if isSameServer {
		// Reject any source containing a ".." traversal segment before Lstat or
		// path.Clean so lexical cleaning can never disagree with server symlink
		// resolution during same-server preflight conflict checks.
		for _, src := range req.Sources {
			if hasDotDotSegment(src) {
				return fmt.Errorf("%w: same-server relay source %q must not contain '..' segment", ErrInvalidPath, src)
			}
		}
	}

	srcClient, err := q.opener(ctx, *req.From)
	if err != nil {
		return fmt.Errorf("sftp: open relay source: %w", err)
	}
	defer srcClient.Close()

	dstClient, err := q.opener(ctx, *req.To)
	if err != nil {
		return fmt.Errorf("sftp: open relay destination: %w", err)
	}
	defer dstClient.Close()
	stopWatch := closeOnCancel(ctx, srcClient, dstClient)
	defer stopWatch()

	if err := dstClient.Mkdir(req.Destination); err != nil {
		return err
	}
	existing, err := remoteNameMap(dstClient, req.Destination)
	if err != nil {
		return err
	}

	var destCanon string
	if isSameServer {
		destCanon, err = canonicalRemotePath(dstClient, req.Destination)
		if err != nil {
			return err
		}
	}

	var totalBytes int64
	var totalFiles int
	for _, src := range req.Sources {
		b, f, err := measureRemotePath(ctx, srcClient, src, 0)
		if err != nil {
			return err
		}
		totalBytes += b
		totalFiles += f
	}
	tracker.setTotals(totalBytes, totalFiles)

	type plannedRelay struct {
		src          string
		info         fs.FileInfo
		target       string
		needsClear   bool
		targetCanons []string
	}
	type protectedSource struct {
		path  string
		isDir bool
	}
	plan := make([]plannedRelay, 0, len(req.Sources))
	protectedSources := make([]protectedSource, 0, len(req.Sources))
	addProtected := func(p string, isDir bool) {
		c := path.Clean(p)
		for _, prev := range protectedSources {
			if prev.path == c && prev.isDir == isDir {
				return
			}
		}
		protectedSources = append(protectedSources, protectedSource{path: c, isDir: isDir})
	}
	for _, src := range req.Sources {
		if err := ctx.Err(); err != nil {
			return ErrTransferCancelled
		}
		cleanedSrc := path.Clean(src)
		baseName := path.Base(cleanedSrc)
		if err := ValidateEntryName(baseName); err != nil {
			return err
		}
		info, err := srcClient.raw.Lstat(src)
		if err != nil {
			return fmt.Errorf("sftp: stat relay source %q: %w", src, err)
		}
		isSymlink := info.Mode()&fs.ModeSymlink != 0
		if isSameServer {
			if isSymlink {
				// Collect skipped symlink entries independently of transfer placement
				// without following the symlink itself: canonicalize only its parent
				// directory (to resolve symlinked ancestors such as /var -> /private/var)
				// and also record the cleaned lexical path.
				parentCanon, err := canonicalRemotePath(srcClient, path.Dir(cleanedSrc))
				if err != nil {
					return err
				}
				addProtected(path.Join(parentCanon, baseName), false)
				if path.IsAbs(cleanedSrc) {
					addProtected(cleanedSrc, false)
				}
			} else {
				srcCanon, err := canonicalRemotePath(srcClient, src)
				if err != nil {
					return err
				}
				addProtected(srcCanon, info.IsDir())
				if path.IsAbs(cleanedSrc) {
					addProtected(cleanedSrc, info.IsDir())
				}
			}
		}
		if isSymlink {
			continue
		}
		name, needsClear, skip, err := resolveDestination(dstClient, req.Destination, baseName, info.IsDir(), existing, req.Collision)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		if err := ValidateEntryName(name); err != nil {
			return err
		}
		target := path.Join(req.Destination, name)
		item := plannedRelay{
			src:        src,
			info:       info,
			target:     target,
			needsClear: needsClear,
		}
		if isSameServer {
			targetCanon := path.Join(destCanon, name)
			item.targetCanons = []string{targetCanon}
			if targetInfo, statErr := dstClient.raw.Lstat(target); statErr == nil {
				if targetInfo.Mode()&fs.ModeSymlink == 0 || !needsClear {
					targetReal, err := canonicalRemotePath(dstClient, target)
					if err != nil {
						return err
					}
					if targetReal != targetCanon {
						item.targetCanons = append(item.targetCanons, targetReal)
					}
				}
			}
		}
		plan = append(plan, item)
	}

	// Preflight EVERY resolved target path against ALL protected source paths in the
	// batch (including skipped symlinks and skipped collisions) BEFORE executing any
	// destructive Remove or relay write.
	if isSameServer {
		for _, targetItem := range plan {
			for _, targetCanon := range targetItem.targetCanons {
				for _, ps := range protectedSources {
					if err := sameServerConflict(ps.path, destCanon, targetCanon, ps.isDir); err != nil {
						return err
					}
				}
			}
		}
	}

	for _, item := range plan {
		if err := ctx.Err(); err != nil {
			return ErrTransferCancelled
		}
		if item.needsClear {
			if err := dstClient.Remove(item.target); err != nil {
				return fmt.Errorf("sftp: clear relay target %q: %w", item.target, err)
			}
		}
		if item.info.IsDir() {
			if err := relayDir(ctx, srcClient, dstClient, item.src, item.target, req.Collision, tracker, 1); err != nil {
				return err
			}
		} else {
			if err := relayFile(ctx, req.Collision, srcClient, dstClient, item.src, item.target, tracker); err != nil {
				return err
			}
		}
	}
	return nil
}

func relayDir(ctx context.Context, srcClient, dstClient *Client, srcDir, dstDir string, policy CollisionPolicy, tracker *progressTracker, depth int) error {
	if err := ctx.Err(); err != nil {
		return ErrTransferCancelled
	}
	if depth > maxTransferDepth {
		return fmt.Errorf("%w: directory depth exceeds limit (%d) at %q", ErrInvalidPath, maxTransferDepth, srcDir)
	}
	if err := dstClient.Mkdir(dstDir); err != nil {
		return err
	}
	existing, err := remoteNameMap(dstClient, dstDir)
	if err != nil {
		return err
	}
	entries, err := srcClient.raw.ReadDir(srcDir)
	if err != nil {
		return fmt.Errorf("sftp: list relay dir %q: %w", srcDir, err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return ErrTransferCancelled
		}
		if entry.Name() == "." || entry.Name() == ".." {
			continue
		}
		if err := ValidateEntryName(entry.Name()); err != nil {
			return err
		}
		if entry.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		srcChild := path.Join(srcDir, entry.Name())
		name, needsClear, skip, err := resolveDestination(dstClient, dstDir, entry.Name(), entry.IsDir(), existing, policy)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		if err := ValidateEntryName(name); err != nil {
			return err
		}
		dstChild := path.Join(dstDir, name)
		if needsClear {
			if err := dstClient.Remove(dstChild); err != nil {
				return err
			}
		}
		if entry.IsDir() {
			if err := relayDir(ctx, srcClient, dstClient, srcChild, dstChild, policy, tracker, depth+1); err != nil {
				return err
			}
		} else {
			if err := relayFile(ctx, policy, srcClient, dstClient, srcChild, dstChild, tracker); err != nil {
				return err
			}
		}
	}
	return nil
}

func relayFile(ctx context.Context, policy CollisionPolicy, srcClient, dstClient *Client, srcPath, dstPath string, tracker *progressTracker) error {
	tracker.startFile(path.Base(dstPath))
	src, err := srcClient.raw.Open(srcPath)
	if err != nil {
		return fmt.Errorf("sftp: open relay source %q: %w", srcPath, err)
	}
	defer src.Close()

	tmpPath := remoteTempSibling(dstPath)
	dst, err := dstClient.raw.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("sftp: create relay temp %q: %w", tmpPath, err)
	}
	if err := copyWithProgress(ctx, dst, src, tracker); err != nil {
		_ = dst.Close()
		_ = dstClient.raw.Remove(tmpPath)
		return err
	}
	if err := dst.Close(); err != nil {
		_ = dstClient.raw.Remove(tmpPath)
		return fmt.Errorf("sftp: close relay temp %q: %w", tmpPath, err)
	}
	if err := commitRemoteFile(dstClient, policy, tmpPath, dstPath); err != nil {
		_ = dstClient.raw.Remove(tmpPath)
		return fmt.Errorf("sftp: commit relay target %q: %w", dstPath, err)
	}
	tracker.finishFile()
	return nil
}

func closeOnCancel(ctx context.Context, clients ...*Client) func() {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			for _, c := range clients {
				if c != nil {
					go func(cl *Client) { _ = cl.Close() }(c)
				}
			}
		case <-done:
		}
	}()
	return func() { close(done) }
}

func remoteNameMap(client *Client, dir string) (map[string]bool, error) {
	entries, err := client.raw.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("sftp: list %q: %w", dir, err)
	}
	names := make(map[string]bool, len(entries))
	for _, e := range entries {
		if e.Name() == "." || e.Name() == ".." {
			continue
		}
		names[e.Name()] = e.IsDir()
	}
	return names, nil
}

func localNameMap(dir string) (map[string]bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("sftp: list local %q: %w", dir, err)
	}
	names := make(map[string]bool, len(entries))
	for _, e := range entries {
		names[e.Name()] = e.IsDir()
	}
	return names, nil
}

func rejectLocalSymlink(localPath string) error {
	info, err := os.Lstat(localPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("sftp: lstat local %q: %w", localPath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: refusing to follow local symlink %q", ErrInvalidPath, localPath)
	}
	return nil
}

func remoteTempSibling(dstPath string) string {
	return path.Join(path.Dir(dstPath), ".tamio-part-"+uuid.NewString())
}

// Only explicit replacement may invoke the POSIX overwrite or backup path.
// Check again after streaming and use SFTP v3 no-replace rename.
func commitRemoteFile(client *Client, policy CollisionPolicy, tmpPath, dstPath string) error {
	if policy == CollisionReplace {
		return atomicRemoteRename(client, tmpPath, dstPath)
	}
	if _, err := client.raw.Lstat(dstPath); err == nil {
		return os.ErrExist
	} else if !os.IsNotExist(err) {
		return err
	}
	return client.MoveNoReplace(tmpPath, dstPath)
}

type remoteRenamer interface {
	PosixRename(oldname, newname string) error
	Rename(oldname, newname string) error
	Lstat(p string) (os.FileInfo, error)
	Remove(path string) error
}

func atomicRemoteRename(client *Client, tmpPath, dstPath string) error {
	if client == nil || client.raw == nil {
		return fmt.Errorf("sftp: client is closed")
	}
	return atomicRemoteRenameOps(client.raw, tmpPath, dstPath)
}

func atomicRemoteRenameOps(ops remoteRenamer, tmpPath, dstPath string) error {
	if err := ops.PosixRename(tmpPath, dstPath); err == nil {
		return nil
	}
	renameErr := ops.Rename(tmpPath, dstPath)
	if renameErr == nil {
		return nil
	}
	// Standard SFTP v3 Rename fails when dstPath already exists.
	// Never unconditionally delete dstPath before Rename(tmpPath, dstPath) succeeds:
	// move existing dstPath to a sibling backup first, rename tmpPath -> dstPath,
	// then delete the backup. On failure, restore the backup so dstPath is never lost.
	if _, statErr := ops.Lstat(dstPath); statErr == nil {
		bakPath := dstPath + ".tamigo-bak." + uuid.NewString()
		if bakErr := ops.Rename(dstPath, bakPath); bakErr != nil {
			return fmt.Errorf("sftp: backup existing %q before replace: %w", dstPath, bakErr)
		}
		if err := ops.Rename(tmpPath, dstPath); err != nil {
			if restoreErr := ops.Rename(bakPath, dstPath); restoreErr != nil {
				return fmt.Errorf("sftp: commit %q -> %q failed (%w) and restore backup %q failed (%w)", tmpPath, dstPath, err, bakPath, restoreErr)
			}
			return err
		}
		_ = ops.Remove(bakPath)
		return nil
	}
	return renameErr
}

func sameMachine(a, b domain.Machine) bool {
	if a.ID != uuid.Nil && b.ID != uuid.Nil && a.ID == b.ID {
		return true
	}
	hostA := strings.ToLower(strings.TrimSpace(a.RemoteAddress))
	hostB := strings.ToLower(strings.TrimSpace(b.RemoteAddress))
	if hostA == "" || hostA != hostB {
		return false
	}
	portA, errA := a.Port()
	portB, errB := b.Port()
	return errA == nil && errB == nil && portA == portB
}

func canonicalRemotePath(client *Client, p string) (string, error) {
	if client == nil || client.raw == nil {
		return "", fmt.Errorf("%w: client is closed", ErrInvalidPath)
	}
	rp, err := client.raw.RealPath(p)
	if err != nil {
		return "", fmt.Errorf("%w: canonicalize remote path %q: %w", ErrInvalidPath, p, err)
	}
	rp = strings.TrimSpace(rp)
	if rp == "" {
		return "", fmt.Errorf("%w: canonicalize remote path %q returned empty path", ErrInvalidPath, p)
	}
	return path.Clean(rp), nil
}

func isSameOrDescendantPath(child, ancestor string) bool {
	c := path.Clean(child)
	a := path.Clean(ancestor)
	if c == a {
		return true
	}
	if a == "/" {
		return strings.HasPrefix(c, "/")
	}
	return strings.HasPrefix(c, a+"/")
}

func sameServerConflict(srcCanon, destCanon, targetCanon string, srcIsDir bool) error {
	srcC := path.Clean(srcCanon)
	destC := path.Clean(destCanon)
	targetC := path.Clean(targetCanon)

	if targetC == srcC {
		return fmt.Errorf("%w: refusing to relay %q onto itself", ErrInvalidPath, srcC)
	}
	if isSameOrDescendantPath(targetC, srcC) || (srcIsDir && isSameOrDescendantPath(destC, srcC)) {
		return fmt.Errorf("%w: refusing to relay %q into descendant %q", ErrInvalidPath, srcC, targetC)
	}
	if isSameOrDescendantPath(srcC, targetC) {
		return fmt.Errorf("%w: refusing to relay %q onto ancestor %q", ErrInvalidPath, srcC, targetC)
	}
	return nil
}

func measureLocalPath(ctx context.Context, root string) (int64, int, error) {
	var totalBytes int64
	var totalFiles int
	err := filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ErrTransferCancelled
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		totalBytes += info.Size()
		totalFiles++
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrTransferCancelled) {
			return 0, 0, ErrTransferCancelled
		}
		return 0, 0, fmt.Errorf("sftp: measure local %q: %w", root, err)
	}
	return totalBytes, totalFiles, nil
}

func measureRemotePath(ctx context.Context, client *Client, root string, depth int) (int64, int, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, ErrTransferCancelled
	}
	if depth > maxTransferDepth {
		return 0, 0, fmt.Errorf("%w: directory depth exceeds limit (%d) at %q", ErrInvalidPath, maxTransferDepth, root)
	}
	info, err := client.raw.Lstat(root)
	if err != nil {
		return 0, 0, fmt.Errorf("sftp: lstat remote %q: %w", root, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return 0, 0, nil
	}
	if !info.IsDir() {
		return info.Size(), 1, nil
	}
	var totalBytes int64
	var totalFiles int
	entries, err := client.raw.ReadDir(root)
	if err != nil {
		return 0, 0, fmt.Errorf("sftp: read remote dir %q: %w", root, err)
	}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return 0, 0, ErrTransferCancelled
		}
		if e.Name() == "." || e.Name() == ".." {
			continue
		}
		if e.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		b, f, err := measureRemotePath(ctx, client, path.Join(root, e.Name()), depth+1)
		if err != nil {
			return 0, 0, err
		}
		totalBytes += b
		totalFiles += f
	}
	return totalBytes, totalFiles, nil
}
