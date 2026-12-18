package postgres

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"

	"github.com/lib/pq"

	"yar/internal/domain"
)

var (
	ErrWorkerAlreadyRunning = errors.New("worker is already running")
)

type Store struct{ DB *sql.DB }

func Open(ctx context.Context, dsn string) (*Store, error) {
	connector, err := pq.NewConnector(dsn)
	if err != nil {
		var parseErr *url.Error
		if errors.As(err, &parseErr) {
			// A parse error can include the entire connection URL, including credentials.
			return nil, &url.Error{Op: parseErr.Op, URL: "DATABASE_URL", Err: parseErr.Err}
		}
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(12)
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}
func (s *Store) Register(ctx context.Context, u string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO users(id) VALUES($1) ON CONFLICT DO NOTHING`, u)
	return err
}
func (s *Store) Create(ctx context.Context, u, name string, data []byte) (int64, error) {
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	var id int64
	e = tx.QueryRowContext(ctx, `INSERT INTO meetings(user_id,file_name,file_data) VALUES($1,$2,$3) RETURNING id`, u, name, data).Scan(&id)
	if e != nil {
		return 0, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO tasks(meeting_id,status) VALUES($1,$2)`, id, domain.TaskStatusCreated); e != nil {
		return 0, e
	}
	return id, tx.Commit()
}

const meetingJoins = `
FROM meetings m
JOIN tasks t ON t.meeting_id = m.id
LEFT JOIN transcripts tr ON tr.meeting_id = m.id
LEFT JOIN summaries su ON su.meeting_id = m.id`

const selectMeeting = `SELECT m.id, m.created_at, t.status, t.updated_at, t.error,
       COALESCE(tr.text, ''), COALESCE(su.text, '')` + meetingJoins

func scan(row interface{ Scan(...any) error }) (domain.Meeting, error) {
	var m domain.Meeting
	e := row.Scan(&m.ID, &m.CreatedAt, &m.Status, &m.UpdatedAt, &m.Error, &m.Transcript, &m.Summary)
	if errors.Is(e, sql.ErrNoRows) {
		e = domain.ErrNotFound
	}
	return m, e
}
func (s *Store) Get(ctx context.Context, u string, id int64) (domain.Meeting, error) {
	return scan(s.DB.QueryRowContext(ctx, selectMeeting+` WHERE m.user_id=$1 AND m.id=$2`, u, id))
}
func (s *Store) List(ctx context.Context, u, query string) ([]domain.MeetingPreview, error) {
	q := `SELECT m.id, m.created_at, t.status,
       LEFT(COALESCE(NULLIF(su.text, ''), tr.text, ''), $2)` + meetingJoins + `
WHERE m.user_id = $1`
	// Fetch one extra character so the CLI knows when to append an ellipsis.
	args := []any{u, domain.MeetingPreviewLimit + 1}
	if query != "" {
		q += ` AND (tr.text ILIKE $3 ESCAPE '\' OR su.text ILIKE $3 ESCAPE '\')`
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query)
		args = append(args, "%"+esc+"%")
	}
	q += ` ORDER BY m.created_at DESC,m.id DESC`
	rows, e := s.DB.QueryContext(ctx, q, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []domain.MeetingPreview{}
	for rows.Next() {
		var m domain.MeetingPreview
		if e := rows.Scan(&m.ID, &m.CreatedAt, &m.Status, &m.Preview); e != nil {
			return nil, e
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func (s *Store) Retry(ctx context.Context, u string, id int64) error {
	res, e := s.DB.ExecContext(ctx, `UPDATE tasks t SET status=$3,error='',updated_at=now(),version=version+1 FROM meetings m WHERE t.meeting_id=m.id AND m.user_id=$1 AND m.id=$2 AND t.status=$4`, u, id, domain.TaskStatusCreated, domain.TaskStatusFailed)
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return e
	}
	if n == 0 {
		if _, e = s.Get(ctx, u, id); e != nil {
			return e
		}
		return domain.ErrInvalidState
	}
	return nil
}

// Lock holds a session advisory lock until the worker has stopped.
func (s *Store) Lock(ctx context.Context) (*sql.Conn, error) {
	c, e := s.DB.Conn(ctx)
	if e != nil {
		return nil, e
	}
	var ok bool
	e = c.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(863527341)`).Scan(&ok)
	if e != nil || !ok {
		c.Close()
		if e != nil {
			return nil, e
		}
		return nil, ErrWorkerAlreadyRunning
	}
	return c, nil
}
func (s *Store) Recover(ctx context.Context) error {
	_, e := s.DB.ExecContext(ctx, `UPDATE tasks SET status=$1,error='',version=version+1,updated_at=now() WHERE status IN ($2,$3,$4)`, domain.TaskStatusCreated, domain.TaskStatusProcessing, domain.TaskStatusTranscribed, domain.TaskStatusSummarized)
	return e
}
func (s *Store) Claim(ctx context.Context) (domain.Task, error) {
	var t domain.Task
	e := s.DB.QueryRowContext(ctx, `WITH picked AS (SELECT meeting_id FROM tasks WHERE status=$1 ORDER BY meeting_id FOR UPDATE SKIP LOCKED LIMIT 1), updated AS (UPDATE tasks t SET status=$2,version=t.version+1,updated_at=now() FROM picked p WHERE t.meeting_id=p.meeting_id RETURNING t.meeting_id,t.version) SELECT u.meeting_id,u.version,m.file_name,m.file_data FROM updated u JOIN meetings m ON m.id=u.meeting_id`, domain.TaskStatusCreated, domain.TaskStatusProcessing).Scan(&t.ID, &t.Version, &t.Name, &t.Data)
	if errors.Is(e, sql.ErrNoRows) {
		return t, domain.ErrNotFound
	}
	return t, e
}
func (s *Store) Transition(ctx context.Context, t domain.Task, from, to, text string) error {
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	res, e := tx.ExecContext(ctx, `UPDATE tasks SET status=$1,updated_at=now(),error=CASE WHEN $1=$6 THEN $2 ELSE '' END WHERE meeting_id=$3 AND version=$4 AND status=$5`, to, text, t.ID, t.Version, from, domain.TaskStatusFailed)
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return domain.ErrStaleTask
	}
	switch to {
	case domain.TaskStatusTranscribed:
		_, e = tx.ExecContext(ctx, `INSERT INTO transcripts(meeting_id,text) VALUES($1,$2) ON CONFLICT(meeting_id) DO UPDATE SET text=excluded.text`, t.ID, text)
	case domain.TaskStatusSummarized:
		_, e = tx.ExecContext(ctx, `INSERT INTO summaries(meeting_id,text) VALUES($1,$2) ON CONFLICT(meeting_id) DO UPDATE SET text=excluded.text`, t.ID, text)
	}
	if e != nil {
		return e
	}
	return tx.Commit()
}
