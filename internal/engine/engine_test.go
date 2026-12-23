package engine

import (
	"context"
	"encoding/json"
	"errors"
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

func TestUploadTaskConfigBotTokenUnmarshalAndRedact(t *testing.T) {
	raw := `{"bot_token":"12345:SECRET-TOKEN","channel_id":"@ch","folder_path":"/tmp"}`
	var cfg domain.UploadTaskConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if got := cfg.BotToken.Reveal(); got != "12345:SECRET-TOKEN" {
		t.Fatalf("Reveal() = %q, want %q", got, "12345:SECRET-TOKEN")
	}
	out, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	if strings.Contains(string(out), "12345:SECRET-TOKEN") {
		t.Fatalf("marshaled JSON leaked bot token: %s", string(out))
	}
}

func TestUploadTelegramFileFloodWaitUsesRetryAfter(t *testing.T) {
	dir := t.TempDir()
	docPath := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(docPath, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = fmt.Fprint(w, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 12","parameters":{"retry_after":12}}`)
	}))
	defer server.Close()

	_, err := uploadTelegramFile(context.Background(), server.Client(), server.URL, "tok", "@ch", domain.FileItem{
		FileType: "document",
		FilePath: docPath,
	}, "hi")
	if err == nil {
		t.Fatal("expected floodWaitError, got nil")
	}
	var fwErr *floodWaitError
	if !errors.As(err, &fwErr) {
		t.Fatalf("expected *floodWaitError, got %T: %v", err, err)
	}
	if fwErr.RetryAfter != 12 {
		t.Fatalf("RetryAfter = %d, want 12", fwErr.RetryAfter)
	}
}

func TestFormatCaptionEscapesHTML(t *testing.T) {
	eng := NewEngine(nil)
	item := &domain.FileItem{
		Title:    "C++ & Go <Basics>",
		SerialNo: "01",
		FileName: "a&b<1>.mp4",
	}
	res := eng.formatCaption("<b>{title}</b> <code>{file_name}</code>", item)
	if !strings.Contains(res, "C++ &amp; Go &lt;Basics&gt;") {
		t.Fatalf("title not HTML-escaped: %s", res)
	}
	if !strings.Contains(res, "a&amp;b&lt;1&gt;.mp4") {
		t.Fatalf("file_name not HTML-escaped: %s", res)
	}
}

func TestUploadTelegramFilePreservesOriginalQualityAndFilename(t *testing.T) {
	tests := []struct {
		name        string
		tempName    string
		displayName string
		fileType    string
		payload     string
	}{
		{
			name:        "image sent uncompressed as document",
			tempName:    "tg_upload_123456.png",
			displayName: "notes_screenshot.png",
			fileType:    "image",
			payload:     "raw-lossless-png-bytes",
		},
		{
			name:        "zip preserves real filename",
			tempName:    "tg_upload_999999.zip",
			displayName: "course_resources.zip",
			fileType:    "document",
			payload:     "PK-zip-bytes",
		},
		{
			name:        "txt preserves real filename even when temp has no extension",
			tempName:    "tg_upload_888888",
			displayName: "lecture_notes.txt",
			fileType:    "document",
			payload:     "hello plain text",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tmpPath := filepath.Join(dir, tt.tempName)
			if err := os.WriteFile(tmpPath, []byte(tt.payload), 0600); err != nil {
				t.Fatal(err)
			}

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/bottest-token/sendDocument" {
					t.Errorf("request path = %q, want /bottest-token/sendDocument", r.URL.Path)
				}
				if err := r.ParseMultipartForm(1 << 20); err != nil {
					t.Errorf("parse multipart: %v", err)
					http.Error(w, "bad form", http.StatusBadRequest)
					return
				}
				files := r.MultipartForm.File["document"]
				if len(files) != 1 {
					t.Errorf("document count = %d, want 1", len(files))
					return
				}
				if files[0].Filename != tt.displayName {
					t.Errorf("uploaded filename = %q, want %q", files[0].Filename, tt.displayName)
				}
				f, err := files[0].Open()
				if err != nil {
					t.Errorf("open uploaded file: %v", err)
					return
				}
				data, err := io.ReadAll(f)
				_ = f.Close()
				if err != nil {
					t.Errorf("read uploaded file: %v", err)
				} else if string(data) != tt.payload {
					t.Errorf("uploaded payload = %q, want %q", string(data), tt.payload)
				}
				_, _ = fmt.Fprint(w, `{"ok":true,"result":{"message_id":456}}`)
			}))
			defer srv.Close()

			msgID, err := uploadTelegramFile(context.Background(), srv.Client(), srv.URL, "test-token", "@channel", domain.FileItem{
				FileType: tt.fileType,
				FilePath: tmpPath,
				FileName: tt.displayName,
			}, "")
			if err != nil {
				t.Fatalf("uploadTelegramFile() error = %v", err)
			}
			if msgID != 456 {
				t.Fatalf("message ID = %d, want 456", msgID)
			}
		})
	}
}

func TestSanitizeUploadFileName(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{raw: `C:\Users\amarn\Downloads\notes.zip`, want: "notes.zip"},
		{raw: "/storage/emulated/0/Download/lecture 01.mp4", want: "lecture 01.mp4"},
		{raw: "  photo.png  ", want: "photo.png"},
		{raw: "", want: ""},
		{raw: ".", want: ""},
	}
	for _, tt := range tests {
		if got := sanitizeUploadFileName(tt.raw); got != tt.want {
			t.Errorf("sanitizeUploadFileName(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}
