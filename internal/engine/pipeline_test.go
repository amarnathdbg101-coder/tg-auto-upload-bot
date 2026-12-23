package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"telegram_uploader_backend/internal/domain"
)

func TestUploadPipelinePreservesStrictFIFOOrder(t *testing.T) {
	var mu sync.Mutex
	var received []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		files := r.MultipartForm.File["document"]
		if len(files) != 1 {
			t.Errorf("expected 1 document, got %d", len(files))
			return
		}
		name := files[0].Filename
		// Make earlier files slower to prove a parallel worker would reorder them,
		// while our strict single-worker FIFO pipeline preserves exact order.
		if name == "01.txt" {
			time.Sleep(40 * time.Millisecond)
		}
		mu.Lock()
		received = append(received, name)
		mu.Unlock()
		_, _ = fmt.Fprint(w, `{"ok":true,"result":{"message_id":100}}`)
	}))
	defer srv.Close()

	prevBase := GetTelegramAPIBase()
	SetTelegramAPIBase(srv.URL)
	t.Cleanup(func() { SetTelegramAPIBase(prevBase) })

	pipeline := NewUploadPipeline(nil, 4)
	names := []string{"01.txt", "02.txt", "03.txt", "04.txt"}
	for _, name := range names {
		tmpDir := t.TempDir()
		filePath := filepath.Join(tmpDir, name)
		if err := os.WriteFile(filePath, []byte("content-"+name), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := pipeline.Enqueue(context.Background(), PipelineJob{
			BotToken:  "test-token",
			ChannelID: "@channel",
			TmpDir:    tmpDir,
			Item: domain.FileItem{
				FilePath: filePath,
				FileName: name,
				FileType: "document",
			},
		}); err != nil {
			t.Fatalf("Enqueue(%s) failed: %v", name, err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := pipeline.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}

	if len(received) != len(names) {
		t.Fatalf("received %d files (%v), want %d (%v)", len(received), received, len(names), names)
	}
	for i := range names {
		if received[i] != names[i] {
			t.Fatalf("order mismatch at index %d: got %v, want %v", i, received, names)
		}
	}

	st := pipeline.Status()
	if st.Completed != int64(len(names)) || st.Failed != 0 || st.Queued != 0 {
		t.Fatalf("unexpected pipeline status: %+v", st)
	}
}
