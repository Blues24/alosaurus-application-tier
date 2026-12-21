package service

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"alosaurus-backend-go/internal/config"
	"alosaurus-backend-go/internal/database"
	"alosaurus-backend-go/internal/publisher"
	"alosaurus-backend-go/internal/repository"
)

// --- shared fake sql/driver & event timeline ---------------------------

type timeline struct {
	mu     sync.Mutex
	events []string
}

func (tl *timeline) add(ev string) {
	tl.mu.Lock()
	defer tl.mu.Unlock()
	tl.events = append(tl.events, ev)
}

func (tl *timeline) snapshot() []string {
	tl.mu.Lock()
	defer tl.mu.Unlock()
	cp := make([]string, len(tl.events))
	copy(cp, tl.events)
	return cp
}

type fakeDB struct {
	tl      *timeline
	queryFn func(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error)
	execFn  func(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error)
}

func openFakeDB(t *testing.T, f *fakeDB) (*sql.DB, *timeline) {
	t.Helper()
	if f.tl == nil {
		f.tl = &timeline{}
	}
	db := sql.OpenDB(&fakeConnector{f: f})
	t.Cleanup(func() { _ = db.Close() })
	return db, f.tl
}

type fakeConnector struct{ f *fakeDB }

func (c *fakeConnector) Connect(context.Context) (driver.Conn, error) {
	return &fakeConn{f: c.f}, nil
}
func (c *fakeConnector) Driver() driver.Driver { return fakeDriver{} }

type fakeDriver struct{}

func (fakeDriver) Open(string) (driver.Conn, error) { return nil, errors.New("unsupported") }

type fakeConn struct{ f *fakeDB }

