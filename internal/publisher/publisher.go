package publisher

import "context"

// EventEnvelope is the JSON document POSTed to
// {WS_INTERNAL_URL}/internal/events. The WS gateway validates the
// X-Internal-Secret header and fans out `Data` to registered clients.
type EventEnvelope struct {
	Version int    `json:"version"` // wire format version, currently 1
	Event   string `json:"event"`   // e.g. "bid.placed", "auction.settled"
	Source  string `json:"source"`  // "alosaurus-backend-go"
	Data    any    `json:"data"`
}

// Well-known event names.
const (
	EventBidPlaced      = "bid.placed"
	EventAuctionEnded   = "auction.ended"
	EventAuctionSettled = "auction.settled"
)

// EventPublisher is the boundary between the domain and the realtime
// bridge. Implementations must never block the caller's transaction:
// publishing happens after commit.
type EventPublisher interface {
	Publish(ctx context.Context, ev EventEnvelope) error
}

// NoopPublisher discards events (used in tests / when WS bridge is off).
type NoopPublisher struct{}

func (NoopPublisher) Publish(context.Context, EventEnvelope) error { return nil }
