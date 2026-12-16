package config

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/joho/godotenv"
)

var (
	ErrInvalidLimits        = errors.New("configuration: limits and intervals must be positive")
	ErrMissingOpenRouterKey = errors.New("set OPENROUTER_API_KEY in .env when LLM_PROVIDER=openrouter")
)

type Config struct {
	DatabaseURL     string        `env:"DATABASE_URL,notEmpty"`
	SpeechProvider  string        `env:"SPEECH_PROVIDER" envDefault:"mock"`
	LLMProvider     string        `env:"LLM_PROVIDER" envDefault:"mock"`
	OpenRouterKey   string        `env:"OPENROUTER_API_KEY"`
	OpenRouterModel string        `env:"OPENROUTER_MODEL" envDefault:"google/gemma-4-26b-a4b-it:free"`
	Workers         int           `env:"WORKERS" envDefault:"2"`
	PollInterval    time.Duration `env:"POLL_INTERVAL" envDefault:"1s"`
	ClientTimeout   time.Duration `env:"CLIENT_TIMEOUT" envDefault:"30s"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"10s"`
	MaxFileBytes    int64         `env:"MAX_FILE_BYTES" envDefault:"10485760"`
	LogLevel        string        `env:"LOG_LEVEL" envDefault:"info"`
}

func Load(path string) (Config, error) {
	values, err := godotenv.Read(path)
	if err != nil {
		return Config{}, fmt.Errorf("read .env: %w", err)
	}
	var c Config
	if err = env.ParseWithOptions(&c, env.Options{Environment: values}); err != nil {
		return c, fmt.Errorf("parse configuration: %w", err)
	}
	if c.Workers < 1 || c.PollInterval <= 0 || c.ClientTimeout <= 0 || c.ShutdownTimeout <= 0 || c.MaxFileBytes < 1 {
		return c, ErrInvalidLimits
	}
	if c.SpeechProvider != "mock" {
		return c, fmt.Errorf("unknown speech provider %q", c.SpeechProvider)
	}
	switch c.LLMProvider {
	case "mock":
	case "openrouter":
		if strings.TrimSpace(c.OpenRouterKey) == "" {
			return c, ErrMissingOpenRouterKey
		}
	default:
		return c, fmt.Errorf("unknown LLM provider %q", c.LLMProvider)
	}
	return c, nil
}