func (c *fakeConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unsupported") }
func (c *fakeConn) Close() error                        { return nil }
func (c *fakeConn) Begin() (driver.Tx, error)           { return c.BeginTx(context.Background(), driver.TxOptions{}) }
func (c *fakeConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	c.f.tl.add("tx.begin")
	return &fakeTx{tl: c.f.tl}, nil
}
func (c *fakeConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if c.f.execFn == nil {
		return fakeResult{rows: 1}, nil
	}
	return c.f.execFn(ctx, q, args)
}
func (c *fakeConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if c.f.queryFn == nil {
		return nil, errors.New("unexpected query: " + q)
	}
	return c.f.queryFn(ctx, q, args)
}

type fakeTx struct{ tl *timeline }

func (tx *fakeTx) Commit() error {
	tx.tl.add("tx.commit")
	return nil
}
func (tx *fakeTx) Rollback() error {
	tx.tl.add("tx.rollback")
	return nil
}

type fakeResult struct{ rows int64 }

func (r fakeResult) LastInsertId() (int64, error) { return 0, nil }
func (r fakeResult) RowsAffected() (int64, error) { return r.rows, nil }

type fakeRows struct {
	cols []string
	data [][]driver.Value
	idx  int
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

type recordingPub struct {
	mu        sync.Mutex
	tl        *timeline
	events    []publisher.EventEnvelope
	err       error
	onPublish func(publisher.EventEnvelope)
}

func (p *recordingPub) Publish(_ context.Context, ev publisher.EventEnvelope) error {
	p.mu.Lock()
	if p.tl != nil {
		p.tl.add("publish:" + ev.Event)
	}
	p.events = append(p.events, ev)
	cb := p.onPublish
	p.mu.Unlock()
	if cb != nil {
		cb(ev)
	}
	return p.err
}

func newTestAuctionSvc(t *testing.T, f *fakeDB, cfg config.Config) (*AuctionService, *recordingPub, *timeline) {
	t.Helper()
	db, tl := openFakeDB(t, f)
	pub := &recordingPub{tl: tl}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := NewAuctionService(
		&database.DB{DB: db},
		repository.NewBidderRepo(db),
		repository.NewSessionRepo(db),
		repository.NewEscrowRepo(db),
		pub,
		cfg,
		log,
	)
	return svc, pub, tl
}

var (
	sesiCols   = []string{"id", "id_kurasi_lot", "waktu_mulai", "waktu_selesai", "kelipatan_bid", "harga_saat_ini", "id_pemenang_sementara", "status_sesi"}
	bidderCols = []string{"id", "nama_bidder", "email", "saldo_tersedia", "saldo_tertahan", "status_akun", "role", "password_hash"}
	trxCols    = []string{"id", "kode_transaksi", "id_sesi_lelang", "id_bidder", "id_metode_pembayaran", "id_jenis_pajak", "harga_terbentuk", "biaya_aplikasi", "nominal_pajak", "total_bayar_bidder", "dana_bersih_seller", "waktu_transaksi", "status_serah_terima", "catatan_transaksi"}
)

func indexOf(slice []string, target string) int {
	for i, s := range slice {
		if s == target {
			return i
		}
	}
	return -1
}

// --- PlaceBid tests -----------------------------------------------------

func TestAuctionService_PlaceBid_ValidationAndGuards(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	defaultCfg := config.Config{AntiSnipeSeconds: 30}

	t.Run("amount <= 0 -> ErrBidTooLow", func(t *testing.T) {
		svc, pub, _ := newTestAuctionSvc(t, &fakeDB{}, defaultCfg)
		for _, amt := range []int64{0, -100} {
			if _, err := svc.PlaceBid(ctx, 1, 2, amt); !errors.Is(err, ErrBidTooLow) {
				t.Fatalf("PlaceBid(%d) err = %v, want ErrBidTooLow", amt, err)
			}
		}
		if len(pub.events) != 0 {
			t.Fatalf("expected no published events, got %d", len(pub.events))
		}
	})

	t.Run("missing session -> repository.ErrNotFound", func(t *testing.T) {
		svc, pub, tl := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: sesiCols}, nil
			},
		}, defaultCfg)
		if _, err := svc.PlaceBid(ctx, 1, 2, 1000); !errors.Is(err, repository.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
		if indexOf(tl.snapshot(), "tx.rollback") < 0 || len(pub.events) != 0 {
			t.Fatalf("expected rollback and 0 events, tl=%v", tl.snapshot())
		}
	})

	t.Run("inactive session and outside time window -> ErrSessionNotActive", func(t *testing.T) {
		cases := []struct {
			name   string
			status string
			start  time.Time
			end    time.Time
		}{
			{name: "status Menunggu", status: "Menunggu", start: now.Add(-time.Hour), end: now.Add(time.Hour)},
			{name: "status Selesai", status: "Selesai", start: now.Add(-time.Hour), end: now.Add(time.Hour)},
			{name: "before waktu_mulai", status: "Aktif", start: now.Add(time.Minute), end: now.Add(time.Hour)},
			{name: "after waktu_selesai", status: "Aktif", start: now.Add(-time.Hour), end: now.Add(-time.Minute)},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				svc, pub, _ := newTestAuctionSvc(t, &fakeDB{
					queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
						return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
							int64(1), int64(10), tc.start, tc.end, int64(500), int64(1000), nil, tc.status,
						}}}, nil
					},
				}, defaultCfg)
				if _, err := svc.PlaceBid(ctx, 1, 2, 2000); !errors.Is(err, ErrSessionNotActive) {
					t.Fatalf("err = %v, want ErrSessionNotActive", err)
				}
				if len(pub.events) != 0 {
					t.Fatalf("unexpected events published: %+v", pub.events)
				}
			})
		}
	})

	t.Run("negative kelipatan_bid -> error", func(t *testing.T) {
		svc, _, _ := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
					int64(1), int64(10), now.Add(-time.Hour), now.Add(time.Hour), int64(-100), int64(1000), nil, "Aktif",
				}}}, nil
			},
		}, defaultCfg)
		if _, err := svc.PlaceBid(ctx, 1, 2, 2000); err == nil {
			t.Fatal("expected error for negative kelipatan_bid, got nil")
		}
	})

	t.Run("int64 overflow in harga_saat_ini + kelipatan_bid -> ErrBidTooLow", func(t *testing.T) {
		svc, _, _ := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
					int64(1), int64(10), now.Add(-time.Hour), now.Add(time.Hour), int64(100), int64(math.MaxInt64 - 50), nil, "Aktif",
				}}}, nil
			},
		}, defaultCfg)
		if _, err := svc.PlaceBid(ctx, 1, 2, math.MaxInt64); !errors.Is(err, ErrBidTooLow) {
			t.Fatalf("err = %v, want ErrBidTooLow", err)
		}
	})

	t.Run("amount < minBid -> ErrBidTooLow", func(t *testing.T) {
		svc, _, _ := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
					int64(1), int64(10), now.Add(-time.Hour), now.Add(time.Hour), int64(500), int64(1000), nil, "Aktif",
				}}}, nil
			},
		}, defaultCfg)
		if _, err := svc.PlaceBid(ctx, 1, 2, 1499); !errors.Is(err, ErrBidTooLow) {
			t.Fatalf("err = %v, want ErrBidTooLow", err)
		}
	})

	t.Run("seller own lot -> ErrSellerOwnLot", func(t *testing.T) {
		svc, _, _ := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				switch {
				case strings.Contains(q, "id_item"):
					return &fakeRows{cols: []string{"id_item"}, data: [][]driver.Value{{int64(20)}}}, nil
				case strings.Contains(q, "FROM sesi_lelang"):
					return &fakeRows{cols: sesiCols, data: [][]driver.Value{{int64(1), int64(10), now.Add(-time.Hour), now.Add(time.Hour), int64(500), int64(1000), nil, "Aktif"}}}, nil
				default:
					return &fakeRows{cols: []string{"id_seller"}, data: [][]driver.Value{{int64(2)}}}, nil
				}
			},
		}, defaultCfg)
		if _, err := svc.PlaceBid(ctx, 1, 2, 1500); !errors.Is(err, ErrSellerOwnLot) {
			t.Fatalf("err = %v, want ErrSellerOwnLot", err)
		}
	})

	t.Run("missing bidder, restricted account, insufficient funds", func(t *testing.T) {
		cases := []struct {
			name      string
			bidderRow []driver.Value
			holdRows  int64
			wantErr   error
		}{
			{name: "missing bidder", bidderRow: nil, wantErr: repository.ErrNotFound},
			{name: "restricted account", bidderRow: []driver.Value{int64(2), "B", "b@e.c", int64(99999), int64(0), "Diblokir", "bidder", ""}, wantErr: ErrAccountRestricted},
			{name: "insufficient funds", bidderRow: []driver.Value{int64(2), "B", "b@e.c", int64(100), int64(0), "Aktif", "bidder", ""}, holdRows: 0, wantErr: ErrInsufficientFunds},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				svc, pub, _ := newTestAuctionSvc(t, &fakeDB{
					queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
						switch {
						case strings.Contains(q, "id_item"):
							return &fakeRows{cols: []string{"id_item"}, data: [][]driver.Value{{int64(20)}}}, nil
						case strings.Contains(q, "FROM sesi_lelang"):
							return &fakeRows{cols: sesiCols, data: [][]driver.Value{{int64(1), int64(10), now.Add(-time.Hour), now.Add(time.Hour), int64(500), int64(1000), nil, "Aktif"}}}, nil
						case strings.Contains(q, "id_seller"):
							return &fakeRows{cols: []string{"id_seller"}, data: [][]driver.Value{{int64(99)}}}, nil
						default:
							if tc.bidderRow == nil {
								return &fakeRows{cols: bidderCols}, nil
							}
							return &fakeRows{cols: bidderCols, data: [][]driver.Value{tc.bidderRow}}, nil
						}
					},
					execFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
						if strings.Contains(q, "saldo_tersedia = saldo_tersedia -") {
							return fakeResult{rows: tc.holdRows}, nil
						}
						return fakeResult{rows: 1}, nil
					},
				}, defaultCfg)
				if _, err := svc.PlaceBid(ctx, 1, 2, 1500); !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if len(pub.events) != 0 {
					t.Fatalf("expected 0 events on failure, got %+v", pub.events)
				}
			})
		}
	})
}

