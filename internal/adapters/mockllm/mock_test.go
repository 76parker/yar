package mockllm

import (
	"context"
	"testing"
)

func TestMock(t *testing.T) {
	m := Mock{}
	if v, e := m.Summarize(context.Background(), "text"); v == "" || e != nil {
		t.Fatal(v, e)
	}
	if v, e := m.Answer(context.Background(), "text", "question"); v == "" || e != nil {
		t.Fatal(v, e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := m.Answer(ctx, "", ""); e == nil {
		t.Fatal("expected cancellation")
	}
}
