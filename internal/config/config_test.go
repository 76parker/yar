package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOnlyDotEnvAndDefaults(t *testing.T) {
	t.Setenv("DATABASE_URL", "ambient")
	t.Setenv("WORKERS", "99")
	p := filepath.Join(t.TempDir(), ".env")
	if e := os.WriteFile(p, []byte("DATABASE_URL=file-value\n"), 0600); e != nil {
		t.Fatal(e)
	}
	c, e := Load(p)
	if e != nil {
		t.Fatal(e)
	}
	if c.DatabaseURL != "file-value" || c.LLMProvider != "mock" || c.Workers != 2 || c.ClientTimeout != 30*time.Second {
		t.Fatalf("unexpected config: %+v", c)
	}
}

func TestOpenRouterRequiresKeyAndDefaultsToFreeModel(t *testing.T) {
	t.Setenv("OPENROUTER_API_KEY", "ambient-key")
	path := filepath.Join(t.TempDir(), ".env")
	const settings = "DATABASE_URL=file-value\nLLM_PROVIDER=openrouter\n"
	if err := os.WriteFile(path, []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected missing key error")
	}
	if err := os.WriteFile(path, []byte(settings+"OPENROUTER_API_KEY=test-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil || cfg.LLMProvider != "openrouter" || cfg.OpenRouterKey != "test-key" ||
		cfg.OpenRouterModel != "google/gemma-4-26b-a4b-it:free" {
		t.Fatalf("could not load OpenRouter configuration: %v", err)
	}
}
