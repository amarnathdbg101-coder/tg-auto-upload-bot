package engine

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"telegram_uploader_backend/internal/domain"
	"telegram_uploader_backend/internal/inspector"
)

// Engine controls bulk background file upload tasks.
type Engine struct {
	mu          sync.RWMutex
	logger      *slog.Logger
	currentTask *activeTask
	listeners   map[chan domain.TaskProgress]struct{}
	listenerMu  sync.RWMutex
}

type activeTask struct {
	id         string
	cfg        domain.UploadTaskConfig
	items      []domain.FileItem
	itemsMu    sync.RWMutex
	status     domain.TaskStatus
	cancelFunc context.CancelFunc

	pauseMu   sync.Mutex
	pauseCond *sync.Cond
	isPaused  bool

	totalBytes    int64
	uploadedBytes atomic.Int64
	completed     atomic.Int32
	failed        atomic.Int32
	currentIndex  atomic.Int32
	nextDelaySec  atomic.Int32
}

func newActiveTask(id string, cfg domain.UploadTaskConfig, items []domain.FileItem, cancel context.CancelFunc, totalBytes int64) *activeTask {
	t := &activeTask{
		id:         id,
		cfg:        cfg,
		items:      items,
		status:     domain.StatusRunning,
		cancelFunc: cancel,
		totalBytes: totalBytes,
	}
	t.pauseCond = sync.NewCond(&t.pauseMu)
	return t
}

func (t *activeTask) waitIfPaused(ctx context.Context) bool {
	t.pauseMu.Lock()
	for t.isPaused {
		if ctx.Err() != nil {
			t.pauseMu.Unlock()
			return false
		}
		t.pauseCond.Wait()
	}
	t.pauseMu.Unlock()
	return ctx.Err() == nil
}

// NewEngine creates a new Engine instance.
func NewEngine(logger *slog.Logger) *Engine {
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{
		logger:    logger,
		listeners: make(map[chan domain.TaskProgress]struct{}),
	}
}

// SubscribeProgress returns a channel receiving live TaskProgress broadcasts for SSE.
func (e *Engine) SubscribeProgress() (chan domain.TaskProgress, func()) {
	ch := make(chan domain.TaskProgress, 16)
	e.listenerMu.Lock()
	e.listeners[ch] = struct{}{}
	e.listenerMu.Unlock()

	unsubscribe := func() {
		e.listenerMu.Lock()
		delete(e.listeners, ch)
		e.listenerMu.Unlock()
		close(ch)
	}

	// Build immediate snapshot before sending so we never block while holding e.mu.RLock.
	e.mu.RLock()
	var snapshot *domain.TaskProgress
	if e.currentTask != nil {
		prog := e.buildProgressLocked(e.currentTask)
		snapshot = &prog
	}
	e.mu.RUnlock()

	if snapshot != nil {
		select {
		case ch <- *snapshot:
		default:
		}
	}

	return ch, unsubscribe
}

func (e *Engine) broadcastProgress(prog domain.TaskProgress) {
	e.listenerMu.RLock()
	defer e.listenerMu.RUnlock()

	for ch := range e.listeners {
		select {
		case ch <- prog:
		default:
		}
	}
}

// StartTask scans the folder and starts background uploads.
func (e *Engine) StartTask(cfg domain.UploadTaskConfig) (domain.TaskProgress, error) {
	if cfg.BotToken.Reveal() == "" {
		return domain.TaskProgress{}, fmt.Errorf("bot_token cannot be empty")
	}
	if cfg.ChannelID == "" {
		return domain.TaskProgress{}, fmt.Errorf("channel_id cannot be empty")
	}
	if cfg.FolderPath == "" {
		return domain.TaskProgress{}, fmt.Errorf("folder_path cannot be empty")
	}
	if cfg.DelaySeconds < 0 {
		cfg.DelaySeconds = 10
	}

	e.mu.RLock()
	alreadyActive := e.currentTask != nil && (e.currentTask.status == domain.StatusRunning || e.currentTask.status == domain.StatusPaused)
	e.mu.RUnlock()
	if alreadyActive {
		return domain.TaskProgress{}, fmt.Errorf("an upload task is already active")
	}

	// Scan and inspect files outside engine lock so SSE/health stay responsive
	items, totalBytes, err := inspector.ScanFolder(cfg)
	if err != nil {
		return domain.TaskProgress{}, fmt.Errorf("folder scan failed: %w", err)
	}

	e.mu.Lock()
	if e.currentTask != nil && (e.currentTask.status == domain.StatusRunning || e.currentTask.status == domain.StatusPaused) {
		e.mu.Unlock()
		// Clean up temp thumbnails generated during scan so /tmp never fills up.
		for _, item := range items {
			if item.ThumbnailPath != "" {
				_ = os.Remove(item.ThumbnailPath)
			}
		}
		return domain.TaskProgress{}, fmt.Errorf("an upload task is already active")
	}

	taskCtx, cancel := context.WithCancel(context.Background())
	taskID := fmt.Sprintf("task_%d", time.Now().Unix())

	task := newActiveTask(taskID, cfg, items, cancel, totalBytes)
	e.currentTask = task

	// Start background worker goroutine
	go e.runWorker(taskCtx, task)

	prog := e.buildProgressLocked(task)
	e.mu.Unlock()

	e.broadcastProgress(prog)
	return prog, nil
}

