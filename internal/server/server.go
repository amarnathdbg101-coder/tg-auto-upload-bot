package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"

	"github.com/amarnathdbg101-coder/gox/httpx"

	"telegram_uploader_backend/internal/domain"
	"telegram_uploader_backend/internal/engine"
	"telegram_uploader_backend/internal/inspector"
)

// Server handles REST and SSE endpoints for Flutter App.
type Server struct {
	eng *engine.Engine
}

// NewServer creates a new Server instance.
func NewServer(eng *engine.Engine) *Server {
	return &Server{eng: eng}
}

// RegisterRoutes registers endpoints on mux.
func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/folders", s.handleListFolders)
	mux.HandleFunc("POST /api/files/scan", s.handleScanFiles)
	mux.HandleFunc("POST /api/upload/start", s.handleStartUpload)
	mux.HandleFunc("POST /api/upload/pause", s.handlePauseUpload)
	mux.HandleFunc("POST /api/upload/resume", s.handleResumeUpload)
	mux.HandleFunc("POST /api/upload/cancel", s.handleCancelUpload)
	mux.HandleFunc("GET /api/upload/progress", s.handleProgressSSE)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok", "service": "telegram_uploader_backend"})
}

func (s *Server) handleListFolders(w http.ResponseWriter, r *http.Request) {
	requestedPath := r.URL.Query().Get("path")
	var currentPath string

	if requestedPath == "" {
		workingDir, err := os.Getwd()
		if err != nil {
			httpx.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		currentPath = workingDir
	} else {
		absolutePath, err := filepath.Abs(requestedPath)
		if err != nil {
			httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		currentPath = absolutePath
	}

	entries, err := os.ReadDir(currentPath)
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("cannot open folder %q: %v", currentPath, err)})
		return
	}

	folders := make([]map[string]string, 0)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() && name != "" && name[0] != '.' {
			folders = append(folders, map[string]string{
				"name": name,
				"path": filepath.Join(currentPath, name),
			})
		}
	}

	parentPath := filepath.Dir(currentPath)
	if parentPath == currentPath {
		parentPath = ""
	}

	roots := make([]map[string]string, 0)
	if runtime.GOOS == "windows" {
		for letter := 'C'; letter <= 'Z'; letter++ {
			drive := fmt.Sprintf("%c:\\", letter)
			if _, err := os.Stat(drive); err == nil {
				roots = append(roots, map[string]string{"name": string(letter) + ":/", "path": drive})
			}
		}
	} else {
		roots = append(roots, map[string]string{"name": "/", "path": "/"})
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"path":         currentPath,
		"parent":       parentPath,
		"folders":      folders,
		"volume_roots": roots,
	})
}

func (s *Server) handleScanFiles(w http.ResponseWriter, r *http.Request) {
	cfg, err := httpx.DecodeJSON[domain.UploadTaskConfig](w, r, 1<<20)
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	items, totalBytes, err := inspector.ScanFolder(cfg)
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	// Clean up temp thumbnails generated only for preview scans
	for i := range items {
		if items[i].ThumbnailPath != "" {
			_ = os.Remove(items[i].ThumbnailPath)
			items[i].ThumbnailPath = ""
		}
	}

	sizeMB := fmt.Sprintf("%.2f MB", float64(totalBytes)/(1024*1024))
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"total_files":      len(items),
		"total_size_bytes": totalBytes,
		"total_size_mb":    sizeMB,
		"files":            items,
	})
}

func (s *Server) handleStartUpload(w http.ResponseWriter, r *http.Request) {
	cfg, err := httpx.DecodeJSON[domain.UploadTaskConfig](w, r, 1<<20)
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	prog, err := s.eng.StartTask(cfg)
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	httpx.WriteJSON(w, http.StatusOK, prog)
}

func (s *Server) handlePauseUpload(w http.ResponseWriter, _ *http.Request) {
	if err := s.eng.PauseTask(); err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "paused"})
}

func (s *Server) handleResumeUpload(w http.ResponseWriter, _ *http.Request) {
	if err := s.eng.ResumeTask(); err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "resumed"})
}

func (s *Server) handleCancelUpload(w http.ResponseWriter, _ *http.Request) {
	if err := s.eng.CancelTask(); err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

func (s *Server) handleProgressSSE(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	ch, unsubscribe := s.eng.SubscribeProgress()
	defer unsubscribe()

	for {
		select {
		case <-r.Context().Done():
			return
		case prog, ok := <-ch:
			if !ok {
				return
			}
			b, err := json.Marshal(prog)
			if err == nil {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", string(b))
				flusher.Flush()
			}
		}
	}
}
