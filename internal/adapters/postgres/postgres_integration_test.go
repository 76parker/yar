package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	_ "github.com/lib/pq"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"yar/internal/adapters/postgres"
	"yar/internal/domain"
)

func TestIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	ctx := context.Background()
	admin, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close()
	schema := fmt.Sprintf("yar_test_%d", time.Now().UnixNano())
	if _, e = admin.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS pg_trgm`); e != nil {
		t.Fatal(e)
	}
	if _, e = admin.ExecContext(ctx, `CREATE SCHEMA `+schema); e != nil {
		t.Fatal(e)
	}
	defer admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
	u, e := url.Parse(dsn)
	if e != nil {
		t.Fatal(e)
	}
	query := u.Query()
	query.Set("search_path", schema+",public")
	u.RawQuery = query.Encode()
	s, e := postgres.Open(ctx, u.String())
	if e != nil {
		t.Fatal(e)
	}
	defer s.DB.Close()
	migration, e := os.ReadFile(filepath.Join("..", "..", "..", "migrations", "000001_initial.up.sql"))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.DB.ExecContext(ctx, string(migration)); e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{"alice", "bob"} {
		if e = s.Register(ctx, id); e != nil {
			t.Fatal(e)
		}
	}
	id, e := s.Create(ctx, "alice", "a.txt", []byte("данные"))
	if e != nil {
		t.Fatal(e)
	}
	// The database constraint must accept every status defined by the domain.
	for _, status := range []string{
		domain.TaskStatusCreated,
		domain.TaskStatusProcessing,
		domain.TaskStatusTranscribed,
		domain.TaskStatusSummarized,
		domain.TaskStatusCompleted,
		domain.TaskStatusFailed,
	} {
		if _, e = s.DB.ExecContext(ctx, `UPDATE tasks SET status=$1 WHERE meeting_id=$2`, status, id); e != nil {
			t.Fatalf("status %q rejected by database: %v", status, e)
		}
	}
	if _, e = s.DB.ExecContext(ctx, `UPDATE tasks SET status=$1 WHERE meeting_id=$2`, "invalid", id); e == nil {
		t.Fatal("expected invalid status to be rejected")
	}
	if _, e = s.DB.ExecContext(ctx, `UPDATE tasks SET status=$1 WHERE meeting_id=$2`, domain.TaskStatusCreated, id); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Get(ctx, "bob", id); !errors.Is(e, domain.ErrNotFound) {
		t.Fatalf("access: %v", e)
	}
	if _, e = s.List(ctx, "bob", "данные"); e != nil {
		t.Fatal(e)
	}
	task, e := s.Claim(ctx)
	if e != nil || task.ID != id {
		t.Fatalf("claim: %+v %v", task, e)
	}
	// A failed transcript insert must roll back the status update in the same transaction.
	if _, e = s.DB.ExecContext(ctx, `ALTER TABLE transcripts ADD CONSTRAINT reject_transcript CHECK (text <> 'reject')`); e != nil {
		t.Fatal(e)
	}
	if e = s.Transition(ctx, task, "processing", "transcribed", "reject"); e == nil {
		t.Fatal("expected constraint error")
	}
	current, e := s.Get(ctx, "alice", id)
	if e != nil || current.Status != "processing" || current.Transcript != "" {
		t.Fatalf("transaction rollback: %+v %v", current, e)
	}
	if _, e = s.DB.ExecContext(ctx, `ALTER TABLE transcripts DROP CONSTRAINT reject_transcript`); e != nil {
		t.Fatal(e)
	}
	previewPrefix := strings.Repeat("я", domain.MeetingPreviewLimit+1)
	transcript := previewPrefix + " Встреча про 100% и проект"
	if e = s.Transition(ctx, task, "processing", "transcribed", transcript); e != nil {
		t.Fatal(e)
	}
	found, e := s.List(ctx, "alice", "100%")
	if e != nil || len(found) != 1 || found[0].Preview != previewPrefix {
		t.Fatalf("search beyond the transcript preview: %v %v", found, e)
	}
	if e = s.Transition(ctx, task, "transcribed", "summarized", "План проекта"); e != nil {
		t.Fatal(e)
	}
	if e = s.Transition(ctx, task, "summarized", "completed", ""); e != nil {
		t.Fatal(e)
	}
	for _, q := range []string{"100%", "проект", "ПЛАН"} {
		m, e := s.List(ctx, "alice", q)
		if e != nil || len(m) != 1 || m[0].Preview != "План проекта" {
			t.Fatalf("search %q: %v %v", q, m, e)
		}
	}
	current, e = s.Get(ctx, "alice", id)
	if e != nil || current.Transcript != transcript {
		t.Fatalf("get did not return the full transcript: %v", e)
	}
	if e = s.Retry(ctx, "alice", id); !errors.Is(e, domain.ErrInvalidState) {
		t.Fatalf("completed retry: %v", e)
	}
	id2, e := s.Create(ctx, "alice", "bad.txt", []byte("bad"))
	if e != nil {
		t.Fatal(e)
	}
	task, e = s.Claim(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Transition(ctx, task, "processing", "failed", "speech unavailable"); e != nil {
		t.Fatal(e)
	}
	m, e := s.Get(ctx, "alice", id2)
	if e != nil || m.Error != "speech unavailable" || m.Status != "failed" {
		t.Fatalf("failed: %+v %v", m, e)
	}
	if e = s.Retry(ctx, "bob", id2); !errors.Is(e, domain.ErrNotFound) {
		t.Fatal(e)
	}
	if e = s.Retry(ctx, "alice", id2); e != nil {
		t.Fatal(e)
	}
	old, e := s.Claim(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Recover(ctx); e != nil {
		t.Fatal(e)
	}
	if e = s.Transition(ctx, old, "processing", "failed", "stale"); !errors.Is(e, domain.ErrStaleTask) {
		t.Fatalf("stale task: %v", e)
	}
	if _, e = s.Claim(ctx); e != nil {
		t.Fatal(e)
	}
	// Foreign-key failure rolls back the meeting insert as well as task creation.
	if _, e = s.Create(ctx, "missing", "bad.txt", []byte("x")); e == nil {
		t.Fatal("expected foreign key error")
	}
}