// PauseTask pauses the active upload.
func (e *Engine) PauseTask() error {
	e.mu.Lock()
	if e.currentTask == nil || e.currentTask.status != domain.StatusRunning {
		e.mu.Unlock()
		return fmt.Errorf("no running task to pause")
	}

	e.currentTask.pauseMu.Lock()
	e.currentTask.isPaused = true
	e.currentTask.status = domain.StatusPaused
	e.currentTask.pauseMu.Unlock()

	prog := e.buildProgressLocked(e.currentTask)
	e.mu.Unlock()

	e.broadcastProgress(prog)
	return nil
}

// ResumeTask resumes a paused upload task.
func (e *Engine) ResumeTask() error {
	e.mu.Lock()
	if e.currentTask == nil || e.currentTask.status != domain.StatusPaused {
		e.mu.Unlock()
		return fmt.Errorf("no paused task to resume")
	}

	e.currentTask.pauseMu.Lock()
	e.currentTask.isPaused = false
	e.currentTask.status = domain.StatusRunning
	e.currentTask.pauseCond.Broadcast()
	e.currentTask.pauseMu.Unlock()

	prog := e.buildProgressLocked(e.currentTask)
	e.mu.Unlock()

	e.broadcastProgress(prog)
	return nil
}

// CancelTask cancels the active upload task (running or paused).
func (e *Engine) CancelTask() error {
	e.mu.Lock()
	if e.currentTask == nil || (e.currentTask.status != domain.StatusRunning && e.currentTask.status != domain.StatusPaused) {
		e.mu.Unlock()
		return fmt.Errorf("no active task to cancel")
	}

	e.currentTask.pauseMu.Lock()
	e.currentTask.isPaused = false
	e.currentTask.status = domain.StatusCancelled
	e.currentTask.pauseCond.Broadcast()
	e.currentTask.pauseMu.Unlock()

	e.currentTask.cancelFunc()

	prog := e.buildProgressLocked(e.currentTask)
	e.mu.Unlock()

	e.broadcastProgress(prog)
	return nil
}

// GetProgress returns the current progress snapshot.
func (e *Engine) GetProgress() domain.TaskProgress {
	e.mu.RLock()
	defer e.mu.RUnlock()

	if e.currentTask == nil {
		return domain.TaskProgress{Status: domain.StatusIdle}
	}
	return e.buildProgressLocked(e.currentTask)
}

func (e *Engine) buildProgressLocked(task *activeTask) domain.TaskProgress {
	task.itemsMu.RLock()
	itemsCopy := make([]domain.FileItem, len(task.items))
	copy(itemsCopy, task.items)
	task.itemsMu.RUnlock()

	total := len(itemsCopy)
	done := int(task.completed.Load())
	failed := int(task.failed.Load())
	currIdx := int(task.currentIndex.Load())

	var percent float64
	if total > 0 {
		percent = (float64(done+failed) / float64(total)) * 100.0
	}

	var currFile, currSerial string
	if currIdx > 0 && currIdx <= len(itemsCopy) {
		currFile = itemsCopy[currIdx-1].Title
		currSerial = itemsCopy[currIdx-1].SerialNo
	}

	return domain.TaskProgress{
		TaskID:            task.id,
		Status:            task.status,
		TotalFiles:        total,
		CompletedFiles:    done,
		FailedFiles:       failed,
		CurrentFile:       currFile,
		CurrentFileIndex:  currIdx,
		CurrentFileSerial: currSerial,
		ProgressPercent:   percent,
		TotalSizeBytes:    task.totalBytes,
		UploadedSizeBytes: task.uploadedBytes.Load(),
		DelaySeconds:      task.cfg.DelaySeconds,
		NextUploadInSec:   int(task.nextDelaySec.Load()),
		Files:             itemsCopy,
		UpdatedAt:         time.Now(),
	}
}

