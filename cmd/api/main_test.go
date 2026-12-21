package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"
)

func TestRunSettleTicker_NonPositiveIntervalReturnsImmediately(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, d := range []time.Duration{0, -time.Second} {
		done := make(chan struct{})
		go func() {
			runSettleTicker(context.Background(), nil, d, log)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("runSettleTicker with interval %v did not return immediately", d)
		}
	}
}

func TestRunSettleTicker_ExitsOnContextCancel(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runSettleTicker(ctx, nil, 10*time.Second, log)
		close(done)
	}()

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("runSettleTicker did not exit cleanly when context was canceled")
	}
}
