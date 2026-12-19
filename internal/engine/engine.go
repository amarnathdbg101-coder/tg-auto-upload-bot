package engine

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amarnathdbg101-coder/gox/tgx"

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
	tg         *tgx.Client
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

func newActiveTask(id string, cfg domain.UploadTaskConfig, items []domain.FileItem, tg *tgx.Client, cancel context.CancelFunc, totalBytes int64) *activeTask {
	t := &activeTask{
		id:         id,
		cfg:        cfg,
		items:      items,
		tg:         tg,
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

	// Send immediate snapshot if a task exists
	e.mu.RLock()
	if e.currentTask != nil {
		ch <- e.buildProgressLocked(e.currentTask)
	}
	e.mu.RUnlock()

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

// StartTask scans the folder, initializes tgx client, and starts background uploads.
func (e *Engine) StartTask(cfg domain.UploadTaskConfig) (domain.TaskProgress, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.currentTask != nil && (e.currentTask.status == domain.StatusRunning || e.currentTask.status == domain.StatusPaused) {
		return domain.TaskProgress{}, fmt.Errorf("an upload task is already active")
	}

	if cfg.BotToken.Reveal() == "" {
		return domain.TaskProgress{}, fmt.Errorf("bot_token cannot be empty")
	}
	if cfg.ChannelID == "" {
		return domain.TaskProgress{}, fmt.Errorf("channel_id cannot be empty")
	}
	if cfg.FolderPath == "" {
		return domain.TaskProgress{}, fmt.Errorf("folder_path cannot be empty")
	}
	if cfg.DelaySeconds <= 0 {
		cfg.DelaySeconds = 10 // 10 seconds default pacing
	}

	// 1. Scan and inspect files in folder
	items, totalBytes, err := inspector.ScanFolder(cfg)
	if err != nil {
		return domain.TaskProgress{}, fmt.Errorf("folder scan failed: %w", err)
	}

	// 2. Initialize Telegram Client via tgx
	tgClient, err := tgx.New(cfg.BotToken.Reveal())
	if err != nil {
		return domain.TaskProgress{}, fmt.Errorf("telegram bot init failed: %w", err)
	}

	taskCtx, cancel := context.WithCancel(context.Background())
	taskID := fmt.Sprintf("task_%d", time.Now().Unix())

	task := newActiveTask(taskID, cfg, items, tgClient, cancel, totalBytes)
	e.currentTask = task

	// Start background worker goroutine
	go e.runWorker(taskCtx, task)

	prog := e.buildProgressLocked(task)
	return prog, nil
}

// PauseTask pauses the active upload.
func (e *Engine) PauseTask() error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.currentTask == nil || e.currentTask.status != domain.StatusRunning {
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
	defer e.mu.Unlock()

	if e.currentTask == nil || e.currentTask.status != domain.StatusPaused {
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

// CancelTask cancels the active upload task.
func (e *Engine) CancelTask() error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.currentTask == nil {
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
			item.Status = domain.FileFailed
			item.ErrorMsg = err.Error()
			task.failed.Add(1)
			e.logger.Error("file upload failed", "file", item.FileName, "err", err)
		} else {
			item.Status = domain.FileCompleted
			item.TelegramMsgID = msgID
			task.completed.Add(1)
			task.uploadedBytes.Add(item.SizeBytes)
			e.logger.Info("file uploaded successfully", "file", item.FileName, "msg_id", msgID)
		}
		task.itemsMu.Unlock()

		e.broadcastCurrentProgress(task)

		// 10-Second Pacing Delay between files (with countdown SSE update every 1s)
		if i < len(task.items)-1 && ctx.Err() == nil {
			delay := task.cfg.DelaySeconds
			for d := delay; d > 0; d-- {
				if !task.waitIfPaused(ctx) {
					e.setTaskStatus(task, domain.StatusCancelled)
					return
				}
				task.nextDelaySec.Store(int32(d))
				e.broadcastCurrentProgress(task)
				time.Sleep(1 * time.Second)
			}
			task.nextDelaySec.Store(0)
		}
	}

	if int(task.failed.Load()) == len(task.items) && len(task.items) > 0 {
		e.setTaskStatus(task, domain.StatusFailed)
	} else {
		e.setTaskStatus(task, domain.StatusCompleted)
	}
}

func (e *Engine) uploadToTelegramWithRetry(ctx context.Context, task *activeTask, item *domain.FileItem, caption string) (int64, error) {
	for attempt := 1; attempt <= 3; attempt++ {
		if !task.waitIfPaused(ctx) {
			return 0, ctx.Err()
		}

		var msgID int64
		var err error

		switch item.FileType {
		case "video":
			msgID, err = task.tg.SendVideoFile(ctx, task.cfg.ChannelID, item.FilePath, item.ThumbnailPath, item.DurationSec, item.Width, item.Height, caption)
		case "image":
			msgID, err = task.tg.SendPhotoFile(ctx, task.cfg.ChannelID, item.FilePath, caption)
		default:
			msgID, err = task.tg.SendDocumentFile(ctx, task.cfg.ChannelID, item.FilePath, caption)
		}

		if err == nil {
			return msgID, nil
		}

		// Check for Telegram Rate Limit / Flood Wait in error message
		errMsg := err.Error()
		if strings.Contains(errMsg, "FLOOD_WAIT_") || strings.Contains(errMsg, "rate limited") {
			waitSec := 30
			for _, field := range strings.Fields(errMsg) {
				if n, parseErr := strconv.Atoi(strings.Trim(field, "():,")); parseErr == nil && n > 0 {
					waitSec = n
					break
				}
			}
			e.logger.Warn("telegram rate limit detected, pausing", "wait_sec", waitSec)
			time.Sleep(time.Duration(waitSec) * time.Second)
			continue
		}

		if attempt < 3 {
			time.Sleep(3 * time.Second)
		} else {
			return 0, err
		}
	}
	return 0, fmt.Errorf("upload failed after 3 attempts")
}

func (e *Engine) formatCaption(tmpl string, item *domain.FileItem) string {
	if tmpl == "" {
		tmpl = "🎬 <b>{title}</b>\n📁 <code>{file_name}</code>\n⚡ <i>Auto-Uploaded</i>"
	}

	sizeMB := fmt.Sprintf("%.2f MB", float64(item.SizeBytes)/(1024*1024))
	durStr := fmt.Sprintf("%02d:%02d", item.DurationSec/60, item.DurationSec%60)

	res := strings.ReplaceAll(tmpl, "{title}", item.Title)
	res = strings.ReplaceAll(res, "{serial_no}", item.SerialNo)
	res = strings.ReplaceAll(res, "{file_name}", item.FileName)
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
