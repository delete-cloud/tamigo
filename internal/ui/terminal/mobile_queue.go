package terminal

import "sync"

const maxPendingMobileChunks = 256

// mobileOutputQueue serializes WebView Eval deliveries for mobile terminal output
// and font updates. Chunks arriving before Ready are buffered in FIFO order; once
// MarkReadyAndFlush is called, a single drainer flushes buffered chunks AND any
// chunks enqueued concurrently during flushing in strict FIFO order so newer PTY
// chunks can NEVER overtake buffered chunks.
type mobileOutputQueue struct {
	mu            sync.Mutex
	ready         bool
	flushing      bool
	closed        bool
	pendingChunks []string
	pendingFont   float32
	maxPending    int
	evalChunk     func(encoded string)
	evalFont      func(size float32)
}

func newMobileOutputQueue(maxPending int, evalChunk func(string), evalFont func(float32)) *mobileOutputQueue {
	if maxPending <= 0 {
		maxPending = maxPendingMobileChunks
	}
	return &mobileOutputQueue{
		maxPending: maxPending,
		evalChunk:  evalChunk,
		evalFont:   evalFont,
	}
}

func (q *mobileOutputQueue) EnqueueChunk(encoded string) {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	if !q.ready && len(q.pendingChunks) >= q.maxPending {
		q.pendingChunks = q.pendingChunks[1:]
	}
	q.pendingChunks = append(q.pendingChunks, encoded)
	if !q.ready || q.flushing {
		q.mu.Unlock()
		return
	}
	q.flushing = true
	q.mu.Unlock()
	q.drainLoop()
}

func (q *mobileOutputQueue) SetFontSize(size float32) {
	if size <= 0 {
		return
	}
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	q.pendingFont = size
	if !q.ready || q.flushing {
		q.mu.Unlock()
		return
	}
	q.flushing = true
	q.mu.Unlock()
	q.drainLoop()
}

func (q *mobileOutputQueue) MarkReadyAndFlush() {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	q.ready = true
	if q.flushing {
		q.mu.Unlock()
		return
	}
	q.flushing = true
	q.mu.Unlock()
	q.drainLoop()
}

func (q *mobileOutputQueue) Close() {
	q.mu.Lock()
	q.closed = true
	q.pendingChunks = nil
	q.pendingFont = 0
	q.mu.Unlock()
}

func (q *mobileOutputQueue) drainLoop() {
	for {
		q.mu.Lock()
		if q.closed {
			q.pendingChunks = nil
			q.pendingFont = 0
			q.flushing = false
			q.mu.Unlock()
			return
		}
		if q.pendingFont > 0 {
			font := q.pendingFont
			q.pendingFont = 0
			q.mu.Unlock()
			if q.evalFont != nil {
				q.evalFont(font)
			}
			continue
		}
		if len(q.pendingChunks) == 0 {
			q.flushing = false
			q.mu.Unlock()
			return
		}
		batch := q.pendingChunks
		q.pendingChunks = nil
		q.mu.Unlock()

		for _, encoded := range batch {
			q.mu.Lock()
			closed := q.closed
			q.mu.Unlock()
			if closed {
				return
			}
			if q.evalChunk != nil {
				q.evalChunk(encoded)
			}
		}
	}
}
