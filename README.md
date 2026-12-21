# alosaurus-go

ALOSAURUS core backend (Go + MariaDB/MySQL, no Redis).

Owns the REST API for the Java desktop client, the ACID escrow engine
(auction settlement, anti-snipe, tax/fee calculation), and the direct
HTTP event bridge that pushes JSON events to `alosaurus-realtime-ws`.

Companion repositories:
- Client-tier (Java Swing): https://github.com/Blues24/alosaurus-client-tier
- WebSocket service (Node.js): https://github.com/Blues24/alosaurus-wss
- Database & dummy data generator: https://github.com/Blues24/alosaurus-db

## Layout

```
cmd/api/            entry point: DI wiring, settlement ticker, graceful shutdown
internal/config/    env + .env loading
internal/database/  sql.DB pool, WithTransaction helper
internal/domain/    structs for all 13 tables
internal/repository/ raw SQL (bidder, session, escrow)
internal/service/   auction_service (ACID) + auth_service (HMAC tokens)
internal/publisher/ EventPublisher + direct HTTP webhook to the WS gateway
internal/handler/   REST endpoints, logging/recovery/CORS middleware
```

## Run

```sh
cp .env.example .env   # adjust DB_DSN, WS_INTERNAL_URL, INTERNAL_SECRET
go run ./cmd/api
```

## REST API (auth = `Authorization: Bearer <token>`)

| Method | Path                          | Description |
|--------|-------------------------------|-------------|
| GET    | /health                       | liveness |
| POST   | /api/v1/auth/login           | `{bidderId, email}` -> token + wallet |
| GET    | /api/v1/bidder/me            | current bidder + balances |
| GET    | /api/v1/auctions             | active sessions |
| GET    | /api/v1/auctions/{id}        | session + item + kurasi detail |
| POST   | /api/v1/auctions/{id}/bids   | `{amount}` place ACID bid |
| GET    | /api/v1/auctions/{id}/bids   | bid history (riwayat_bid) |
| POST   | /api/v1/auctions/{id}/settle | finalise session into transaksi_escrow |
| GET    | /api/v1/escrow/{id}          | fetch settlement record |

Machine error codes in responses: `400/401/402/403/404/409/413/422`
mapped from typed service errors (see `service` package).
