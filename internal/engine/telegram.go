package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"telegram_uploader_backend/internal/domain"
)

const (
	defaultTelegramAPIBase = "https://api.telegram.org"
	// 8 MB pooled streaming buffer: halves syscall overhead again while staying <2% of a 1 GB RAM VPS.
	streamCopyBufferSize = 8 * 1024 * 1024
	// 512 KB buffered multipart writer reduces unbuffered io.Pipe ping-pong on headers/boundaries.
	pipeWriteBufferSize = 512 * 1024
)

var (
	telegramAPIBase    = defaultTelegramAPIBase
	telegramLocalFiles = false

	// Pooled 8 MB buffers avoid repeated allocations and GC spikes on a 1 GB RAM / 1 CPU VPS.
	copyBufPool = sync.Pool{
		New: func() any {
			buf := make([]byte, streamCopyBufferSize)
			return &buf
		},
	}

	// Tuned HTTP client reusing keep-alive connections with large socket buffers for max sequential speed.
	telegramHTTPClient = &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   30 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:          16,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
			WriteBufferSize:       1024 * 1024, // 1 MB socket write buffer for full-pipe uploads
			ReadBufferSize:        512 * 1024,
			DisableCompression:    true, // Avoid wasting CPU trying to gzip already-compressed media.
		},
	}
)

// CopyStream copies from src to dst using a pooled 4 MB buffer for high throughput with low RAM usage.
func CopyStream(dst io.Writer, src io.Reader) (int64, error) {
	bufPtr := copyBufPool.Get().(*[]byte)
	defer copyBufPool.Put(bufPtr)
	return io.CopyBuffer(dst, src, *bufPtr)
}

// SetTelegramAPIBase overrides the Telegram Bot API endpoint.
// Point this at a self-hosted telegram-bot-api server (e.g. "http://127.0.0.1:8081")
// to unlock the full 2 GB file upload limit instead of the public 50 MB limit.
func SetTelegramAPIBase(base string) {
	trimmed := strings.TrimRight(strings.TrimSpace(base), "/")
	if trimmed == "" {
		telegramAPIBase = defaultTelegramAPIBase
		return
	}
	telegramAPIBase = trimmed
}

// GetTelegramAPIBase returns the active Telegram Bot API base URL.
func GetTelegramAPIBase() string {
	return telegramAPIBase
}

// SetTelegramLocalFiles enables zero-copy file:// URI uploads for a self-hosted
// telegram-bot-api server running with --local on the same VPS disk.
func SetTelegramLocalFiles(enabled bool) {
	telegramLocalFiles = enabled
}

// GetTelegramLocalFiles reports whether zero-copy local file:// uploads are enabled.
func GetTelegramLocalFiles() bool {
	return telegramLocalFiles
}

// floodWaitError represents a Telegram Bot API HTTP 429 rate-limit error
// with the exact retry_after duration in seconds.
type floodWaitError struct {
	RetryAfter int
	Message    string
}

func (e *floodWaitError) Error() string {
	return e.Message
}

// UploadSingleFile uploads one file to Telegram with HTTP 429 flood-wait retries.
// Used by the streaming POST /api/upload/file endpoint for phone-to-VPS uploads.
func UploadSingleFile(ctx context.Context, token, chatID string, item domain.FileItem, caption string) (int64, error) {
	const maxErrorAttempts = 3
	const maxFloodWaits = 5
	floodWaits := 0

	for attempt := 1; attempt <= maxErrorAttempts; {
		msgID, err := uploadTelegramFile(ctx, telegramHTTPClient, GetTelegramAPIBase(), token, chatID, item, caption)
		if err == nil {
			return msgID, nil
		}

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
			continue
		}
		return 0, err
	}
	return 0, fmt.Errorf("upload failed after %d attempts", maxErrorAttempts)
}

// sanitizeUploadFileName returns only the base file name across both Windows (\)
// and Unix (/) separators so Telegram always receives the clean real filename.
func sanitizeUploadFileName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	// Replace backslashes so filepath.Base works properly on Linux VPS for Windows paths.
	normalized := strings.ReplaceAll(trimmed, "\\", "/")
	name := filepath.Base(normalized)
	if name == "." || name == "/" || name == string(filepath.Separator) {
		return ""
	}
	return name
}

