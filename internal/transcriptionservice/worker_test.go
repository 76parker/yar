package transcriptionservice

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"yar/internal/domain"
)

type silentLog struct{}

var (
	ErrBadTransition = errors.New("bad transition")
	ErrClaimFailed   = errors.New("claim failed")
)

func (silentLog) Info(string, ...any)  {}
func (silentLog) Error(string, ...any) {}

type fakeQueue struct {
	mu        sync.Mutex
	tasks     []domain.Task
	states    map[int64]string
	completed int
	failed    chan string
	claimErr  error
}

func (q *fakeQueue) Claim(ctx context.Context) (domain.Task, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.claimErr != nil {
		return domain.Task{}, q.claimErr
	}
	if len(q.tasks) == 0 {
		return domain.Task{}, domain.ErrNotFound
	}
	v := q.tasks[0]
	q.tasks = q.tasks[1:]
	q.states[v.ID] = domain.TaskStatusProcessing
	return v, nil
}
func (q *fakeQueue) Transition(ctx context.Context, t domain.Task, from, to, text string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.states[t.ID] != from {
		return ErrBadTransition
	}
	q.states[t.ID] = to
	if to == domain.TaskStatusCompleted {
		q.completed++
	}
	if to == domain.TaskStatusFailed {
		q.failed <- text
	}
	return nil
}

func (q *fakeQueue) status(id int64) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.states[id]
}

type testSpeech struct {
	mu          sync.Mutex
	active, max int
	delay       time.Duration
}

func (s *testSpeech) Transcribe(ctx context.Context, _ string, _ []byte) (string, error) {
	s.mu.Lock()
	s.active++
	if s.active > s.max {
		s.max = s.active
	}
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.active--; s.mu.Unlock() }()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(s.delay):
		return "текст", nil
	}
}

func (s *testSpeech) concurrency() (active, max int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active, s.max
}

type testLLM struct{}

func (testLLM) Summarize(ctx context.Context, _ string) (string, error) {
	return "выжимка", ctx.Err()
}
func (testLLM) Answer(ctx context.Context, _, _ string) (string, error) {
	return "ответ", ctx.Err()
}
func TestWorkerConcurrencyAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := &fakeQueue{states: map[int64]string{}, failed: make(chan string, 8)}
		for i := int64(1); i <= 8; i++ {
			q.tasks = append(q.tasks, domain.Task{ID: i})
		}
		sp := &testSpeech{delay: 20 * time.Millisecond}
		w := Worker{Queue: q, Speech: sp, LLM: testLLM{}, Log: silentLog{}, Workers: 2, Poll: time.Millisecond, Timeout: time.Second}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- w.Run(ctx) }()

		synctest.Wait()
		if active, _ := sp.concurrency(); active != 2 {
			t.Fatalf("active workers = %d, want 2", active)
		}
		time.Sleep(5 * sp.delay)
		synctest.Wait()
		q.mu.Lock()
		completed := q.completed
		q.mu.Unlock()
		if _, max := sp.concurrency(); completed != 8 || max != 2 {
			t.Fatalf("completed = %d, max concurrency = %d, want 8 and 2", completed, max)
		}

		cancel()
		synctest.Wait()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("worker did not stop after cancellation")
		}
	})
}

func TestWorkerTimeoutAndCancel(t *testing.T) {
	for _, name := range []string{"timeout", "cancellation"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := &fakeQueue{tasks: []domain.Task{{ID: 1}}, states: map[int64]string{}, failed: make(chan string, 1)}
				sp := &testSpeech{delay: time.Second}
				w := Worker{Queue: q, Speech: sp, LLM: testLLM{}, Log: silentLog{}, Workers: 1, Poll: time.Millisecond, Timeout: 20 * time.Millisecond}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				go func() { done <- w.Run(ctx) }()
				synctest.Wait()
				if active, _ := sp.concurrency(); active != 1 {
					t.Fatal("transcription did not start")
				}

				if name == "timeout" {
					time.Sleep(w.Timeout - time.Nanosecond)
					synctest.Wait()
					if status := q.status(1); status != domain.TaskStatusProcessing {
						t.Fatalf("status before timeout = %q", status)
					}
					time.Sleep(time.Nanosecond)
					synctest.Wait()
					select {
					case e := <-q.failed:
						if e != "speech: request timed out" {
							t.Fatalf("unexpected saved error: %q", e)
						}
					default:
						t.Fatal("no failed status")
					}
				}
				cancel()
				synctest.Wait()
				select {
				case e := <-done:
					if e != nil {
						t.Fatal(e)
					}
				default:
					t.Fatal("shutdown blocked")
				}
				if status := q.status(1); name == "cancellation" && status != domain.TaskStatusProcessing {
					t.Fatalf("status after cancellation = %q, want processing for recovery", status)
				}
			})
		})
	}
}

func TestWorkerStopsOnClaimError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := Worker{Queue: &fakeQueue{claimErr: ErrClaimFailed}, Workers: 2, Poll: time.Second}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- w.Run(ctx) }()
		synctest.Wait()
		select {
		case err := <-done:
			if !errors.Is(err, ErrClaimFailed) {
				t.Fatalf("Run() = %v, want claim error", err)
			}
		default:
			t.Fatal("worker did not stop after a claim error")
		}
	})
}
