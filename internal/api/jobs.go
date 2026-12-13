package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/sparsh/alkali/internal/index"
)

type job struct {
	id string

	mu       sync.Mutex
	status   string
	started  time.Time
	finished *time.Time
	progress index.ProgressInfo
	stats    *index.Stats
	err      string
	cancel   context.CancelFunc
}

func newJob() *job {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return &job{
		id:      hex.EncodeToString(raw[:]),
		status:  "running",
		started: time.Now(),
		cancel:  func() {},
	}
}

func (j *job) running() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.status == "running" || j.status == "canceling"
}

func (j *job) setCancel(cancel context.CancelFunc) {
	j.mu.Lock()
	j.cancel = cancel
	j.mu.Unlock()
}

func (j *job) update(p index.ProgressInfo) {
	j.mu.Lock()
	j.progress = p
	j.mu.Unlock()
}

func (j *job) finish(stats *index.Stats, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	j.finished = &now
	j.stats = stats
	switch {
	case err == nil:
		j.status = "done"
	case errors.Is(err, context.Canceled):
		j.status = "canceled"
		j.err = "canceled"
	default:
		j.status = "error"
		j.err = err.Error()
	}
}

func (j *job) cancelJob() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.status == "running" {
		j.status = "canceling"
		j.cancel()
	}
}

func (j *job) view() jobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	return jobView{
		ID:         j.id,
		Status:     j.status,
		StartedAt:  j.started,
		FinishedAt: j.finished,
		Progress: progressView{
			Done: j.progress.Done, Total: j.progress.Total,
			Indexed: j.progress.Indexed, Skipped: j.progress.Skipped, Failed: j.progress.Failed,
			Chunks: j.progress.Chunks, VectorBytes: j.progress.VectorBytes,
			Rate: j.progress.Rate, ETAms: j.progress.ETA.Milliseconds(), Path: j.progress.Path,
		},
		Stats: j.stats,
		Error: j.err,
	}
}

type jobView struct {
	ID         string       `json:"id"`
	Status     string       `json:"status"`
	StartedAt  time.Time    `json:"started_at"`
	FinishedAt *time.Time   `json:"finished_at,omitempty"`
	Progress   progressView `json:"progress"`
	Stats      *index.Stats `json:"stats,omitempty"`
	Error      string       `json:"error,omitempty"`
}

type progressView struct {
	Done        int     `json:"done"`
	Total       int     `json:"total"`
	Indexed     int     `json:"indexed"`
	Skipped     int     `json:"skipped"`
	Failed      int     `json:"failed"`
	Chunks      int64   `json:"chunks"`
	VectorBytes int64   `json:"vector_bytes"`
	Rate        float64 `json:"rate"`
	ETAms       int64   `json:"eta_ms"`
	Path        string  `json:"path,omitempty"`
}
