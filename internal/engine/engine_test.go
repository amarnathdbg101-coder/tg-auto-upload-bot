package engine

import (
	"context"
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
			task := newActiveTask("task", domain.UploadTaskConfig{}, nil, nil, cancel, 0)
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
