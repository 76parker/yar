package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"yar/internal/adapters/api/cli"
	"yar/internal/adapters/mockllm"
	"yar/internal/adapters/openrouter"
	"yar/internal/adapters/postgres"
	"yar/internal/adapters/speech"
	"yar/internal/config"
	"yar/internal/domain"
	"yar/internal/observability/logger"
	"yar/internal/transcriptionservice"
)

var (
	ErrDatabaseConnection    = errors.New("could not connect to the database")
	ErrWorkerArguments       = errors.New("worker command does not accept arguments")
	ErrWorkerShutdownTimeout = errors.New("worker shutdown timed out")
)

func main() {
	if err := run(); err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrInvalidState) {
			fmt.Fprintln(os.Stderr, err)
		} else {
			fmt.Fprintln(os.Stderr, "Error:", err)
		}
		os.Exit(1)
	}
}
func run() error {
	cfg, e := config.Load(".env")
	if e != nil {
		return e
	}
	var model transcriptionservice.LLM = mockllm.Mock{}
	modelName := "mock"
	if cfg.LLMProvider == "openrouter" {
		client, err := openrouter.NewOpenRouter(cfg.OpenRouterKey, cfg.OpenRouterModel)
		if err != nil {
			return err
		}
		defer client.Close()
		model = client
		modelName = strings.TrimSpace(cfg.OpenRouterModel)
	}
	log, e := logger.NewSlog(logger.SlogConfig{Level: cfg.LogLevel, OnlyStdout: true})
	if e != nil {
		return e
	}
	defer log.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startup, cancel := context.WithTimeout(ctx, cfg.ClientTimeout)
	defer cancel()
	store, e := postgres.Open(startup, cfg.DatabaseURL)
	if e != nil {
		log.Error("database connection error")
		return ErrDatabaseConnection
	}
	defer store.DB.Close()
	if len(os.Args) > 1 && os.Args[1] == "worker" {
		if len(os.Args) != 2 {
			return ErrWorkerArguments
		}
		conn, e := store.Lock(startup)
		if e != nil {
			return e
		}
		defer func() {
			c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_, _ = conn.ExecContext(c, `SELECT pg_advisory_unlock(863527341)`)
			conn.Close()
		}()
		if e = store.Recover(startup); e != nil {
			return fmt.Errorf("recover tasks: %w", e)
		}
		workCtx, stopWork := context.WithCancel(ctx)
		defer stopWork()
		monitorDone := make(chan error, 1)
		go func() {
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				select {
				case <-workCtx.Done():
					monitorDone <- nil
					return
				case <-tick.C:
					c, cancel := context.WithTimeout(workCtx, 3*time.Second)
					e := conn.PingContext(c)
					cancel()
					if e != nil {
						if workCtx.Err() != nil {
							monitorDone <- nil
							return
						}
						monitorDone <- e
						stopWork()
						return
					}
				}
			}
		}()
		w := transcriptionservice.Worker{Queue: store, Speech: speech.Mock{}, LLM: model, LLMModel: modelName, Log: log, Workers: cfg.Workers, Poll: cfg.PollInterval, Timeout: cfg.ClientTimeout}
		done := make(chan error, 1)
		logArgs := []any{"workers", cfg.Workers, "llm_provider", cfg.LLMProvider, "speech_provider", cfg.SpeechProvider}
		if cfg.LLMProvider == "openrouter" {
			logArgs = append(logArgs, "llm_model", modelName)
		}
		log.Info("worker started", logArgs...)
		go func() { done <- w.Run(workCtx) }()
		var result error
		select {
		case result = <-done:
			stopWork()
		case <-workCtx.Done():
			select {
			case result = <-done:
			case <-time.After(cfg.ShutdownTimeout):
				return ErrWorkerShutdownTimeout
			}
		}
		monitorErr := <-monitorDone
		if monitorErr != nil {
			return fmt.Errorf("worker lock lost: %w", monitorErr)
		}
		log.Info("worker stopped")
		return result
	}
	service := transcriptionservice.Service{Repo: store, LLM: model, Timeout: cfg.ClientTimeout, MaxFileBytes: cfg.MaxFileBytes, Log: log}
	return cli.Run(ctx, &service, os.Args[1:], os.Stdout)
}
