package engine

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"telegram_uploader_backend/internal/domain"
)

func TestFormatCaption(t *testing.T) {
	eng := NewEngine(nil)

	item := &domain.FileItem{
		Title:       "Python - 01 - Intro",
		SerialNo:    "01",
		FileName:    "lesson1.mp4",
		SizeBytes:   10 * 1024 * 1024,
		DurationSec: 125, // 02:05
	}

	tmpl := "🎬 {title}\n🔢 Serial: {serial_no}\n📦 Size: {file_size}\n⏱ Duration: {duration}"
	res := eng.formatCaption(tmpl, item)

	if !strings.Contains(res, "Python - 01 - Intro") {
		t.Errorf("title replacement failed: %s", res)
	}
	if !strings.Contains(res, "Serial: 01") {
		t.Errorf("serial replacement failed: %s", res)
	}
	if !strings.Contains(res, "10.00 MB") {
		t.Errorf("file_size replacement failed: %s", res)
	}
	if !strings.Contains(res, "02:05") {
		t.Errorf("duration replacement failed: %s", res)
	}
}

func TestUploadTelegramFileStreamsVideoAndMetadata(t *testing.T) {
	dir := t.TempDir()
	videoPath := filepath.Join(dir, "lesson.mp4")
	thumbnailPath := filepath.Join(dir, "lesson.jpg")
	if err := os.WriteFile(videoPath, []byte("video-data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(thumbnailPath, []byte("thumbnail-data"), 0600); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bottest-token/sendVideo" {
			t.Errorf("request path = %q", r.URL.Path)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse multipart form: %v", err)
			http.Error(w, "bad multipart form", http.StatusBadRequest)
			return
		}
		for key, want := range map[string]string{
			"chat_id":    "@channel",
			"caption":    "<b>Lesson</b>",
			"parse_mode": "HTML",
			"duration":   "42",
			"width":      "1280",
			"height":     "720",
		} {
			if got := r.FormValue(key); got != want {
				t.Errorf("%s = %q, want %q", key, got, want)
			}
		}
		for field, want := range map[string]string{
			"video":     "video-data",
			"thumbnail": "thumbnail-data",
		} {
			files := r.MultipartForm.File[field]
			if len(files) != 1 {
				t.Errorf("%s file count = %d, want 1", field, len(files))
				continue
			}
			file, err := files[0].Open()
			if err != nil {
				t.Errorf("open %s multipart file: %v", field, err)
				continue
			}
			data, err := io.ReadAll(file)
			_ = file.Close()
			if err != nil {
				t.Errorf("read %s multipart file: %v", field, err)
			} else if string(data) != want {
				t.Errorf("%s data = %q, want %q", field, data, want)
			}
		}
		_, _ = fmt.Fprint(w, `{"ok":true,"result":{"message_id":123}}`)
	}))
	defer server.Close()

	messageID, err := uploadTelegramFile(context.Background(), server.Client(), server.URL, "test-token", "@channel", domain.FileItem{
		FileType:      "video",
		FilePath:      videoPath,
		ThumbnailPath: thumbnailPath,
		DurationSec:   42,
		Width:         1280,
		Height:        720,
	}, "<b>Lesson</b>")
	if err != nil {
		t.Fatalf("uploadTelegramFile() error = %v", err)
	}
	if messageID != 123 {
		t.Fatalf("message ID = %d, want 123", messageID)
	}
}

func TestTaskControlsUnlockEngineBeforeBroadcast(t *testing.T) {
	tests := []struct {
		name   string
		action func(*Engine) error
		want   domain.TaskStatus
	}{
		{name: "pause", action: (*Engine).PauseTask, want: domain.StatusPaused},
		{name: "resume", action: (*Engine).ResumeTask, want: domain.StatusRunning},
		{name: "cancel", action: (*Engine).CancelTask, want: domain.StatusCancelled},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eng := NewEngine(nil)
			_, cancel := context.WithCancel(context.Background())
			defer cancel()
			task := newActiveTask("task", domain.UploadTaskConfig{}, nil, cancel, 0)
			if tt.name == "resume" {
				task.status = domain.StatusPaused
				task.isPaused = true
			}
			eng.currentTask = task

			if err := tt.action(eng); err != nil {
				t.Fatalf("%s task: %v", tt.name, err)
			}
			if got := eng.GetProgress().Status; got != tt.want {
				t.Fatalf("status = %q, want %q", got, tt.want)
			}
		})
	}
}
