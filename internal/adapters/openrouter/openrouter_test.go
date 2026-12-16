package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yar/internal/domain"
)

func TestOpenRouterSummaryAndAnswer(t *testing.T) {
	const (
		model      = "google/gemma-4-26b-a4b-it:free"
		transcript = "Анна подготовит план до пятницы."
		summary    = "План готовит Анна."
		question   = "Кто подготовит план и к какому сроку?"
	)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/chat/completions" ||
			r.Header.Get("Authorization") != "Bearer test-openrouter-key" ||
			r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected OpenRouter request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var payload completionRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if payload.Model != model || payload.Stream || len(payload.Messages) < 2 ||
			payload.Messages[0].Role != "system" || payload.Messages[1].Role != "user" {
			t.Errorf("unexpected payload: %+v", payload)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch len(payload.Messages) {
		case 2:
			if payload.Messages[1].Content != transcript {
				t.Error("summary did not receive the transcript")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"План готовит Анна."}}]}`)
		case 3:
			if payload.Messages[1].Content != transcript+"\n"+summary ||
				payload.Messages[2] != (chatMessage{Role: "user", Content: question}) {
				t.Error("chat did not receive the saved materials and question")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"Анна, до пятницы."}}]}`)
		default:
			t.Errorf("unexpected messages: %+v", payload.Messages)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	client, err := NewOpenRouter("test-openrouter-key", model)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.chatURL = server.URL + "/api/v1/chat/completions"
	client.httpClient.Transport = server.Client().Transport
	if got, err := client.Summarize(t.Context(), transcript); err != nil || got != summary {
		t.Fatalf("summary = %q, %v", got, err)
	}
	if got, err := client.Answer(t.Context(), transcript+"\n"+summary, question); err != nil || got != "Анна, до пятницы." {
		t.Fatalf("answer = %q, %v", got, err)
	}
}

type openRouterTestTransport func(*http.Request) (*http.Response, error)

func (f openRouterTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestOpenRouterErrors(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"credits", http.StatusPaymentRequired, `{"error":{"code":402,"message":"private response"}}`, domain.ErrClientInsufficientCredits},
		{"rate limit", http.StatusTooManyRequests, "", domain.ErrClientRateLimited},
		{"model unavailable", http.StatusServiceUnavailable, "", domain.ErrClientModelUnavailable},
		{"error envelope", http.StatusOK, `{"error":{"code":429,"message":"private response"}}`, domain.ErrClientRateLimited},
		{"request timeout", http.StatusRequestTimeout, "", context.DeadlineExceeded},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, err := NewOpenRouter("test-key", "test/model:free")
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			client.httpClient.Transport = openRouterTestTransport(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tt.status, Body: io.NopCloser(strings.NewReader(tt.body))}, nil
			})
			if _, err := client.Summarize(t.Context(), "test"); !errors.Is(err, tt.want) || strings.Contains(err.Error(), "private response") {
				t.Fatalf("expected sanitized %v, got %v", tt.want, err)
			}
		})
	}
}