func TestAuctionService_PlaceBid_EscrowHoldsAndAntiSnipe(t *testing.T) {
	ctx := context.Background()

	t.Run("first bid holds full amount, updates session, records bid, commits BEFORE publish", func(t *testing.T) {
		now := time.Now()
		var heldAmount int64
		var updatedPrice int64
		var updatedWinner int64
		var recordedBid int64

		svc, pub, tl := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				switch {
				case strings.Contains(q, "id_item"):
					return &fakeRows{cols: []string{"id_item"}, data: [][]driver.Value{{int64(20)}}}, nil
				case strings.Contains(q, "FROM sesi_lelang"):
					return &fakeRows{cols: sesiCols, data: [][]driver.Value{{int64(1), int64(10), now.Add(-time.Hour), now.Add(time.Hour), int64(500), int64(1000), nil, "Aktif"}}}, nil
				case strings.Contains(q, "id_seller"):
					return &fakeRows{cols: []string{"id_seller"}, data: [][]driver.Value{{int64(99)}}}, nil
				default:
					return &fakeRows{cols: bidderCols, data: [][]driver.Value{{int64(2), "Budi", "b@e.c", int64(50000), int64(0), "Aktif", "bidder", ""}}}, nil
				}
			},
			execFn: func(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
				switch {
				case strings.Contains(q, "saldo_tersedia = saldo_tersedia -"):
					heldAmount = args[0].Value.(int64)
				case strings.Contains(q, "SET harga_saat_ini ="):
					updatedPrice = args[0].Value.(int64)
					updatedWinner = args[1].Value.(int64)
				case strings.Contains(q, "INSERT INTO riwayat_bid"):
					recordedBid = args[2].Value.(int64)
				}
				return fakeResult{rows: 1}, nil
			},
		}, config.Config{AntiSnipeSeconds: 30})

		res, err := svc.PlaceBid(ctx, 1, 2, 2000)
		if err != nil {
			t.Fatalf("PlaceBid err = %v", err)
		}
		if heldAmount != 2000 || updatedPrice != 2000 || updatedWinner != 2 || recordedBid != 2000 {
			t.Fatalf("held=%d price=%d winner=%d rec=%d, want 2000/2000/2/2000", heldAmount, updatedPrice, updatedWinner, recordedBid)
		}
		if res.PreviousWinner != 0 || res.ExtendedUntil != nil {
			t.Fatalf("unexpected res: %+v", res)
		}

		snap := tl.snapshot()
		cIdx := indexOf(snap, "tx.commit")
		pIdx := indexOf(snap, "publish:"+publisher.EventBidPlaced)
		if cIdx < 0 || pIdx < 0 || cIdx >= pIdx {
			t.Fatalf("expected tx.commit before publish:bid.placed, timeline=%v", snap)
		}
		if len(pub.events) != 1 || pub.events[0].Event != publisher.EventBidPlaced {
			t.Fatalf("published events = %+v", pub.events)
		}
	})

	t.Run("outbid releases previous winner in full and holds full amount for new winner", func(t *testing.T) {
		now := time.Now()
		var releaseBidder, releaseAmt int64
		var holdBidder, holdAmt int64

		svc, _, _ := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				switch {
				case strings.Contains(q, "id_item"):
					return &fakeRows{cols: []string{"id_item"}, data: [][]driver.Value{{int64(20)}}}, nil
				case strings.Contains(q, "FROM sesi_lelang"):
					return &fakeRows{cols: sesiCols, data: [][]driver.Value{{int64(1), int64(10), now.Add(-time.Hour), now.Add(time.Hour), int64(500), int64(2000), int64(7), "Aktif"}}}, nil
				case strings.Contains(q, "id_seller"):
					return &fakeRows{cols: []string{"id_seller"}, data: [][]driver.Value{{int64(99)}}}, nil
				default:
					return &fakeRows{cols: bidderCols, data: [][]driver.Value{{int64(8), "Siti", "s@e.c", int64(50000), int64(0), "Aktif", "bidder", ""}}}, nil
				}
			},
			execFn: func(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
				switch {
				case strings.Contains(q, "saldo_tersedia = saldo_tersedia +"):
					releaseAmt = args[0].Value.(int64)
					releaseBidder = args[2].Value.(int64)
				case strings.Contains(q, "saldo_tersedia = saldo_tersedia -"):
					holdAmt = args[0].Value.(int64)
					holdBidder = args[2].Value.(int64)
				}
				return fakeResult{rows: 1}, nil
			},
		}, config.Config{AntiSnipeSeconds: 30})

		res, err := svc.PlaceBid(ctx, 1, 8, 3000)
		if err != nil {
			t.Fatalf("PlaceBid err = %v", err)
		}
		if res.PreviousWinner != 7 {
			t.Errorf("PreviousWinner = %d, want 7", res.PreviousWinner)
		}
		if releaseBidder != 7 || releaseAmt != 2000 {
			t.Errorf("release bidder=%d amt=%d, want 7, 2000", releaseBidder, releaseAmt)
		}
		if holdBidder != 8 || holdAmt != 3000 {
			t.Errorf("hold bidder=%d amt=%d, want 8, 3000", holdBidder, holdAmt)
		}
	})

	t.Run("incumbent raising own bid holds only delta", func(t *testing.T) {
		now := time.Now()
		var releaseCalled bool
		var holdAmt int64

		svc, _, _ := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				switch {
				case strings.Contains(q, "id_item"):
					return &fakeRows{cols: []string{"id_item"}, data: [][]driver.Value{{int64(20)}}}, nil
				case strings.Contains(q, "FROM sesi_lelang"):
					return &fakeRows{cols: sesiCols, data: [][]driver.Value{{int64(1), int64(10), now.Add(-time.Hour), now.Add(time.Hour), int64(500), int64(2000), int64(7), "Aktif"}}}, nil
				case strings.Contains(q, "id_seller"):
					return &fakeRows{cols: []string{"id_seller"}, data: [][]driver.Value{{int64(99)}}}, nil
				default:
					return &fakeRows{cols: bidderCols, data: [][]driver.Value{{int64(7), "Budi", "b@e.c", int64(50000), int64(2000), "Aktif", "bidder", ""}}}, nil
				}
			},
			execFn: func(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
				if strings.Contains(q, "saldo_tersedia = saldo_tersedia +") {
					releaseCalled = true
				}
				if strings.Contains(q, "saldo_tersedia = saldo_tersedia -") {
					holdAmt = args[0].Value.(int64)
				}
				return fakeResult{rows: 1}, nil
			},
		}, config.Config{AntiSnipeSeconds: 30})

		if _, err := svc.PlaceBid(ctx, 1, 7, 3200); err != nil {
			t.Fatalf("PlaceBid err = %v", err)
		}
		if releaseCalled {
			t.Error("incumbent raising own bid must not call ReleaseHold")
		}
		if holdAmt != 1200 {
			t.Errorf("hold delta = %d, want 1200 (3200 - 2000)", holdAmt)
		}
	})

	t.Run("ReleaseHold returning 0 rows wraps ErrHoldMismatch, rolls back, publishes NO event", func(t *testing.T) {
		now := time.Now()
		svc, pub, tl := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				switch {
				case strings.Contains(q, "id_item"):
					return &fakeRows{cols: []string{"id_item"}, data: [][]driver.Value{{int64(20)}}}, nil
				case strings.Contains(q, "FROM sesi_lelang"):
					return &fakeRows{cols: sesiCols, data: [][]driver.Value{{int64(1), int64(10), now.Add(-time.Hour), now.Add(time.Hour), int64(500), int64(2000), int64(7), "Aktif"}}}, nil
				case strings.Contains(q, "id_seller"):
					return &fakeRows{cols: []string{"id_seller"}, data: [][]driver.Value{{int64(99)}}}, nil
				default:
					return &fakeRows{cols: bidderCols, data: [][]driver.Value{{int64(8), "Siti", "s@e.c", int64(50000), int64(0), "Aktif", "bidder", ""}}}, nil
				}
			},
			execFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
				if strings.Contains(q, "saldo_tersedia = saldo_tersedia +") {
					return fakeResult{rows: 0}, nil
				}
				return fakeResult{rows: 1}, nil
			},
		}, config.Config{AntiSnipeSeconds: 30})

		_, err := svc.PlaceBid(ctx, 1, 8, 3000)
		if !errors.Is(err, repository.ErrHoldMismatch) {
			t.Fatalf("err = %v, want ErrHoldMismatch", err)
		}
		snap := tl.snapshot()
		if indexOf(snap, "tx.rollback") < 0 || indexOf(snap, "tx.commit") >= 0 {
			t.Fatalf("expected rollback without commit, tl=%v", snap)
		}
		if len(pub.events) != 0 {
			t.Fatalf("expected 0 events, got %+v", pub.events)
		}
	})

	t.Run("anti-snipe extension behavior", func(t *testing.T) {
		cases := []struct {
			name             string
			antiSnipeSeconds int
			remaining        time.Duration
			wantExtended     bool
		}{
			{name: "inside window extends", antiSnipeSeconds: 30, remaining: 10 * time.Second, wantExtended: true},
			{name: "outside window does not extend", antiSnipeSeconds: 30, remaining: 5 * time.Minute, wantExtended: false},
			{name: "AntiSnipeSeconds=0 never extends", antiSnipeSeconds: 0, remaining: 5 * time.Second, wantExtended: false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				now := time.Now()
				end := now.Add(tc.remaining)
				var extendSQLSeen bool
				svc, _, _ := newTestAuctionSvc(t, &fakeDB{
					queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
						switch {
						case strings.Contains(q, "id_item"):
							return &fakeRows{cols: []string{"id_item"}, data: [][]driver.Value{{int64(20)}}}, nil
						case strings.Contains(q, "FROM sesi_lelang"):
							return &fakeRows{cols: sesiCols, data: [][]driver.Value{{int64(1), int64(10), now.Add(-time.Hour), end, int64(500), int64(1000), nil, "Aktif"}}}, nil
						case strings.Contains(q, "id_seller"):
							return &fakeRows{cols: []string{"id_seller"}, data: [][]driver.Value{{int64(99)}}}, nil
						default:
							return &fakeRows{cols: bidderCols, data: [][]driver.Value{{int64(2), "B", "b@e.c", int64(50000), int64(0), "Aktif", "bidder", ""}}}, nil
						}
					},
					execFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
						if strings.Contains(q, "SET waktu_selesai =") {
							extendSQLSeen = true
						}
						return fakeResult{rows: 1}, nil
					},
				}, config.Config{AntiSnipeSeconds: tc.antiSnipeSeconds})

				res, err := svc.PlaceBid(ctx, 1, 2, 2000)
				if err != nil {
					t.Fatalf("PlaceBid err = %v", err)
				}
				if tc.wantExtended {
					if !extendSQLSeen || res.ExtendedUntil == nil || !res.ExtendedUntil.Equal(end.Add(time.Duration(tc.antiSnipeSeconds)*time.Second)) {
						t.Fatalf("expected extension by %ds from %v, got sql=%v ext=%v", tc.antiSnipeSeconds, end, extendSQLSeen, res.ExtendedUntil)
					}
				} else if extendSQLSeen || res.ExtendedUntil != nil {
					t.Fatalf("did not expect extension, got sql=%v ext=%v", extendSQLSeen, res.ExtendedUntil)
				}
			})
		}
	})
}

