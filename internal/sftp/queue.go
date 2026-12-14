package sftp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

// DefaultConcurrentTransfers matches Tamio's TransferQueue.concurrent = 2.
const DefaultConcurrentTransfers = 2

// TransferDirection identifies whether a job uploads, downloads, or relays between servers.
type TransferDirection string

const (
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
	Collision   CollisionPolicy // Defaults to CollisionReplace if empty.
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

func (q *TransferQueue) pumpLocked() {
	if q.closed {
		return
	}
	for _, job := range q.jobs {
		if q.running >= q.maxConcurrent {
			return
		}
		if job.progress.State != StateQueued {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		job.cancel = cancel
		job.progress.State = StateRunning
		q.running++
		q.wg.Add(1)
		go q.runJob(ctx, job)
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

func (q *TransferQueue) runJob(ctx context.Context, job *transferJob) {
	defer q.wg.Done()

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
		b, f, err := measureLocalPath(src)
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
		info, err := os.Stat(src)
		if err != nil {
			return fmt.Errorf("sftp: stat local %q: %w", src, err)
		}
		name, needsClear, skip := ResolvePlacement(filepath.Base(src), info.IsDir(), existing, req.Collision)
		if skip {
			continue
		}
		target := path.Join(req.Destination, name)
		if needsClear {
			if err := dstClient.Remove(target); err != nil {
				return fmt.Errorf("sftp: clear %q before replace: %w", target, err)
			}
		}
		if info.IsDir() {
			if err := uploadDir(ctx, dstClient, src, target, req.Collision, tracker); err != nil {
				return err
			}
		} else {
			if err := uploadFile(ctx, dstClient, src, target, tracker); err != nil {
				return err
			}
		}
	}
	return nil
}

func uploadDir(ctx context.Context, dstClient *Client, localDir, remoteDir string, policy CollisionPolicy, tracker *progressTracker) error {
	if err := ctx.Err(); err != nil {
		return ErrTransferCancelled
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
		srcChild := filepath.Join(localDir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("sftp: stat local %q: %w", srcChild, err)
		}
		name, needsClear, skip := ResolvePlacement(entry.Name(), info.IsDir(), existing, policy)
		if skip {
			continue
		}
		dstChild := path.Join(remoteDir, name)
		if needsClear {
			if err := dstClient.Remove(dstChild); err != nil {
				return err
			}
		}
		if info.IsDir() {
			if err := uploadDir(ctx, dstClient, srcChild, dstChild, policy, tracker); err != nil {
				return err
			}
		} else {
			if err := uploadFile(ctx, dstClient, srcChild, dstChild, tracker); err != nil {
				return err
			}
		}
	}
	return nil
}

func uploadFile(ctx context.Context, dstClient *Client, localPath, remotePath string, tracker *progressTracker) error {
	tracker.startFile(path.Base(remotePath))
	src, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("sftp: open local %q: %w", localPath, err)
	}
	defer src.Close()

	dst, err := dstClient.raw.Create(remotePath)
	if err != nil {
		return fmt.Errorf("sftp: create remote %q: %w", remotePath, err)
	}
	if err := copyWithProgress(ctx, dst, src, tracker); err != nil {
		_ = dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return fmt.Errorf("sftp: close remote %q: %w", remotePath, err)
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
		b, f, err := measureRemotePath(srcClient, src)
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
		info, err := srcClient.raw.Stat(src)
		if err != nil {
			return fmt.Errorf("sftp: stat remote %q: %w", src, err)
		}
		name, needsClear, skip := ResolvePlacement(path.Base(src), info.IsDir(), existing, req.Collision)
		if skip {
			continue
		}
		target := filepath.Join(req.Destination, name)
		if needsClear {
			if err := os.RemoveAll(target); err != nil {
				return fmt.Errorf("sftp: clear local %q before replace: %w", target, err)
			}
		}
		if info.IsDir() {
			if err := downloadDir(ctx, srcClient, src, target, req.Collision, tracker); err != nil {
				return err
			}
		} else {
			if err := downloadFile(ctx, srcClient, src, target, tracker); err != nil {
				return err
			}
		}
	}
	return nil
}

func downloadDir(ctx context.Context, srcClient *Client, remoteDir, localDir string, policy CollisionPolicy, tracker *progressTracker) error {
	if err := ctx.Err(); err != nil {
		return ErrTransferCancelled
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
		srcChild := path.Join(remoteDir, entry.Name())
		name, needsClear, skip := ResolvePlacement(entry.Name(), entry.IsDir(), existing, policy)
		if skip {
			continue
		}
		dstChild := filepath.Join(localDir, name)
		if needsClear {
			if err := os.RemoveAll(dstChild); err != nil {
				return err
			}
		}
		if entry.IsDir() {
			if err := downloadDir(ctx, srcClient, srcChild, dstChild, policy, tracker); err != nil {
				return err
			}
		} else {
			if err := downloadFile(ctx, srcClient, srcChild, dstChild, tracker); err != nil {
				return err
			}
		}
	}
	return nil
}

func downloadFile(ctx context.Context, srcClient *Client, remotePath, localPath string, tracker *progressTracker) error {
	tracker.startFile(filepath.Base(localPath))
	src, err := srcClient.raw.Open(remotePath)
	if err != nil {
		return fmt.Errorf("sftp: open remote %q: %w", remotePath, err)
	}
	defer src.Close()

	dst, err := os.Create(localPath)
	if err != nil {
		return fmt.Errorf("sftp: create local %q: %w", localPath, err)
	}
	if err := copyWithProgress(ctx, dst, src, tracker); err != nil {
		_ = dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return fmt.Errorf("sftp: close local %q: %w", localPath, err)
	}
	tracker.finishFile()
	return nil
}

// execRelay streams files directly from source SFTP to destination SFTP without
// buffering whole files to local disk.
func (q *TransferQueue) execRelay(ctx context.Context, req TransferRequest, tracker *progressTracker) error {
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

	var totalBytes int64
	var totalFiles int
	for _, src := range req.Sources {
		b, f, err := measureRemotePath(srcClient, src)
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
		info, err := srcClient.raw.Stat(src)
		if err != nil {
			return fmt.Errorf("sftp: stat relay source %q: %w", src, err)
		}
		name, needsClear, skip := ResolvePlacement(path.Base(src), info.IsDir(), existing, req.Collision)
		if skip {
			continue
		}
		target := path.Join(req.Destination, name)
		if needsClear {
			if err := dstClient.Remove(target); err != nil {
				return fmt.Errorf("sftp: clear relay target %q: %w", target, err)
			}
		}
		if info.IsDir() {
			if err := relayDir(ctx, srcClient, dstClient, src, target, req.Collision, tracker); err != nil {
				return err
			}
		} else {
			if err := relayFile(ctx, srcClient, dstClient, src, target, tracker); err != nil {
				return err
			}
		}
	}
	return nil
}

func relayDir(ctx context.Context, srcClient, dstClient *Client, srcDir, dstDir string, policy CollisionPolicy, tracker *progressTracker) error {
	if err := ctx.Err(); err != nil {
		return ErrTransferCancelled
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
		srcChild := path.Join(srcDir, entry.Name())
		name, needsClear, skip := ResolvePlacement(entry.Name(), entry.IsDir(), existing, policy)
		if skip {
			continue
		}
		dstChild := path.Join(dstDir, name)
		if needsClear {
			if err := dstClient.Remove(dstChild); err != nil {
				return err
			}
		}
		if entry.IsDir() {
			if err := relayDir(ctx, srcClient, dstClient, srcChild, dstChild, policy, tracker); err != nil {
				return err
			}
		} else {
			if err := relayFile(ctx, srcClient, dstClient, srcChild, dstChild, tracker); err != nil {
				return err
			}
		}
	}
	return nil
}

func relayFile(ctx context.Context, srcClient, dstClient *Client, srcPath, dstPath string, tracker *progressTracker) error {
	tracker.startFile(path.Base(dstPath))
	src, err := srcClient.raw.Open(srcPath)
	if err != nil {
		return fmt.Errorf("sftp: open relay source %q: %w", srcPath, err)
	}
	defer src.Close()

	dst, err := dstClient.raw.Create(dstPath)
	if err != nil {
		return fmt.Errorf("sftp: create relay target %q: %w", dstPath, err)
	}
	if err := copyWithProgress(ctx, dst, src, tracker); err != nil {
		_ = dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return fmt.Errorf("sftp: close relay target %q: %w", dstPath, err)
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
					_ = c.Close()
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

func measureLocalPath(root string) (int64, int, error) {
	var totalBytes int64
	var totalFiles int
	err := filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return err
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
		return 0, 0, fmt.Errorf("sftp: measure local %q: %w", root, err)
	}
	return totalBytes, totalFiles, nil
}

func measureRemotePath(client *Client, root string) (int64, int, error) {
	info, err := client.raw.Stat(root)
	if err != nil {
		return 0, 0, fmt.Errorf("sftp: stat remote %q: %w", root, err)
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
		if e.Name() == "." || e.Name() == ".." {
			continue
		}
		b, f, err := measureRemotePath(client, path.Join(root, e.Name()))
		if err != nil {
			return 0, 0, err
		}
		totalBytes += b
		totalFiles += f
	}
	return totalBytes, totalFiles, nil
}
