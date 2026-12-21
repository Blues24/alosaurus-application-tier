package publisher

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestNoopPublisher(t *testing.T) {
	var p NoopPublisher
	err := p.Publish(context.Background(), EventEnvelope{
		Version: 1,
		Event:   EventBidPlaced,
		Source:  "alosaurus-backend-go",
		Data:    map[string]any{"sesi_id": 1},
	})
	if err != nil {
		t.Fatalf("NoopPublisher.Publish error = %v, want nil", err)
	}
}

func TestNewHTTPPublisher_TimeoutDefault(t *testing.T) {
	p := NewHTTPPublisher("http://127.0.0.1:8080/", "sec", 0, nil)
	if p.client.Timeout != 2000*time.Millisecond {
		t.Errorf("timeout = %v, want 2000ms", p.client.Timeout)
	}
	if p.endpoint != "http://127.0.0.1:8080/internal/events" {
		t.Errorf("endpoint = %q", p.endpoint)
	}

	pNeg := NewHTTPPublisher("http://127.0.0.1:8080", "sec", -50, nil)
	if pNeg.client.Timeout != 2000*time.Millisecond {
		t.Errorf("negative timeoutMS -> timeout = %v, want 2000ms", pNeg.client.Timeout)
	}

	pCustom := NewHTTPPublisher("http://127.0.0.1:8080", "sec", 500, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if pCustom.client.Timeout != 500*time.Millisecond {
		t.Errorf("custom timeout = %v, want 500ms", pCustom.client.Timeout)
	}
}

func TestHTTPPublisher_SuccessAndTrailingSlash(t *testing.T) {
	var gotMethod, gotPath, gotContentType, gotSecret string
	var gotEnvelope EventEnvelope

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotContentType = r.Header.Get("Content-Type")
		gotSecret = r.Header.Get("X-Internal-Secret")
		if err := json.NewDecoder(r.Body).Decode(&gotEnvelope); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	// Append trailing slash to verify normalization.
	p := NewHTTPPublisher(srv.URL+"///", "my-secret", 1000, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ev := EventEnvelope{
		Version: 1,
		Event:   EventBidPlaced,
		Source:  "alosaurus-backend-go",
		Data:    map[string]any{"sesi_id": float64(7), "amount": float64(15000)},
	}
	if err := p.Publish(context.Background(), ev); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/internal/events" {
		t.Errorf("path = %q, want /internal/events", gotPath)
	}
	if gotContentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", gotContentType)
	}
	if gotSecret != "my-secret" {
		t.Errorf("X-Internal-Secret = %q, want my-secret", gotSecret)
	}
	if gotEnvelope.Version != 1 || gotEnvelope.Event != EventBidPlaced || gotEnvelope.Source != "alosaurus-backend-go" {
		t.Errorf("decoded envelope = %+v", gotEnvelope)
	}
	dataMap, ok := gotEnvelope.Data.(map[string]any)
	if !ok || dataMap["sesi_id"] != float64(7) || dataMap["amount"] != float64(15000) {
		t.Errorf("decoded data = %#v", gotEnvelope.Data)
	}
}

func TestHTTPPublisher_RetriesTransientAndSucceeds(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var attempts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := attempts.Add(1)
				if n < 3 {
					w.WriteHeader(status)
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			p := NewHTTPPublisher(srv.URL, "sec", 1000, slog.New(slog.NewTextHandler(io.Discard, nil)))
			p.backoff = time.Millisecond
			err := p.Publish(context.Background(), EventEnvelope{Version: 1, Event: EventAuctionSettled, Source: "test", Data: "ok"})
			if err != nil {
				t.Fatalf("Publish() error = %v, want nil on 3rd attempt", err)
			}
			if got := attempts.Load(); got != 3 {
				t.Errorf("attempts = %d, want 3", got)
			}
		})
	}
}

func TestHTTPPublisher_DoesNotRetryPermanent4xx(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var attempts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				w.WriteHeader(status)
			}))
			defer srv.Close()

			p := NewHTTPPublisher(srv.URL, "sec", 1000, slog.New(slog.NewTextHandler(io.Discard, nil)))
			p.backoff = time.Millisecond
			err := p.Publish(context.Background(), EventEnvelope{Version: 1, Event: EventBidPlaced, Source: "test", Data: "x"})
			if err == nil {
				t.Fatalf("expected error for status %d, got nil", status)
			}
			if got := attempts.Load(); got != 1 {
				t.Errorf("attempts = %d, want 1 (must not retry %d)", got, status)
			}
		})
	}
}

func TestHTTPPublisher_ExhaustedRetries(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	p := NewHTTPPublisher(srv.URL, "sec", 1000, slog.New(slog.NewTextHandler(io.Discard, nil)))
	p.backoff = time.Millisecond
	err := p.Publish(context.Background(), EventEnvelope{Version: 1, Event: EventAuctionEnded, Source: "test", Data: "x"})
	if err == nil {
		t.Fatal("expected error when retries exhausted, got nil")
	}
	wantAttempts := int32(p.retry + 1)
	if got := attempts.Load(); got != wantAttempts {
		t.Errorf("attempts = %d, want %d", got, wantAttempts)
	}
}

func TestHTTPPublisher_ContextCanceledDuringBackoff(t *testing.T) {
	var attempts atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
		cancel()
	}))
	defer srv.Close()

	p := NewHTTPPublisher(srv.URL, "sec", 1000, slog.New(slog.NewTextHandler(io.Discard, nil)))
	p.backoff = 5 * time.Second
	err := p.Publish(ctx, EventEnvelope{Version: 1, Event: EventBidPlaced, Source: "test", Data: "x"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got := attempts.Load(); got != 1 {
		t.Errorf("attempts = %d, want 1", got)
	}
}

func TestHTTPPublisher_UnmarshalableData(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	p := NewHTTPPublisher(srv.URL, "sec", 1000, slog.New(slog.NewTextHandler(io.Discard, nil)))
	err := p.Publish(context.Background(), EventEnvelope{
		Version: 1,
		Event:   EventBidPlaced,
		Source:  "test",
		Data:    make(chan int),
	})
	if err == nil {
		t.Fatal("expected marshal error, got nil")
	}
	if got := attempts.Load(); got != 0 {
		t.Errorf("attempts = %d, want 0 (must fail before HTTP call)", got)
	}
}
