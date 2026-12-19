package engine

import (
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
