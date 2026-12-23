package engine

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"telegram_uploader_backend/internal/domain"
	"telegram_uploader_backend/internal/inspector"
)

// PipelineJob represents one uploaded file waiting to be forwarded to Telegram
// in strict FIFO order. The pipeline worker owns TmpDir and removes it when done.
type PipelineJob struct {
	ID         string
	BotToken   string
	ChannelID  string
	Caption    string
	Item       domain.FileItem
	TmpDir     string
	EnqueuedAt time.Time
}

// PipelineStatus reports live health and counters for the ordered FIFO upload queue.
type PipelineStatus struct {
	Queued       int    `json:"queued"`
	Processing   bool   `json:"processing"`
	CurrentFile  string `json:"current_file,omitempty"`
	Completed    int64  `json:"completed"`
	Failed       int64  `json:"failed"`
	LastError    string `json:"last_error,omitempty"`
	LastMsgID    int64  `json:"last_msg_id,omitempty"`
	QueueMaxSize int    `json:"queue_max_size"`
}

// UploadPipeline forwards phone-to-VPS uploads to Telegram using a single
// sequential FIFO goroutine. This overlaps Phone->VPS and VPS->Telegram I/O
// while strictly guaranteeing exact message order (01 -> 02 -> 03).
type UploadPipeline struct {
	logger   *slog.Logger
	jobs     chan PipelineJob
	maxQueue int
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup

	closedMu sync.RWMutex
	closed   bool

	seq        atomic.Uint64
	completed  atomic.Int64
	failed     atomic.Int64
	processing atomic.Bool

	stateMu     sync.RWMutex
	currentFile string
	lastError   string
	lastMsgID   int64
}

// NewUploadPipeline starts a single-worker FIFO pipeline with bounded backpressure.
func NewUploadPipeline(logger *slog.Logger, maxQueue int) *UploadPipeline {
	if logger == nil {
		logger = slog.Default()
	}
	if maxQueue <= 0 {
		// Bounded FIFO queue keeps bursts (e.g. PDFs/images) flowing smoothly while staying safe on 1 GB RAM VPS.
		maxQueue = 8
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &UploadPipeline{
		logger:   logger,
		jobs:     make(chan PipelineJob, maxQueue),
		maxQueue: maxQueue,
		ctx:      ctx,
		cancel:   cancel,
	}
	p.wg.Add(1)
	go p.runWorker()
	return p
}

// Enqueue submits a job to the strict FIFO queue. If the queue is full, it waits
// for space (backpressure) until either the slot opens or ctx is cancelled.
func (p *UploadPipeline) Enqueue(ctx context.Context, job PipelineJob) (string, int, error) {
	p.closedMu.RLock()
	defer p.closedMu.RUnlock()
	if p.closed {
		return "", 0, fmt.Errorf("upload pipeline is shutting down")
	}

	if job.ID == "" {
		job.ID = fmt.Sprintf("job_%d", p.seq.Add(1))
	}
	if job.EnqueuedAt.IsZero() {
		job.EnqueuedAt = time.Now()
	}

	select {
	case p.jobs <- job:
		return job.ID, len(p.jobs), nil
	case <-ctx.Done():
		return "", len(p.jobs), ctx.Err()
	case <-p.ctx.Done():
		return "", len(p.jobs), p.ctx.Err()
	}
}

// Status returns a thread-safe snapshot of the FIFO pipeline.
func (p *UploadPipeline) Status() PipelineStatus {
	p.stateMu.RLock()
	currentFile := p.currentFile
	lastError := p.lastError
	lastMsgID := p.lastMsgID
	p.stateMu.RUnlock()

	return PipelineStatus{
		Queued:       len(p.jobs),
		Processing:   p.processing.Load(),
		CurrentFile:  currentFile,
		Completed:    p.completed.Load(),
		Failed:       p.failed.Load(),
		LastError:    lastError,
		LastMsgID:    lastMsgID,
		QueueMaxSize: p.maxQueue,
	}
}

// Shutdown stops accepting new jobs and waits for the worker to finish or drain within ctx.
func (p *UploadPipeline) Shutdown(ctx context.Context) error {
	p.closedMu.Lock()
	if !p.closed {
		p.closed = true
		close(p.jobs)
	}
	p.closedMu.Unlock()

	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		p.cancel()
		return nil
	case <-ctx.Done():
		p.cancel()
		<-done
		return ctx.Err()
	}
}

func (p *UploadPipeline) runWorker() {
	defer p.wg.Done()

	for job := range p.jobs {
		p.processJob(job)
	}
}

func (p *UploadPipeline) processJob(job PipelineJob) {
	// Always clean up temp files/dir owned by this job after Telegram upload finishes.
	defer func() {
		if job.Item.ThumbnailPath != "" {
			_ = os.Remove(job.Item.ThumbnailPath)
		}
		if job.TmpDir != "" {
			_ = os.RemoveAll(job.TmpDir)
		} else if job.Item.FilePath != "" {
			_ = os.Remove(job.Item.FilePath)
		}
		p.processing.Store(false)
		p.stateMu.Lock()
		p.currentFile = ""
		p.stateMu.Unlock()
	}()

	if p.ctx.Err() != nil {
		return
	}

	p.processing.Store(true)
	p.stateMu.Lock()
	p.currentFile = job.Item.FileName
	p.stateMu.Unlock()

	// Inspect video/image metadata inside the worker so Phone->VPS HTTP responds immediately.
	if job.Item.FileType == "video" {
		dur, wPx, hPx, thumb := inspector.InspectVideoFFmpeg(job.Item.FilePath)
		job.Item.DurationSec = dur
		job.Item.Width = wPx
		job.Item.Height = hPx
		job.Item.ThumbnailPath = thumb
	} else if job.Item.FileType == "image" {
		wPx, hPx := inspector.InspectImageDimensions(job.Item.FilePath)
		job.Item.Width = wPx
		job.Item.Height = hPx
	}

	msgID, err := UploadSingleFile(p.ctx, job.BotToken, job.ChannelID, job.Item, job.Caption)
	if err != nil {
		p.failed.Add(1)
		p.stateMu.Lock()
		p.lastError = fmt.Sprintf("%s: %v", job.Item.FileName, err)
		p.stateMu.Unlock()
		p.logger.Error("pipeline telegram upload failed",
			"job_id", job.ID,
			"file", job.Item.FileName,
			"err", err,
		)
		return
	}

	p.completed.Add(1)
	p.stateMu.Lock()
	p.lastMsgID = msgID
	p.lastError = ""
	p.stateMu.Unlock()
	p.logger.Info("pipeline telegram upload completed",
		"job_id", job.ID,
		"file", job.Item.FileName,
		"msg_id", msgID,
		"queued_ms", time.Since(job.EnqueuedAt).Milliseconds(),
	)
}
