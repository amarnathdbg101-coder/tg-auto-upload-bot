package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"telegram_uploader_backend/internal/domain"
)

const telegramAPIBase = "https://api.telegram.org"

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
		msgID, err := uploadTelegramFile(ctx, http.DefaultClient, telegramAPIBase, token, chatID, item, caption)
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

	file, err := os.Open(item.FilePath)
	if err != nil {
		return 0, fmt.Errorf("open upload file: %w", err)
	}
	defer file.Close()

	reader, writer := io.Pipe()
	form := multipart.NewWriter(writer)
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
			writeErr = writeMultipartFile(form, field, file, uploadName)
		}
		if writeErr == nil && method == "sendVideo" && item.ThumbnailPath != "" {
			var thumbnail *os.File
			thumbnail, writeErr = os.Open(item.ThumbnailPath)
			if writeErr == nil {
				writeErr = writeMultipartFile(form, "thumbnail", thumbnail, filepath.Base(thumbnail.Name()))
				if closeErr := thumbnail.Close(); writeErr == nil {
					writeErr = closeErr
				}
			}
		}
		if closeErr := form.Close(); writeErr == nil {
			writeErr = closeErr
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
	if _, err := io.Copy(part, file); err != nil {
		return fmt.Errorf("copy %s: %w", field, err)
	}
	return nil
}