// --- SettleSession & SettleDue tests ------------------------------------

func TestAuctionService_SettleSession(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	cfg := config.Config{PlatformFeePct: 0.05, DefaultTaxID: 3, DefaultMetodeID: 1}

	t.Run("pre-lock LastTransaksiOfSesi DB error is propagated", func(t *testing.T) {
		dbErr := errors.New("prelock query failed")
		svc, pub, _ := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return nil, dbErr
			},
		}, cfg)
		if _, err := svc.SettleSession(ctx, 1); !errors.Is(err, dbErr) {
			t.Fatalf("err = %v, want %v", err, dbErr)
		}
		if len(pub.events) != 0 {
			t.Fatalf("unexpected events: %+v", pub.events)
		}
	})

	t.Run("pre-lock existing row returns WinnerID populated and publishes NO event", func(t *testing.T) {
		svc, pub, tl := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: trxCols, data: [][]driver.Value{{
					int64(55), "ALO-TRX-20261221100000-55", int64(1), int64(9), int64(1), int64(3),
					int64(10000), int64(500), int64(60), int64(11560), int64(9500), now, "Menunggu Serah Terima Aset", "ok",
				}}}, nil
			},
		}, cfg)
		res, err := svc.SettleSession(ctx, 1)
		if err != nil {
			t.Fatalf("SettleSession err = %v", err)
		}
		if res.TransaksiID != 55 || res.WinnerID == nil || *res.WinnerID != 9 || res.NoWinner {
			t.Fatalf("unexpected res: %+v", res)
		}
		if len(pub.events) != 0 || indexOf(tl.snapshot(), "tx.begin") >= 0 {
			t.Fatalf("should not start tx or publish events, tl=%v events=%+v", tl.snapshot(), pub.events)
		}
	})

	t.Run("concurrent race: Selesai inside tx with existing row returns existing row and publishes NO event", func(t *testing.T) {
		trxCalls := 0
		svc, pub, _ := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				switch {
				case strings.Contains(q, "FROM transaksi_escrow"):
					trxCalls++
					if trxCalls == 1 {
						return &fakeRows{cols: trxCols}, nil // pre-lock miss
					}
					return &fakeRows{cols: trxCols, data: [][]driver.Value{{
						int64(66), "ALO-TRX-20261221100000-66", int64(1), int64(12), int64(1), int64(3),
						int64(20000), int64(1000), int64(120), int64(21620), int64(19000), now, "Menunggu Serah Terima Aset", "ok",
					}}}, nil
				case strings.Contains(q, "FROM sesi_lelang"):
					return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
						int64(1), int64(10), now.Add(-time.Hour), now.Add(-time.Minute), int64(500), int64(20000), int64(12), "Selesai",
					}}}, nil
				default:
					return nil, errors.New("unexpected query: " + q)
				}
			},
		}, cfg)
		res, err := svc.SettleSession(ctx, 1)
		if err != nil {
			t.Fatalf("SettleSession err = %v", err)
		}
		if res.TransaksiID != 66 || res.WinnerID == nil || *res.WinnerID != 12 {
			t.Fatalf("unexpected res: %+v", res)
		}
		if len(pub.events) != 0 {
			t.Fatalf("must publish NO event on reused existing row, got %+v", pub.events)
		}
	})

	t.Run("Selesai with no row and Dibatalkan return ErrSessionFinalised", func(t *testing.T) {
		for _, status := range []string{"Selesai", "Dibatalkan"} {
			t.Run(status, func(t *testing.T) {
				svc, pub, _ := newTestAuctionSvc(t, &fakeDB{
					queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
						if strings.Contains(q, "FROM transaksi_escrow") {
							return &fakeRows{cols: trxCols}, nil
						}
						return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
							int64(1), int64(10), now.Add(-time.Hour), now.Add(-time.Minute), int64(500), int64(0), nil, status,
						}}}, nil
					},
				}, cfg)
				if _, err := svc.SettleSession(ctx, 1); !errors.Is(err, ErrSessionFinalised) {
					t.Fatalf("err = %v, want ErrSessionFinalised", err)
				}
				if len(pub.events) != 0 {
					t.Fatalf("unexpected events: %+v", pub.events)
				}
			})
		}
	})

	t.Run("no-winner session flips to Dibatalkan, commits BEFORE publishing auction.ended", func(t *testing.T) {
		var statusUpdated bool
		svc, pub, tl := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				if strings.Contains(q, "FROM transaksi_escrow") {
					return &fakeRows{cols: trxCols}, nil
				}
				return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
					int64(1), int64(10), now.Add(-time.Hour), now.Add(-time.Minute), int64(500), int64(1000), nil, "Aktif",
				}}}, nil
			},
			execFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
				if strings.Contains(q, "status_sesi = 'Dibatalkan'") {
					statusUpdated = true
				}
				return fakeResult{rows: 1}, nil
			},
		}, cfg)

		res, err := svc.SettleSession(ctx, 1)
		if err != nil {
			t.Fatalf("SettleSession err = %v", err)
		}
		if !res.NoWinner || !statusUpdated {
			t.Fatalf("res=%+v statusUpdated=%v", res, statusUpdated)
		}
		snap := tl.snapshot()
		cIdx := indexOf(snap, "tx.commit")
		pIdx := indexOf(snap, "publish:"+publisher.EventAuctionEnded)
		if cIdx < 0 || pIdx < 0 || cIdx >= pIdx {
			t.Fatalf("expected commit before publish:auction.ended, tl=%v", snap)
		}
		if len(pub.events) != 1 || pub.events[0].Event != publisher.EventAuctionEnded {
			t.Fatalf("events=%+v", pub.events)
		}
	})

	t.Run("winner session settles atomically, KodeTransaksi uses trxID <= 30 chars, commits BEFORE publish", func(t *testing.T) {
		var holdClosedAmt, addonDeductedAmt int64
		var insertedKode string
		var sesiSelesai bool
		var opOrder []string

		svc, pub, tl := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				switch {
				case strings.Contains(q, "COALESCE(MAX(id), 0) + 1"):
					opOrder = append(opOrder, "next_id")
					return &fakeRows{cols: []string{"next_id"}, data: [][]driver.Value{{int64(1234)}}}, nil
				case strings.Contains(q, "FROM transaksi_escrow"):
					return &fakeRows{cols: trxCols}, nil
				case strings.Contains(q, "FROM sesi_lelang"):
					return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
						int64(42), int64(10), now.Add(-time.Hour), now.Add(-time.Minute), int64(500), int64(2_000_000), int64(7), "Aktif",
					}}}, nil
				case strings.Contains(q, "FROM bidder"):
					return &fakeRows{cols: bidderCols, data: [][]driver.Value{{int64(7), "Budi", "b@e.c", int64(100_000), int64(2_000_000), "Aktif", "bidder", ""}}}, nil
				case strings.Contains(q, "FROM jenis_pajak"):
					return &fakeRows{cols: []string{"id", "persentase_tarif", "dasar_pengenaan", "id", "biaya_layanan_tetap"}, data: [][]driver.Value{{int64(3), 12.00, "biaya_aplikasi", int64(1), int64(1500)}}}, nil
				default:
					return nil, errors.New("unexpected query: " + q)
				}
			},
			execFn: func(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
				switch {
				case strings.Contains(q, "saldo_tertahan = saldo_tertahan -"):
					holdClosedAmt = args[0].Value.(int64)
				case strings.Contains(q, "saldo_tersedia = saldo_tersedia -"):
					addonDeductedAmt = args[0].Value.(int64)
				case strings.Contains(q, "INSERT INTO transaksi_escrow"):
					opOrder = append(opOrder, "insert")
					insertedKode = args[1].Value.(string)
				case strings.Contains(q, "status_sesi = 'Selesai'"):
					sesiSelesai = true
				}
				return fakeResult{rows: 1}, nil
			},
		}, cfg)

		res, err := svc.SettleSession(ctx, 42)
		if err != nil {
			t.Fatalf("SettleSession err = %v", err)
		}
		if res.TransaksiID != 1234 || res.WinnerID == nil || *res.WinnerID != 7 || res.NoWinner {
			t.Fatalf("unexpected res: %+v", res)
		}
		if holdClosedAmt != 2_000_000 || addonDeductedAmt != 13_500 || !sesiSelesai {
			t.Fatalf("holdClosed=%d addon=%d sesiSelesai=%v", holdClosedAmt, addonDeductedAmt, sesiSelesai)
		}
		if len(opOrder) != 2 || opOrder[0] != "next_id" || opOrder[1] != "insert" {
			t.Fatalf("expected NextTransaksiID before InsertTransaksi, got %v", opOrder)
		}
		if !strings.HasSuffix(insertedKode, "-1234") || !strings.HasPrefix(insertedKode, "ALO-TRX-") || len(insertedKode) > 30 {
			t.Fatalf("KodeTransaksi = %q (len=%d), want ALO-TRX-<ts>-1234 with len <= 30", insertedKode, len(insertedKode))
		}
		if res.Transaksi.CatatanTransaksi != "Pelunasan via saldo tertahan; menunggu konfirmasi serah terima aset" {
			t.Errorf("catatan = %q", res.Transaksi.CatatanTransaksi)
		}

		snap := tl.snapshot()
		cIdx := indexOf(snap, "tx.commit")
		pIdx := indexOf(snap, "publish:"+publisher.EventAuctionSettled)
		if cIdx < 0 || pIdx < 0 || cIdx >= pIdx {
			t.Fatalf("expected commit before publish:auction.settled, tl=%v", snap)
		}
		if len(pub.events) != 1 || pub.events[0].Event != publisher.EventAuctionSettled {
			t.Fatalf("events=%+v", pub.events)
		}
	})

	t.Run("insufficient free balance for add-on records pending note", func(t *testing.T) {
		svc, _, _ := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				switch {
				case strings.Contains(q, "COALESCE(MAX(id), 0) + 1"):
					return &fakeRows{cols: []string{"next_id"}, data: [][]driver.Value{{int64(88)}}}, nil
				case strings.Contains(q, "FROM transaksi_escrow"):
					return &fakeRows{cols: trxCols}, nil
				case strings.Contains(q, "FROM sesi_lelang"):
					return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
						int64(42), int64(10), now.Add(-time.Hour), now.Add(-time.Minute), int64(500), int64(2_000_000), int64(7), "Aktif",
					}}}, nil
				case strings.Contains(q, "FROM bidder"):
					return &fakeRows{cols: bidderCols, data: [][]driver.Value{{int64(7), "Budi", "b@e.c", int64(0), int64(2_000_000), "Aktif", "bidder", ""}}}, nil
				case strings.Contains(q, "FROM jenis_pajak"):
					return &fakeRows{cols: []string{"id", "persentase_tarif", "dasar_pengenaan", "id", "biaya_layanan_tetap"}, data: [][]driver.Value{{int64(3), 12.00, "biaya_aplikasi", int64(1), int64(1500)}}}, nil
				default:
					return nil, errors.New("unexpected query: " + q)
				}
			},
			execFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
				if strings.Contains(q, "saldo_tersedia = saldo_tersedia -") {
					return fakeResult{rows: 0}, nil
				}
				return fakeResult{rows: 1}, nil
			},
		}, cfg)

		res, err := svc.SettleSession(ctx, 42)
		if err != nil {
			t.Fatalf("SettleSession err = %v", err)
		}
		want := "Pelunasan pajak+layanan Rp13500 tertunda; saldo bidder 7 tidak cukup"
		if res.Transaksi.CatatanTransaksi != want {
			t.Fatalf("catatan = %q, want %q", res.Transaksi.CatatanTransaksi, want)
		}
	})

	t.Run("inconsistent hold (0 rows on hold close) rolls back and publishes NO event", func(t *testing.T) {
		svc, pub, tl := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				switch {
				case strings.Contains(q, "FROM transaksi_escrow"):
					return &fakeRows{cols: trxCols}, nil
				case strings.Contains(q, "FROM sesi_lelang"):
					return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
						int64(42), int64(10), now.Add(-time.Hour), now.Add(-time.Minute), int64(500), int64(2_000_000), int64(7), "Aktif",
					}}}, nil
				case strings.Contains(q, "FROM bidder"):
					return &fakeRows{cols: bidderCols, data: [][]driver.Value{{int64(7), "Budi", "b@e.c", int64(100_000), int64(0), "Aktif", "bidder", ""}}}, nil
				case strings.Contains(q, "FROM jenis_pajak"):
					return &fakeRows{cols: []string{"id", "persentase_tarif", "dasar_pengenaan", "id", "biaya_layanan_tetap"}, data: [][]driver.Value{{int64(3), 12.00, "biaya_aplikasi", int64(1), int64(1500)}}}, nil
				default:
					return nil, errors.New("unexpected query: " + q)
				}
			},
			execFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
				if strings.Contains(q, "saldo_tertahan = saldo_tertahan -") {
					return fakeResult{rows: 0}, nil
				}
				return fakeResult{rows: 1}, nil
			},
		}, cfg)

		if _, err := svc.SettleSession(ctx, 42); err == nil {
			t.Fatal("expected error when hold close affects 0 rows")
		}
		snap := tl.snapshot()
		if indexOf(snap, "tx.rollback") < 0 || indexOf(snap, "tx.commit") >= 0 {
			t.Fatalf("expected rollback without commit, tl=%v", snap)
		}
		if len(pub.events) != 0 {
			t.Fatalf("expected 0 events, got %+v", pub.events)
		}
	})
}

