package main

import (
	"context"
	"log/slog"
	"strings"
	"testing"
)

func testEnv() map[string]string {
	return map[string]string{
		"AIDA_URL":      "https://aida.example",
		"AIDA_USER":     "4711",
		"AIDA_PASSWORD": "not-a-real-password",
		"LISTEN_ADDR":   "127.0.0.1:0",
	}
}

func TestRunNeedsConfig(t *testing.T) {
	for _, name := range []string{"AIDA_URL", "AIDA_USER", "AIDA_PASSWORD"} {
		env := testEnv()
		delete(env, name)
		err := run(t.Context(), slog.New(slog.DiscardHandler), func(k string) string { return env[k] })
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("without %s: err = %v", name, err)
		}
	}
}

func TestRunReportsBadAddress(t *testing.T) {
	env := testEnv()
	env["LISTEN_ADDR"] = "127.0.0.1:-1"
	if err := run(t.Context(), slog.New(slog.DiscardHandler), func(k string) string { return env[k] }); err == nil {
		t.Error("want an error")
	}
}

func TestRunStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	env := testEnv()
	if err := run(ctx, slog.New(slog.DiscardHandler), func(k string) string { return env[k] }); err != nil && !strings.Contains(err.Error(), "Server closed") {
		t.Error(err)
	}
}
