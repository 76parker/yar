package transcriptionservice

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"yar/internal/domain"
)

var (
	ErrInvalidUserID   = errors.New("user_id must be non-empty and at most 256 bytes")
	ErrInvalidFileSize = errors.New("file is empty or exceeds the size limit")
	ErrUnsupportedFile = errors.New("unsupported file format")
	ErrEmptyQuestion   = errors.New("question is empty")
)

type Repository interface {
	Register(context.Context, string) error
	Create(context.Context, string, string, []byte) (int64, error)
	Get(context.Context, string, int64) (domain.Meeting, error)
	List(context.Context, string, string) ([]domain.MeetingPreview, error)
	Retry(context.Context, string, int64) error
}
type Speech interface {
	Transcribe(context.Context, string, []byte) (string, error)
}
type LLM interface {
	Summarize(context.Context, string) (string, error)
	Answer(context.Context, string, string) (string, error)
}
type Log interface {
	Info(string, ...any)
	Error(string, ...any)
}
type Service struct {
	Repo         Repository
	LLM          LLM
	Timeout      time.Duration
	MaxFileBytes int64
	Log          Log
}

func (s *Service) Register(ctx context.Context, u string) error {
	if strings.TrimSpace(u) == "" || len(u) > 256 {
		return ErrInvalidUserID
	}
	if e := s.Repo.Register(ctx, u); e != nil {
		return fmt.Errorf("register user: %w", e)
	}
	s.Log.Info("user registered or found", "user_id", u)
	return nil
}
func (s *Service) Load(ctx context.Context, u, name string, data []byte) (int64, error) {
	if int64(len(data)) > s.MaxFileBytes || len(data) == 0 {
		return 0, ErrInvalidFileSize
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".wav", ".mp3", ".ogg", ".m4a":
	default:
		return 0, ErrUnsupportedFile
	}
	id, e := s.Repo.Create(ctx, u, filepath.Base(name), data)
	if e != nil {
		return 0, fmt.Errorf("create meeting and task: %w", e)
	}
	s.Log.Info("meeting and task created", "meeting_id", id)
	return id, nil
}
func (s *Service) Get(ctx context.Context, u string, id int64) (domain.Meeting, error) {
	return s.Repo.Get(ctx, u, id)
}
func (s *Service) List(ctx context.Context, u, q string) ([]domain.MeetingPreview, error) {
	return s.Repo.List(ctx, u, q)
}
func (s *Service) Retry(ctx context.Context, u string, id int64) error {
	return s.Repo.Retry(ctx, u, id)
}
func (s *Service) Chat(ctx context.Context, u string, id int64, q string) (string, error) {
	if strings.TrimSpace(q) == "" {
		return "", ErrEmptyQuestion
	}
	m, e := s.Repo.Get(ctx, u, id)
	if e != nil {
		return "", e
	}
	if m.Transcript == "" {
		return "", domain.ErrTranscriptNotReady
	}
	c, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	s.Log.Info("requesting LLM answer", "meeting_id", id)
	answer, e := s.LLM.Answer(c, m.Transcript+"\n"+m.Summary, q)
	if e != nil {
		return "", clientError("LLM", e)
	}
	return answer, nil
}