func uploadTelegramFile(ctx context.Context, client *http.Client, apiBase, token, chatID string, item domain.FileItem, caption string) (int64, error) {
	// Only videos use sendVideo (for inline streaming + metadata).
	// Images, zip, txt, pdf, and all other files MUST use sendDocument:
	// Telegram's sendPhoto aggressively re-compresses & downscales images, making text unreadable.
	method, field := "sendDocument", "document"
	if item.FileType == "video" {
		method, field = "sendVideo", "video"
	}

	uploadName := sanitizeUploadFileName(item.FileName)
	if uploadName == "" {
		uploadName = sanitizeUploadFileName(item.FilePath)
	}
	if uploadName == "" {
		uploadName = "file"
	}

	useLocalFile := telegramLocalFiles && apiBase == GetTelegramAPIBase()
	var file *os.File
	if !useLocalFile {
		var err error
		file, err = os.Open(item.FilePath)
		if err != nil {
			return 0, fmt.Errorf("open upload file: %w", err)
		}
		defer file.Close()
	}

	reader, writer := io.Pipe()
	bufferedWriter := bufio.NewWriterSize(writer, pipeWriteBufferSize)
	form := multipart.NewWriter(bufferedWriter)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(apiBase, "/")+"/bot"+token+"/"+method, reader)
	if err != nil {
		_ = reader.Close()
		_ = writer.Close()
		return 0, fmt.Errorf("create Telegram upload request: %w", err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())

	writeDone := make(chan error, 1)
	go func() {
		writeErr := form.WriteField("chat_id", chatID)
		if writeErr == nil && caption != "" {
			writeErr = form.WriteField("caption", caption)
			if writeErr == nil {
				writeErr = form.WriteField("parse_mode", "HTML")
			}
		}
		if writeErr == nil && method == "sendVideo" && item.DurationSec > 0 {
			writeErr = form.WriteField("duration", strconv.Itoa(item.DurationSec))
		}
		if writeErr == nil && method == "sendVideo" && item.Width > 0 {
			writeErr = form.WriteField("width", strconv.Itoa(item.Width))
		}
		if writeErr == nil && method == "sendVideo" && item.Height > 0 {
			writeErr = form.WriteField("height", strconv.Itoa(item.Height))
		}
		if writeErr == nil {
			if useLocalFile {
				// Zero-copy handoff to local telegram-bot-api (--local) using file:// URI.
				absPath, absErr := filepath.Abs(item.FilePath)
				if absErr != nil {
					writeErr = fmt.Errorf("resolve local file path: %w", absErr)
				} else {
					fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(absPath)}).String()
					writeErr = form.WriteField(field, fileURL)
				}
			} else {
				writeErr = writeMultipartFile(form, field, file, uploadName)
			}
		}
		if writeErr == nil && method == "sendVideo" && item.ThumbnailPath != "" {
			if useLocalFile {
				absThumb, absErr := filepath.Abs(item.ThumbnailPath)
				if absErr != nil {
					writeErr = fmt.Errorf("resolve local thumbnail path: %w", absErr)
				} else {
					thumbURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(absThumb)}).String()
					writeErr = form.WriteField("thumbnail", thumbURL)
				}
			} else {
				var thumbnail *os.File
				thumbnail, writeErr = os.Open(item.ThumbnailPath)
				if writeErr == nil {
					writeErr = writeMultipartFile(form, "thumbnail", thumbnail, filepath.Base(thumbnail.Name()))
					if closeErr := thumbnail.Close(); writeErr == nil {
						writeErr = closeErr
					}
				}
			}
		}
		if closeErr := form.Close(); writeErr == nil {
			writeErr = closeErr
		}
		if flushErr := bufferedWriter.Flush(); writeErr == nil {
			writeErr = flushErr
		}
		_ = writer.CloseWithError(writeErr)
		writeDone <- writeErr
	}()

	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		_ = reader.CloseWithError(err)
		<-writeDone
		return 0, fmt.Errorf("send Telegram upload request: %w", err)
	}
	defer resp.Body.Close()

	if err := <-writeDone; err != nil {
		return 0, fmt.Errorf("write Telegram upload request: %w", err)
	}

	var result struct {
		OK          bool   `json:"ok"`
		ErrorCode   int    `json:"error_code"`
		Description string `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
		Result struct {
			MessageID int64 `json:"message_id"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return 0, fmt.Errorf("decode Telegram upload response: %w", err)
	}
	if resp.StatusCode == http.StatusTooManyRequests || result.ErrorCode == http.StatusTooManyRequests {
		waitSec := result.Parameters.RetryAfter
		if waitSec <= 0 {
			waitSec = 30
		}
		return 0, &floodWaitError{
			RetryAfter: waitSec,
			Message:    fmt.Sprintf("Telegram rate limit (retry after %ds): %s", waitSec, result.Description),
		}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices || !result.OK {
		return 0, fmt.Errorf("Telegram upload failed (HTTP %d): %s", resp.StatusCode, result.Description)
	}
	if result.Result.MessageID == 0 {
		return 0, fmt.Errorf("Telegram upload response did not include a message ID")
	}
	return result.Result.MessageID, nil
}

func writeMultipartFile(form *multipart.Writer, field string, file *os.File, displayName string) error {
	name := sanitizeUploadFileName(displayName)
	if name == "" {
		name = sanitizeUploadFileName(file.Name())
	}
	if name == "" {
		name = "file"
	}
	part, err := form.CreateFormFile(field, name)
	if err != nil {
		return err
	}
	if _, err := CopyStream(part, file); err != nil {
		return fmt.Errorf("copy %s: %w", field, err)
	}
	return nil
}
