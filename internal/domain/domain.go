package domain

import (
	"errors"
	"time"
)

const (
	TaskStatusCreated     = "created"
	TaskStatusProcessing  = "processing"
	TaskStatusTranscribed = "transcribed"
	TaskStatusSummarized  = "summarized"
	TaskStatusCompleted   = "completed"
	TaskStatusFailed      = "failed"
)

const MeetingPreviewLimit = 180

var (
	ErrNotFound                   = errors.New("meeting not found")
	ErrInvalidState               = errors.New("operation is not allowed in the current state")
	ErrStaleTask                  = errors.New("task is no longer owned by this worker")
	ErrTranscriptNotReady         = errors.New("transcript is not available yet")
	ErrClientUnauthorized         = errors.New("provider authentication failed")
	ErrClientRateLimited          = errors.New("provider rate limit exceeded")
	ErrClientInsufficientCredits  = errors.New("insufficient provider credits or spending limit reached")
	ErrClientModelUnavailable     = errors.New("model is unavailable from the provider")
	ErrClientInvalidRequest       = errors.New("provider rejected the request; check the input length")
	ErrClientUntrustedCertificate = errors.New("provider certificate verification failed; check trusted certificate settings")
)

type Meeting struct {
	ID         int64
	CreatedAt  time.Time
	Status     string
	UpdatedAt  time.Time
	Error      string
	Transcript string
	Summary    string
}

type MeetingPreview struct {
	ID        int64
	CreatedAt time.Time
	Status    string
	Preview   string
}

type Task struct {
	ID      int64
	Version int64
	Name    string
	Data    []byte
}
