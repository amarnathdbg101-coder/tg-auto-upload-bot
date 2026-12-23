package inspector

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"telegram_uploader_backend/internal/domain"
	"telegram_uploader_backend/internal/sorter"
)

// ExtensionToType classifies file extension.
func ExtensionToType(ext string) string {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	switch ext {
	case "mp4", "mkv", "avi", "mov", "webm", "flv", "m4v", "3gp", "ts", "wmv", "m2ts", "ogv":
		return "video"
	case "jpg", "jpeg", "png", "webp", "gif", "bmp", "tiff", "heic", "svg":
		return "image"
	default:
		// Any other file type: csv, xlsx, pdf, zip, txt, docx, json, etc. -> document
		return "document"
	}
}

// ScanFolder scans a folder, filters out hidden files, naturally sorts them, and creates FileItems.
func ScanFolder(cfg domain.UploadTaskConfig) ([]domain.FileItem, int64, error) {
	entries, err := os.ReadDir(cfg.FolderPath)
	if err != nil {
		return nil, 0, fmt.Errorf("read directory %q failed: %w", cfg.FolderPath, err)
	}

	var rawPaths []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || strings.HasSuffix(strings.ToLower(name), ".thumb.jpg") {
			continue
		}
		rawPaths = append(rawPaths, filepath.Join(cfg.FolderPath, name))
	}

	sorter.SortFiles(rawPaths)

	if len(rawPaths) == 0 {
		return nil, 0, fmt.Errorf("no media or document files found in %q", cfg.FolderPath)
	}

	items := make([]domain.FileItem, 0, len(rawPaths))
	var totalBytes int64

	startSerial := cfg.StartSerial
	if startSerial <= 0 {
		startSerial = 1
	}
	padding := cfg.PaddingDigits
	if padding <= 0 {
		padding = 2
	}

	for i, path := range rawPaths {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}

		size := info.Size()
		totalBytes += size

		ext := filepath.Ext(path)
		fileType := ExtensionToType(ext)
		fileName := filepath.Base(path)
		baseWithoutExt := strings.TrimSuffix(fileName, ext)

		serialNo := fmt.Sprintf("%0*d", padding, startSerial+i)

		var title string
		if cfg.BaseName != "" {
			title = fmt.Sprintf("%s - %s", cfg.BaseName, serialNo)
		} else {
			title = fmt.Sprintf("%s - %s", serialNo, baseWithoutExt)
		}

		item := domain.FileItem{
			Index:     i + 1,
			SerialNo:  serialNo,
			Title:     title,
			FilePath:  path,
			FileName:  fileName,
			FileType:  fileType,
			SizeBytes: size,
			Status:    domain.FilePending,
		}

		// Inspect video or image dimensions/duration
		if fileType == "video" {
			dur, w, h, thumb := InspectVideoFFmpeg(path)
			item.DurationSec = dur
			item.Width = w
			item.Height = h
			item.ThumbnailPath = thumb
		} else if fileType == "image" {
			w, h := InspectImageDimensions(path)
			item.Width = w
			item.Height = h
		}

		items = append(items, item)
	}

	return items, totalBytes, nil
}

// InspectVideoFFmpeg extracts duration, width, height, and thumbnail frame if ffmpeg is installed.
func InspectVideoFFmpeg(videoPath string) (durationSec int, width int, height int, thumbPath string) {
	// 1. Try ffprobe for metadata (primary video stream only)
	cmd := exec.Command("ffprobe",
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "format=duration:stream=width,height",
		"-of", "csv=p=0",
		videoPath,
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err == nil {
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		for _, line := range lines {
			parts := strings.Split(line, ",")
			if len(parts) >= 2 {
				w, _ := strconv.Atoi(parts[0])
				h, _ := strconv.Atoi(parts[1])
				if w > 0 && h > 0 {
					width, height = w, h
				}
			} else if len(parts) == 1 {
				if d, err := strconv.ParseFloat(parts[0], 64); err == nil && d > 0 {
					durationSec = int(d)
				}
			}
		}
	}

	// If ffprobe didn't report dimensions, leave width/height as 0 so Telegram
	// auto-detects the real aspect ratio (avoids squishing portrait videos into 1280x720).

	// 2. Generate video thumbnail frame in OS temp dir (never pollute source folder)
	tmpFile, err := os.CreateTemp("", "tg_thumb_*.jpg")
	if err == nil {
		thumbFile := tmpFile.Name()
		_ = tmpFile.Close()
		thumbCmd := exec.Command("ffmpeg",
			"-y",
			"-ss", "00:00:01",
			"-i", videoPath,
			"-vframes", "1",
			"-q:v", "2",
			thumbFile,
		)
		if err := thumbCmd.Run(); err == nil {
			if info, err := os.Stat(thumbFile); err == nil && info.Size() > 0 {
				thumbPath = thumbFile
			} else {
				_ = os.Remove(thumbFile)
			}
		} else {
			_ = os.Remove(thumbFile)
		}
	}

	return durationSec, width, height, thumbPath
}

// InspectImageDimensions extracts width and height for image files.
func InspectImageDimensions(imagePath string) (width int, height int) {
	f, err := os.Open(imagePath)
	if err != nil {
		return 0, 0
	}
	defer f.Close()

	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}
