package speech

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

var (
	ErrInvalidText = errors.New("test file must contain non-empty UTF-8 text")
)

type Mock struct{}

func (Mock) Transcribe(ctx context.Context, name string, data []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if strings.EqualFold(filepath.Ext(name), ".txt") {
		if !utf8.Valid(data) || strings.TrimSpace(string(data)) == "" {
			return "", ErrInvalidText
		}
		return string(data), nil
	}
	return "На встрече обсудили запуск проекта. Анна подготовит план до пятницы.", nil
}
