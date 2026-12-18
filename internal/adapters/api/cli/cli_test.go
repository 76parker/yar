package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"yar/internal/domain"
	"yar/internal/transcriptionservice"
)

type repo struct {
	registered []string
	meeting    domain.Meeting
}

func (r *repo) Register(_ context.Context, u string) error {
	r.registered = append(r.registered, u)
	return nil
}
func (r *repo) Create(context.Context, string, string, []byte) (int64, error) { return 9, nil }
func (r *repo) Get(_ context.Context, u string, id int64) (domain.Meeting, error) {
	if u != "alice" || id != 9 {
		return domain.Meeting{}, domain.ErrNotFound
	}
	return r.meeting, nil
}
func (r *repo) List(context.Context, string, string) ([]domain.MeetingPreview, error) {
	return []domain.MeetingPreview{{ID: r.meeting.ID, CreatedAt: r.meeting.CreatedAt, Status: r.meeting.Status}}, nil
}
func (r *repo) Retry(context.Context, string, int64) error { return domain.ErrInvalidState }

type model struct{}

var (
	ErrUnexpectedContext = errors.New("unexpected context")
)

func (model) Summarize(context.Context, string) (string, error) { return "summary", nil }
func (model) Answer(_ context.Context, ctx, q string) (string, error) {
	if !strings.Contains(ctx, "secret") || q != "что решили" {
		return "", ErrUnexpectedContext
	}
	return "ответ", nil
}

type log struct{}

func (log) Info(string, ...any)  {}
func (log) Error(string, ...any) {}

func TestCommandErrorsAreInEnglish(t *testing.T) {
	s := &transcriptionservice.Service{Repo: &repo{}, Log: log{}}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "specify --user-id"},
		{[]string{"--user-id", "alice"}, "specify a command"},
		{[]string{"--user-id", "alice", "status"}, "invalid number of arguments for command status"},
		{[]string{"--user-id", "alice", "unknown"}, "unknown command: unknown"},
		{[]string{"--user-id", "alice", "status", "invalid"}, "meeting ID must be a positive number"},
	} {
		err := Run(context.Background(), s, tc.args, &bytes.Buffer{})
		if err == nil || err.Error() != tc.want {
			t.Errorf("%v: got %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestCommands(t *testing.T) {
	r := &repo{meeting: domain.Meeting{ID: 9, Transcript: "secret", Status: "completed"}}
	s := &transcriptionservice.Service{Repo: r, LLM: model{}, Log: log{}, Timeout: time.Second, MaxFileBytes: 100}
	for _, tc := range []struct {
		args []string
		want string
		bad  bool
	}{
		{[]string{"--user-id", "alice", "start"}, "готов", false},
		{[]string{"--user-id", "alice", "chat", "9", "что", "решили"}, "ответ", false},
		{[]string{"--user-id", "bob", "get", "9"}, "", true},
		{[]string{"--user-id", "alice", "status"}, "", true},
		{[]string{"--user-id", "alice", "unknown"}, "", true},
		{[]string{"--user-id", "alice", "load", "/no/such/file.txt"}, "", true},
	} {
		var out bytes.Buffer
		e := Run(context.Background(), s, tc.args, &out)
		if (e != nil) != tc.bad || !strings.Contains(out.String(), tc.want) {
			t.Fatalf("%v: %q %v", tc.args, out.String(), e)
		}
	}
	if len(r.registered) != 4 {
		t.Fatalf("registrations %v", r.registered)
	}
}
