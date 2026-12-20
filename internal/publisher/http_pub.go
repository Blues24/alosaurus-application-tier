package publisher

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"
)

// HTTPPublisher pushes events directly to alosaurus-realtime-ws via
// POST {WSInternalURL}/internal/events. No Redis, no broker.
type HTTPPublisher struct {
	client   *http.Client
	endpoint string
	secret   string
	log      *slog.Logger
	retry    int
	backoff  time.Duration
}

func NewHTTPPublisher(wsInternalURL, secret string, timeoutMS int, log *slog.Logger) *HTTPPublisher {
	if log == nil {
		log = slog.Default()
	}
	return &HTTPPublisher{
		client:   &http.Client{Timeout: time.Duration(timeoutMS) * time.Millisecond},
		endpoint: wsInternalURL + "/internal/events",
		secret:   secret,
		log:      log,
		retry:    2,
		backoff:  250 * time.Millisecond,
	}
}

func (p *HTTPPublisher) Publish(ctx context.Context, ev EventEnvelope) error {
	body, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt <= p.retry; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(p.backoff * time.Duration(attempt)):
			}
		}
		lastErr = p.doOnce(ctx, body, ev.Event)
		if lastErr == nil {
			return nil
		}
		p.log.Warn("ws publish failed", "event", ev.Event, "attempt", attempt+1, "err", lastErr)
	}
	// Non-fatal: the WS gateway will catch up on next reconnect/refresh,
	// but log clearly so operators notice.
	p.log.Error("ws publish giving up", "event", ev.Event, "err", lastErr)
	return lastErr
}

func (p *HTTPPublisher) doOnce(ctx context.Context, body []byte, eventName string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Secret", p.secret)

	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return fmt.Errorf("%s: unexpected status %d for %s", p.endpoint, resp.StatusCode, eventName)
}
