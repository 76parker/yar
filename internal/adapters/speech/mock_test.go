package speech

import (
	"context"
	"testing"
)

func TestMock(t *testing.T) {
	s := Mock{}
	v, e := s.Transcribe(context.Background(), "meeting.txt", []byte("готовый текст"))
	if e != nil || v != "готовый текст" {
		t.Fatalf("%q %v", v, e)
	}
	if _, e = s.Transcribe(context.Background(), "meeting.txt", nil); e == nil {
		t.Fatal("expected invalid fixture")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = s.Transcribe(ctx, "a.wav", nil); e == nil {
		t.Fatal("expected cancellation")
	}
}