func (e *Engine) runWorker(ctx context.Context, task *activeTask) {
	defer func() {
		// Clean up generated video thumbnail files
		task.itemsMu.RLock()
		for _, item := range task.items {
			if item.ThumbnailPath != "" {
				_ = os.Remove(item.ThumbnailPath)
			}
		}
		task.itemsMu.RUnlock()
	}()

	for i := range task.items {
		// Check cancellation or pause
		if !task.waitIfPaused(ctx) {
			e.setTaskStatus(task, domain.StatusCancelled)
			return
		}

		task.itemsMu.Lock()
		item := &task.items[i]
		task.currentIndex.Store(int32(i + 1))
		item.Status = domain.FileUploading
		task.itemsMu.Unlock()

		e.broadcastCurrentProgress(task)

		// Format Caption
		caption := e.formatCaption(task.cfg.CaptionTemplate, item)

		// Upload to Telegram Channel via tgx with Flood-Wait Auto Retry
		msgID, err := e.uploadToTelegramWithRetry(ctx, task, item, caption)

		task.itemsMu.Lock()
		if err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				// Task was terminated by user: do not count this file as failed.
				item.Status = domain.FilePending
				item.ErrorMsg = "cancelled"
				e.logger.Info("file upload cancelled", "file", item.FileName)
			} else {
				item.Status = domain.FileFailed
				item.ErrorMsg = err.Error()
				task.failed.Add(1)
				e.logger.Error("file upload failed", "file", item.FileName, "err", err)
			}
		} else {
			item.Status = domain.FileCompleted
			item.TelegramMsgID = msgID
			task.completed.Add(1)
			task.uploadedBytes.Add(item.SizeBytes)
			e.logger.Info("file uploaded successfully", "file", item.FileName, "msg_id", msgID)
		}
		task.itemsMu.Unlock()

		e.broadcastCurrentProgress(task)

		// Pacing delay between files (with countdown SSE update every 1s, instant cancel)
		if i < len(task.items)-1 && ctx.Err() == nil {
			delay := task.cfg.DelaySeconds
			for d := delay; d > 0; d-- {
				if !task.waitIfPaused(ctx) {
					e.setTaskStatus(task, domain.StatusCancelled)
					return
				}
				task.nextDelaySec.Store(int32(d))
				e.broadcastCurrentProgress(task)
				if !sleepWithContext(ctx, 1*time.Second) {
					e.setTaskStatus(task, domain.StatusCancelled)
					return
				}
			}
			task.nextDelaySec.Store(0)
		}
	}

	if ctx.Err() != nil {
		e.setTaskStatus(task, domain.StatusCancelled)
		return
	}
	if int(task.failed.Load()) == len(task.items) && len(task.items) > 0 {
		e.setTaskStatus(task, domain.StatusFailed)
	} else {
		e.setTaskStatus(task, domain.StatusCompleted)
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (e *Engine) uploadToTelegramWithRetry(ctx context.Context, task *activeTask, item *domain.FileItem, caption string) (int64, error) {
	const maxErrorAttempts = 3
	const maxFloodWaits = 5
	floodWaits := 0

	for attempt := 1; attempt <= maxErrorAttempts; {
		if !task.waitIfPaused(ctx) {
			return 0, ctx.Err()
		}

		msgID, err := uploadTelegramFile(ctx, http.DefaultClient, telegramAPIBase, task.cfg.BotToken.Reveal(), task.cfg.ChannelID, *item, caption)
		if err == nil {
			return msgID, nil
		}

		// Handle Telegram Bot API HTTP 429 flood-wait with exact retry_after seconds.
		// Flood waits have their own cap so they don't eat into normal error retries.
		var fwErr *floodWaitError
		if errors.As(err, &fwErr) {
			floodWaits++
			if floodWaits > maxFloodWaits {
				return 0, fmt.Errorf("exceeded max Telegram rate-limit retries: %w", err)
			}
			waitSec := fwErr.RetryAfter
			if waitSec <= 0 {
				waitSec = 30
			}
			e.logger.Warn("telegram rate limit detected, pausing", "wait_sec", waitSec, "flood_attempt", floodWaits)
			if !sleepWithContext(ctx, time.Duration(waitSec)*time.Second) {
				return 0, ctx.Err()
			}
			continue
		}

		if ctx.Err() != nil {
			return 0, ctx.Err()
		}

		if attempt < maxErrorAttempts {
			attempt++
			if !sleepWithContext(ctx, 3*time.Second) {
				return 0, ctx.Err()
			}
		} else {
			return 0, err
		}
	}
	return 0, fmt.Errorf("upload failed after %d attempts", maxErrorAttempts)
}

func (e *Engine) formatCaption(tmpl string, item *domain.FileItem) string {
	if tmpl == "" {
		tmpl = "🎬 <b>{title}</b>\n📁 <code>{file_name}</code>"
	}

	sizeMB := fmt.Sprintf("%.2f MB", float64(item.SizeBytes)/(1024*1024))
	durStr := fmt.Sprintf("%02d:%02d", item.DurationSec/60, item.DurationSec%60)

	// Escape HTML special characters in dynamic values so Telegram HTML parse_mode never fails
	res := strings.ReplaceAll(tmpl, "{title}", html.EscapeString(item.Title))
	res = strings.ReplaceAll(res, "{serial_no}", html.EscapeString(item.SerialNo))
	res = strings.ReplaceAll(res, "{file_name}", html.EscapeString(item.FileName))
	res = strings.ReplaceAll(res, "{file_size}", sizeMB)
	res = strings.ReplaceAll(res, "{duration}", durStr)
	return res
}

func (e *Engine) setTaskStatus(task *activeTask, status domain.TaskStatus) {
	e.mu.Lock()
	task.status = status
	task.nextDelaySec.Store(0)
	prog := e.buildProgressLocked(task)
	e.mu.Unlock()

	e.broadcastProgress(prog)
}

func (e *Engine) broadcastCurrentProgress(task *activeTask) {
	e.mu.RLock()
	prog := e.buildProgressLocked(task)
	e.mu.RUnlock()

	e.broadcastProgress(prog)
}
