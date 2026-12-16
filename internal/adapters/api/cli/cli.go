package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"yar/internal/domain"
	"yar/internal/transcriptionservice"
)

var (
	ErrMissingUser      = errors.New("specify --user-id")
	ErrMissingCommand   = errors.New("specify a command")
	ErrChatUsage        = errors.New("usage: chat <id> <question>")
	ErrInvalidMeetingID = errors.New("meeting ID must be a positive number")
	ErrNotRegularFile   = errors.New("file must be a regular file")
	ErrEmptySearch      = errors.New("search query is empty")
)

func Run(ctx context.Context, s *transcriptionservice.Service, args []string, out io.Writer) error {
	f := flag.NewFlagSet("yar", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	user := f.String("user-id", "", "идентификатор пользователя")
	if e := f.Parse(args); e != nil {
		return e
	}
	a := f.Args()
	if *user == "" {
		return ErrMissingUser
	}
	if len(a) == 0 {
		return ErrMissingCommand
	}
	cmd := a[0]
	rest := a[1:]
	counts := map[string]int{"start": 0, "load": 1, "list": 0, "status": 1, "get": 1, "find": 1, "retry": 1}
	if n, ok := counts[cmd]; ok {
		if len(rest) != n {
			return fmt.Errorf("invalid number of arguments for command %s", cmd)
		}
	} else if cmd == "chat" {
		if len(rest) < 2 {
			return ErrChatUsage
		}
	} else {
		return fmt.Errorf("unknown command: %s", cmd)
	}
	if e := s.Register(ctx, *user); e != nil {
		return e
	}
	parseID := func() (int64, error) {
		id, e := strconv.ParseInt(rest[0], 10, 64)
		if e != nil || id <= 0 {
			return 0, ErrInvalidMeetingID
		}
		return id, nil
	}
	switch cmd {
	case "start":
		fmt.Fprintln(out, "Пользователь готов к работе")
	case "load":
		f, e := os.Open(rest[0])
		if e != nil {
			return fmt.Errorf("open file: %w", e)
		}
		defer f.Close()
		st, e := f.Stat()
		if e != nil {
			return e
		}
		if !st.Mode().IsRegular() {
			return ErrNotRegularFile
		}
		data, e := io.ReadAll(io.LimitReader(f, s.MaxFileBytes+1))
		if e != nil {
			return e
		}
		id, e := s.Load(ctx, *user, rest[0], data)
		if e != nil {
			return e
		}
		fmt.Fprintf(out, "Создана встреча %d; статус: %s\n", id, domain.TaskStatusCreated)
	case "list", "find":
		q := ""
		if cmd == "find" {
			q = strings.TrimSpace(rest[0])
			if q == "" {
				return ErrEmptySearch
			}
		}
		ms, e := s.List(ctx, *user, q)
		if e != nil {
			return e
		}
		for _, m := range ms {
			desc := m.Summary
			if desc == "" {
				desc = m.Transcript
			}
			desc = strings.ReplaceAll(desc, "\n", " ")
			r := []rune(desc)
			if len(r) > 180 {
				desc = string(r[:180]) + "…"
			}
			fmt.Fprintf(out, "%d\t%s\t%s\t%s\n", m.ID, m.CreatedAt.Format(time.RFC3339), m.Status, desc)
		}
		if len(ms) == 0 {
			fmt.Fprintln(out, "Встречи не найдены")
		}
	case "status", "get", "retry", "chat":
		id, e := parseID()
		if e != nil {
			return e
		}
		if cmd == "retry" {
			if e = s.Retry(ctx, *user, id); e != nil {
				return e
			}
			fmt.Fprintln(out, "Задача поставлена в очередь")
			return nil
		}
		if cmd == "chat" {
			answer, e := s.Chat(ctx, *user, id, strings.Join(rest[1:], " "))
			if e != nil {
				return e
			}
			fmt.Fprintln(out, answer)
			return nil
		}
		m, e := s.Get(ctx, *user, id)
		if e != nil {
			return e
		}
		if cmd == "status" {
			fmt.Fprintf(out, "ID: %d\nСтатус: %s\nСоздано: %s\nОбновлено: %s\n", m.ID, m.Status, m.CreatedAt.Format(time.RFC3339), m.UpdatedAt.Format(time.RFC3339))
			if m.Error != "" {
				fmt.Fprintf(out, "Error: %s\n", m.Error)
			}
		} else {
			if m.Transcript == "" {
				return domain.ErrTranscriptNotReady
			}
			fmt.Fprintln(out, m.Transcript)
			if m.Summary != "" {
				fmt.Fprintf(out, "\nВыжимка: %s\n", m.Summary)
			}
		}
	}
	return nil
}
