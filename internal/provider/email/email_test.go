package email

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

func TestLogSenderOnlyIncludesMessageBodyWhenEnabled(t *testing.T) {
	for _, tc := range []struct {
		name        string
		includeBody bool
		wantBody    bool
	}{
		{name: "redacts body by default", includeBody: false, wantBody: false},
		{name: "includes body for local development", includeBody: true, wantBody: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
			sender := NewLogSender(logger, tc.includeBody)
			if err := sender.Send(context.Background(), Message{
				To: "ada@example.com", Subject: "Verify", Text: "secret verification URL",
			}); err != nil {
				t.Fatalf("Send() error = %v", err)
			}
			if got := strings.Contains(output.String(), "secret verification URL"); got != tc.wantBody {
				t.Fatalf("body logged = %t, want %t; log: %s", got, tc.wantBody, output.String())
			}
		})
	}
}
