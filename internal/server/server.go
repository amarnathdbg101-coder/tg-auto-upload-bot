package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/amarnathdbg101-coder/gox/httpx"

	"telegram_uploader_backend/internal/domain"
	"telegram_uploader_backend/internal/engine"
	"telegram_uploader_backend/internal/inspector"
)

// Server handles REST and SSE endpoints for Flutter App.
type Server struct {
	eng      *engine.Engine
	pipeline *engine.UploadPipeline
}

// NewServer creates a new Server instance.
func NewServer(eng *engine.Engine) *Server {
	return &Server{
		eng:      eng,
		pipeline: engine.NewUploadPipeline(nil, 4),
	}
}

// SetPipeline replaces the default FIFO upload pipeline (useful for graceful shutdown in main).
func (s *Server) SetPipeline(p *engine.UploadPipeline) {
	if p != nil {
		s.pipeline = p
	}
}

// RegisterRoutes registers endpoints on mux.
func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/folders", s.handleListFolders)
	mux.HandleFunc("POST /api/files/scan", s.handleScanFiles)
	mux.HandleFunc("POST /api/upload/start", s.handleStartUpload)
	mux.HandleFunc("POST /api/upload/file", s.handleUploadSingleFile)
	mux.HandleFunc("GET /api/upload/pipeline/status", s.handlePipelineStatus)
	mux.HandleFunc("POST /api/upload/pause", s.handlePauseUpload)
	mux.HandleFunc("POST /api/upload/resume", s.handleResumeUpload)
	mux.HandleFunc("POST /api/upload/cancel", s.handleCancelUpload)
	mux.HandleFunc("GET /api/upload/progress", s.handleProgressSSE)
}

func (s *Server) handlePipelineStatus(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, s.pipeline.Status())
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

// handleUploadSingleFile streams a multipart file uploaded from a phone/device
// to a temporary disk file (keeping RAM usage low on small VPS instances),
// inspects media metadata, and forwards it to the target Telegram channel.
func (s *Server) handleUploadSingleFile(w http.ResponseWriter, r *http.Request) {
	mr, err := r.MultipartReader()
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "expected multipart/form-data request: " + err.Error()})
		return
	}

	var botToken, channelID, caption, fileName, fileType, asyncFlag, tmpPath, tmpDir string
	var fileSize int64
	defer func() {
		if tmpDir != "" {
			_ = os.RemoveAll(tmpDir)
		} else if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "read multipart part failed: " + err.Error()})
			return
		}

		name := part.FormName()
		if name == "file" {
			if part.FileName() != "" && fileName == "" {
				fileName = sanitizeBaseName(part.FileName())
			}
			// If a client sends more than one file part, clean up the previous temp directory/file.
			if tmpDir != "" {
				_ = os.RemoveAll(tmpDir)
				tmpDir = ""
				tmpPath = ""
			} else if tmpPath != "" {
				_ = os.Remove(tmpPath)
				tmpPath = ""
			}
			dir, err := os.MkdirTemp("", "tg_up_*")
			if err != nil {
				_ = part.Close()
				httpx.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "create temp upload dir failed: " + err.Error()})
				return
			}
			tmpDir = dir
			saveName := fileName
			if saveName == "" {
				saveName = "upload_file"
			}
			tmpPath = filepath.Join(tmpDir, saveName)
			tmpFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
			if err != nil {
				_ = part.Close()
				httpx.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "create temp upload file failed: " + err.Error()})
				return
			}
			// Use pooled 4 MB buffer for max streaming throughput with minimal RAM on 1 GB VPS.
			written, copyErr := engine.CopyStream(tmpFile, part)
			closeErr := tmpFile.Close()
			_ = part.Close()
			if copyErr != nil {
				httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "save uploaded file failed: " + copyErr.Error()})
				return
			}
			if closeErr != nil {
				httpx.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "close temp file failed: " + closeErr.Error()})
				return
			}
			fileSize = written
			continue
		}

		buf, readErr := io.ReadAll(io.LimitReader(part, 64<<10))
		_ = part.Close()
		if readErr != nil {
			httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "read form field failed: " + readErr.Error()})
			return
		}
		val := strings.TrimSpace(string(buf))
		switch name {
		case "bot_token":
			botToken = val
		case "channel_id":
			channelID = val
		case "caption":
			caption = string(buf)
		case "file_name":
			if val != "" {
				fileName = sanitizeBaseName(val)
			}
		case "file_type":
			fileType = strings.ToLower(val)
		case "async":
			asyncFlag = strings.ToLower(val)
		}
	}

	if botToken == "" {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bot_token is required"})
		return
	}
	if channelID == "" {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "channel_id is required"})
		return
	}
	if tmpPath == "" {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "file part is required"})
		return
	}

	if fileType == "" {
		fileType = inspector.ExtensionToType(filepath.Ext(fileName))
	}

	// If file_name arrived after the file part, rename the temp file so local file://
	// handoff (TELEGRAM_LOCAL_FILES=true) also delivers the exact real filename to Telegram.
	if fileName != "" && tmpDir != "" {
		desiredPath := filepath.Join(tmpDir, fileName)
		if desiredPath != tmpPath {
			if err := os.Rename(tmpPath, desiredPath); err == nil {
				tmpPath = desiredPath
			}
		}
	}

	item := domain.FileItem{
		FilePath:  tmpPath,
		FileName:  fileName,
		FileType:  fileType,
		SizeBytes: fileSize,
	}

	useAsyncPipeline := r.URL.Query().Get("async") == "1" || asyncFlag == "1" || asyncFlag == "true"
	if useAsyncPipeline && s.pipeline != nil {
		jobID, queueDepth, err := s.pipeline.Enqueue(r.Context(), engine.PipelineJob{
			BotToken:  botToken,
			ChannelID: channelID,
			Caption:   caption,
			Item:      item,
			TmpDir:    tmpDir,
		})
		if err != nil {
			httpx.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		// Ownership of tmpDir/tmpPath transferred to the FIFO worker; prevent defer cleanup here.
		tmpDir = ""
		tmpPath = ""

		httpx.WriteJSON(w, http.StatusAccepted, map[string]any{
			"ok":          true,
			"queued":      true,
			"job_id":      jobID,
			"queue_depth": queueDepth,
			"file_name":   fileName,
			"file_type":   fileType,
			"size_bytes":  fileSize,
		})
		return
	}

	if fileType == "video" {
		dur, wPx, hPx, thumb := inspector.InspectVideoFFmpeg(tmpPath)
		item.DurationSec = dur
		item.Width = wPx
		item.Height = hPx
		item.ThumbnailPath = thumb
		if thumb != "" {
			defer func() { _ = os.Remove(thumb) }()
		}
	} else if fileType == "image" {
		wPx, hPx := inspector.InspectImageDimensions(tmpPath)
		item.Width = wPx
		item.Height = hPx
	}

	msgID, err := engine.UploadSingleFile(r.Context(), botToken, channelID, item, caption)
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"message_id": msgID,
		"file_name":  fileName,
		"file_type":  fileType,
		"size_bytes": fileSize,
	})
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

// sanitizeBaseName strips both Unix (/) and Windows (\) directory prefixes so
// Linux servers never keep a full Windows path as the uploaded filename.
func sanitizeBaseName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	name := filepath.Base(strings.ReplaceAll(trimmed, "\\", "/"))
	if name == "." || name == "/" || name == string(filepath.Separator) {
		return ""
	}
	return name
}
