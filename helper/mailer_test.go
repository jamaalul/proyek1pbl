package helper

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func TestLogMailer(t *testing.T) {
	var buf bytes.Buffer
	m := NewLogMailer(slog.New(slog.NewJSONHandler(&buf, nil)))
	if err := m.Send(context.Background(), "private@example.test", "private subject", "private body"); err != nil {
		t.Fatal(err)
	}
	line := buf.String()
	if !strings.Contains(line, `"simulated":true`) || !strings.Contains(line, "mail_mock_send") || strings.Contains(line, "private") {
		t.Fatal("mock log missing marker or exposed payload")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := m.Send(ctx, "", "", ""); !errors.Is(err, context.Canceled) || buf.String() != line {
		t.Fatal("cancelled send must return error without logging delivery")
	}
	if err := NewLogMailer(nil).Send(context.Background(), "", "", ""); err != nil {
		t.Fatal(err)
	}
}
