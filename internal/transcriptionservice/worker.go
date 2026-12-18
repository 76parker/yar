package transcriptionservice

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/sync/errgroup"

	"yar/internal/domain"
)

type Queue interface {
	Claim(context.Context) (domain.Task, error)
	Transition(context.Context, domain.Task, string, string, string) error
}
type Worker struct {
	Queue         Queue
	Speech        Speech
	LLM           LLM
	LLMModel      string
	Log           Log
	Workers       int
	Poll, Timeout time.Duration
}

func (w *Worker) Run(ctx context.Context) error {
	group, ctx := errgroup.WithContext(ctx)
	signals := make(chan struct{}, w.Workers)
	for i := 0; i < w.Workers; i++ {
		group.Go(func() error {
			for {
				select {
				case <-ctx.Done():
					return nil
				case <-signals:
				}
				if ctx.Err() != nil {
					return nil
				}
				task, err := w.Queue.Claim(ctx)
				if errors.Is(err, domain.ErrNotFound) {
					continue
				}
				if err != nil {
					if ctx.Err() != nil {
						return nil
					}
					return fmt.Errorf("claim task: %w", err)
				}
				if err := w.process(ctx, task); err != nil && ctx.Err() == nil {
					return err
				}
			}
		})
	}
	group.Go(func() error {
		tick := time.NewTicker(w.Poll)
		defer tick.Stop()
		for {
			for i := 0; i < w.Workers; i++ {
				select {
				case signals <- struct{}{}:
				default:
				}
			}
			select {
			case <-ctx.Done():
				return nil
			case <-tick.C:
			}
		}
	})
	return group.Wait()
}
func (w *Worker) process(ctx context.Context, t domain.Task) error {
	status := domain.TaskStatusProcessing
	w.Log.Info("processing task", "meeting_id", t.ID, "status", status)
	fail := func(err error) error {
		if ctx.Err() != nil {
			return nil
		}
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		w.Log.Error("external client error", "meeting_id", t.ID, "error", err.Error())
		if e := w.Queue.Transition(c, t, status, domain.TaskStatusFailed, err.Error()); e != nil {
			return fmt.Errorf("save task error: %w", e)
		}
		return nil
	}
	c, cancel := context.WithTimeout(ctx, w.Timeout)
	w.Log.Info("requesting transcription", "meeting_id", t.ID)
	text, e := w.Speech.Transcribe(c, t.Name, t.Data)
	cancel()
	if e != nil {
		return fail(clientError("speech", e))
	}
	if e = w.Queue.Transition(ctx, t, status, domain.TaskStatusTranscribed, text); e != nil {
		return e
	}
	status = domain.TaskStatusTranscribed
	w.Log.Info("task status changed", "meeting_id", t.ID, "status", status)
	c, cancel = context.WithTimeout(ctx, w.Timeout)
	w.Log.Info("requesting LLM summary", "meeting_id", t.ID, "llm_model", w.LLMModel)
	summary, e := w.LLM.Summarize(c, text)
	cancel()
	if e != nil {
		return fail(clientError("LLM", e))
	}
	if e = w.Queue.Transition(ctx, t, status, domain.TaskStatusSummarized, summary); e != nil {
		return e
	}
	status = domain.TaskStatusSummarized
	w.Log.Info("task status changed", "meeting_id", t.ID, "status", status)
	if e = w.Queue.Transition(ctx, t, status, domain.TaskStatusCompleted, ""); e != nil {
		return e
	}
	w.Log.Info("task status changed", "meeting_id", t.ID, "status", domain.TaskStatusCompleted)
	return nil
}

func clientError(name string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s: request timed out", name)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%s: request canceled", name)
	}
	for _, clientErr := range []error{
		domain.ErrClientUnauthorized,
		domain.ErrClientRateLimited,
		domain.ErrClientInsufficientCredits,
		domain.ErrClientModelUnavailable,
		domain.ErrClientInvalidRequest,
		domain.ErrClientUntrustedCertificate,
	} {
		if errors.Is(err, clientErr) {
			return fmt.Errorf("%s: %w", name, clientErr)
		}
	}
	return fmt.Errorf("%s: processing failed or service is unavailable", name)
}
