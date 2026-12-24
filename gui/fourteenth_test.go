package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func TestFourteenthNotification(t *testing.T) {
	failed := errors.New("unavailable")
	for _, tc := range []struct {
		mode                    string
		requests, sent, scripts int
	}{
		{"native", 1, 2, 0}, {"init error", 0, 0, 2}, {"unavailable", 0, 0, 2}, {"denied", 1, 0, 0}, {"authorization error", 1, 0, 2}, {"send error", 1, 2, 2},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			a := NewApp()
			a.ctx = t.Context()
			var inits, requests, sent, scripts int
			a.notifications = notificationAPI{
				initialize: func(context.Context) error {
					inits++
					if tc.mode == "init error" {
						return failed
					}
					return nil
				},
				available: func(context.Context) bool { return tc.mode != "unavailable" },
				authorize: func(context.Context) (bool, error) {
					requests++
					if tc.mode == "authorization error" {
						return false, failed
					}
					return tc.mode != "denied", nil
				},
				send: func(_ context.Context, msg runtime.NotificationOptions) error {
					sent++
					if msg.Title != "Terox" || msg.Body != "done\n\"ok\"" || !strings.HasPrefix(msg.ID, "terox-") {
						t.Error(msg)
					}
					if tc.mode == "send error" {
						return failed
					}
					return nil
				},
				fallback: func(script string) {
					scripts++
					if script != `display notification "done \"ok\"" with title "Terox"` {
						t.Error(script)
					}
				},
			}
			for range 2 {
				a.Notify("Terox", "done\n\"ok\"")
			}
			if inits != 1 || requests != tc.requests || sent != tc.sent || scripts != tc.scripts {
				t.Fatal(inits, requests, sent, scripts)
			}
		})
	}
}

func TestFourteenthNotificationFallbackUnavailable(t *testing.T) {
	// Simulate a platform without osascript. Never issue real OS notifications.
	t.Setenv("PATH", t.TempDir())
	sendAppleNotification("display notification \"test\"")
}
