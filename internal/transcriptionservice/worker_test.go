package transcriptionservice

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
	"yar/internal/domain"
)

type silentLog struct{}

var (
	ErrBadTransition = errors.New("bad transition")
)

func (silentLog) Info(string, ...any)  {}
func (silentLog) Error(string, ...any) {}

type fakeQueue struct {
	mu        sync.Mutex
	tasks     []domain.Task
	states    map[int64]string
	completed int
	failed    chan string
}

func (q *fakeQueue) Claim(ctx context.Context) (domain.Task, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.tasks) == 0 {
		return domain.Task{}, domain.ErrNotFound
	}
	v := q.tasks[0]
	q.tasks = q.tasks[1:]
	q.states[v.ID] = "processing"
	return v, nil
}
func (q *fakeQueue) Transition(ctx context.Context, t domain.Task, from, to, text string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.states[t.ID] != from {
		return ErrBadTransition
	}
	q.states[t.ID] = to
	if to == "completed" {
		q.completed++
	}
	if to == "failed" {
		q.failed <- text
	}
	return nil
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

type testLLM struct{}

func (testLLM) Summarize(ctx context.Context, _ string) (string, error) {
	return "выжимка", ctx.Err()
}
func (testLLM) Answer(ctx context.Context, _, _ string) (string, error) {
	return "ответ", ctx.Err()
}
func TestWorkerConcurrencyAndShutdown(t *testing.T) {
	q := &fakeQueue{states: map[int64]string{}, failed: make(chan string, 10)}
	for i := int64(1); i <= 8; i++ {
		q.tasks = append(q.tasks, domain.Task{ID: i})
	}
	sp := &testSpeech{delay: 20 * time.Millisecond}
	w := Worker{Queue: q, Speech: sp, LLM: testLLM{}, Log: silentLog{}, Workers: 2, Poll: time.Millisecond, Timeout: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	deadline := time.After(3 * time.Second)
	for {
		q.mu.Lock()
		n := q.completed
		q.mu.Unlock()
		if n == 8 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("tasks not completed")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown blocked")
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.max != 2 {
		t.Fatalf("max concurrency %d, want 2", sp.max)
	}
}
func TestWorkerTimeoutAndCancel(t *testing.T) {
	for _, cancelEarly := range []bool{false, true} {
		t.Run(fmt.Sprint(cancelEarly), func(t *testing.T) {
			q := &fakeQueue{tasks: []domain.Task{{ID: 1}}, states: map[int64]string{}, failed: make(chan string, 1)}
			sp := &testSpeech{delay: time.Second}
			w := Worker{Queue: q, Speech: sp, LLM: testLLM{}, Log: silentLog{}, Workers: 1, Poll: time.Millisecond, Timeout: 20 * time.Millisecond}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- w.Run(ctx) }()
			if cancelEarly {
				time.Sleep(5 * time.Millisecond)
				cancel()
			} else {
				select {
				case e := <-q.failed:
					if e != "speech: request timed out" {
						t.Fatalf("unexpected saved error: %q", e)
					}
				case <-time.After(time.Second):
					t.Fatal("no failed status")
				}
				cancel()
			}
			select {
			case e := <-done:
				if e != nil && !errors.Is(e, context.Canceled) {
					t.Fatal(e)
				}
			case <-time.After(time.Second):
				t.Fatal("shutdown blocked")
			}
		})
	}
}