func TestAuctionService_SettleDue(t *testing.T) {
	now := time.Now()
	cfg := config.Config{PlatformFeePct: 0.05, DefaultTaxID: 3, DefaultMetodeID: 1}

	t.Run("continues settling remaining sessions when one fails", func(t *testing.T) {
		svc, pub, _ := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
				switch {
				case strings.Contains(q, "status_sesi = 'Aktif' AND waktu_selesai <="):
					return &fakeRows{cols: []string{"id"}, data: [][]driver.Value{{int64(1)}, {int64(2)}, {int64(3)}}}, nil
				case strings.Contains(q, "FROM transaksi_escrow"):
					sesiID := args[0].Value.(int64)
					if sesiID == 2 {
						return nil, fmt.Errorf("simulated failure on session 2")
					}
					return &fakeRows{cols: trxCols}, nil
				case strings.Contains(q, "FROM sesi_lelang"):
					sesiID := args[0].Value.(int64)
					return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
						sesiID, int64(10), now.Add(-time.Hour), now.Add(-time.Minute), int64(500), int64(1000), nil, "Aktif",
					}}}, nil
				default:
					return nil, errors.New("unexpected query: " + q)
				}
			},
		}, cfg)

		settled, err := svc.SettleDue(context.Background())
		if err != nil {
			t.Fatalf("SettleDue err = %v", err)
		}
		if settled != 2 {
			t.Fatalf("settled = %d, want 2 (sessions 1 and 3)", settled)
		}
		if len(pub.events) != 2 {
			t.Fatalf("published = %d, want 2", len(pub.events))
		}
	})

	t.Run("stops promptly and returns context.Canceled when context is cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		var settledIDs []int64

		svc, pub, _ := newTestAuctionSvc(t, &fakeDB{
			queryFn: func(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
				switch {
				case strings.Contains(q, "status_sesi = 'Aktif' AND waktu_selesai <="):
					return &fakeRows{cols: []string{"id"}, data: [][]driver.Value{{int64(1)}, {int64(2)}, {int64(3)}}}, nil
				case strings.Contains(q, "FROM transaksi_escrow"):
					return &fakeRows{cols: trxCols}, nil
				case strings.Contains(q, "FROM sesi_lelang"):
					sesiID := args[0].Value.(int64)
					settledIDs = append(settledIDs, sesiID)
					return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
						sesiID, int64(10), now.Add(-time.Hour), now.Add(-time.Minute), int64(500), int64(1000), nil, "Aktif",
					}}}, nil
				default:
					return nil, errors.New("unexpected query: " + q)
				}
			},
		}, cfg)
		pub.onPublish = func(publisher.EventEnvelope) {
			cancel()
		}

		settled, err := svc.SettleDue(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if settled != 1 || len(settledIDs) != 1 {
			t.Fatalf("settled=%d ids=%v, want 1 session settled before cancellation", settled, settledIDs)
		}
	})
}
