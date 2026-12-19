package domain

import (
	"time"

	"github.com/amarnathdbg101-coder/gox/envx"
)

// TaskStatus defines the lifecycle status of an upload job.
type TaskStatus string

const (
	StatusIdle      TaskStatus = "idle"
	StatusRunning   TaskStatus = "running"
	StatusPaused    TaskStatus = "paused"
	StatusCompleted TaskStatus = "completed"
	StatusCancelled TaskStatus = "cancelled"
	StatusFailed    TaskStatus = "failed"
)

// FileStatus defines the status of an individual file item.
type FileStatus string

const (
	FilePending   FileStatus = "pending"
	FileUploading FileStatus = "uploading"
	FileCompleted FileStatus = "completed"
	FileFailed    FileStatus = "failed"
)

// UploadTaskConfig holds the setup configuration passed from Flutter UI before starting.
type UploadTaskConfig struct {
	BotToken        envx.Secret `json:"bot_token"`
	ChannelID       string      `json:"channel_id"`       // e.g. "-1001234567890" or "@channel"
	BaseName        string      `json:"base_name"`        // e.g. "Python Course"
	StartSerial     int         `json:"start_serial"`     // e.g. 1
	PaddingDigits   int         `json:"padding_digits"`   // e.g. 2 -> "01", "02"
	DelaySeconds    int         `json:"delay_seconds"`    // default 10 seconds
	CaptionTemplate string      `json:"caption_template"` // e.g. "🎥 {title}\n📁 {file_name}\n⚡ Auto Uploaded"
	FolderPath      string      `json:"folder_path"`      // e.g. "/sdcard/Download/python_course"
}

// FileItem represents a single video/image/document file in the batch.
type FileItem struct {
	Index         int        `json:"index"`
	SerialNo      string     `json:"serial_no"`      // e.g. "01"
	Title         string     `json:"title"`          // e.g. "Python Course - 01 - Intro"
	FilePath      string     `json:"file_path"`
	FileName      string     `json:"file_name"`
	FileType      string     `json:"file_type"`      // "video", "image", "document"
	SizeBytes     int64      `json:"size_bytes"`
	DurationSec   int        `json:"duration_sec"`   // video duration
	Width         int        `json:"width"`          // video/image width
	Height        int        `json:"height"`         // video/image height
	ThumbnailPath string     `json:"thumbnail_path"` // generated video thumbnail frame
	Status        FileStatus `json:"status"`
	ErrorMsg      string     `json:"error_msg,omitempty"`
	TelegramMsgID int64      `json:"telegram_msg_id,omitempty"`
}

// TaskProgress represents real-time progress broadcasted via SSE/WebSocket to Flutter UI.
type TaskProgress struct {
	TaskID            string     `json:"task_id"`
	Status            TaskStatus `json:"status"`
	TotalFiles        int        `json:"total_files"`
	CompletedFiles    int        `json:"completed_files"`
	FailedFiles       int        `json:"failed_files"`
	CurrentFile       string     `json:"current_file"`
	CurrentFileIndex  int        `json:"current_file_index"`
	CurrentFileSerial string     `json:"current_file_serial"`
	ProgressPercent   float64    `json:"progress_percent"`
	TotalSizeBytes    int64      `json:"total_size_bytes"`
	UploadedSizeBytes int64      `json:"uploaded_size_bytes"`
	DelaySeconds      int        `json:"delay_seconds"`
	NextUploadInSec   int        `json:"next_upload_in_sec,omitempty"`
	Files             []FileItem `json:"files,omitempty"`
	UpdatedAt         time.Time  `json:"updated_at"`
}
