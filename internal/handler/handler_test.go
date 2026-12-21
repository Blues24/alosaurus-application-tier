package handler

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"alosaurus-backend-go/internal/config"
	"alosaurus-backend-go/internal/database"
	"alosaurus-backend-go/internal/domain"
	"alosaurus-backend-go/internal/publisher"
	"alosaurus-backend-go/internal/repository"
	"alosaurus-backend-go/internal/service"
)

// --- local sql/driver fake ----------------------------------------------

type fakeDB struct {
	queryFn func(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error)
	execFn  func(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error)
}

func newTestHarness(t *testing.T, f *fakeDB) (*Handler, *service.AuthService, http.Handler) {
	t.Helper()
	sqlDB := sql.OpenDB(&fakeConnector{f: f})
	t.Cleanup(func() { _ = sqlDB.Close() })

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	bRepo := repository.NewBidderRepo(sqlDB)
	sRepo := repository.NewSessionRepo(sqlDB)
	eRepo := repository.NewEscrowRepo(sqlDB)
	auth := service.NewAuthService(bRepo, "test-secret", time.Hour, log)
	cfg := config.Config{
		AntiSnipeSeconds: 30,
		PlatformFeePct:   0.05,
		DefaultTaxID:     3,
		DefaultMetodeID:  1,
	}
	auction := service.NewAuctionService(&database.DB{DB: sqlDB}, bRepo, sRepo, eRepo, publisher.NoopPublisher{}, cfg, log)
	h := NewHandler(auction, sRepo, bRepo, auth)
	return h, auth, h.Mux()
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
func (c *fakeConn) Begin() (driver.Tx, error)           { return &fakeTx{}, nil }
func (c *fakeConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &fakeTx{}, nil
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

type fakeTx struct{}

func (*fakeTx) Commit() error   { return nil }
func (*fakeTx) Rollback() error { return nil }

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

func assertErrorResponse(t *testing.T, rec *httptest.ResponseRecorder, wantCode int) apiError {
	t.Helper()
	if rec.Code != wantCode {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, wantCode, rec.Body.String())
	}
	ct := rec.Header().Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json...", ct)
	}
	var ae apiError
	if err := json.NewDecoder(rec.Body).Decode(&ae); err != nil {
		t.Fatalf("decode error JSON: %v (body: %s)", err, rec.Body.String())
	}
	if ae.Code != wantCode {
		t.Errorf("json code = %d, want %d", ae.Code, wantCode)
	}
	return ae
}

func mustToken(t *testing.T, auth *service.AuthService, bidderID int) string {
	t.Helper()
	tok, err := auth.Issue(bidderID)
	if err != nil {
		t.Fatalf("Issue(%d): %v", bidderID, err)
	}
	return tok
}

// --- Middleware tests ---------------------------------------------------

func TestMiddleware_Logging(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))

	cases := []struct {
		name       string
		writeCode  int
		wantStatus string
	}{
		{name: "default 200", writeCode: 0, wantStatus: "status=200"},
		{name: "explicit 201", writeCode: http.StatusCreated, wantStatus: "status=201"},
		{name: "explicit 404", writeCode: http.StatusNotFound, wantStatus: "status=404"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf.Reset()
			h := Logging(log)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.writeCode != 0 {
					w.WriteHeader(tc.writeCode)
				}
				_, _ = w.Write([]byte("ok"))
			}))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
			if !strings.Contains(buf.String(), tc.wantStatus) {
				t.Errorf("log = %q, want %q", buf.String(), tc.wantStatus)
			}
		})
	}
}

func TestMiddleware_Recovery(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := Recovery(log)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic", nil))

	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", rec.Header().Get("X-Content-Type-Options"))
	}
	ae := assertErrorResponse(t, rec, http.StatusInternalServerError)
	if ae.Message != "internal error" {
		t.Errorf("message = %q, want internal error", ae.Message)
	}
}

func TestMiddleware_CORS(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	t.Run("default wildcard without Origin", func(t *testing.T) {
		rec := httptest.NewRecorder()
		CORS()(okHandler).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
			t.Errorf("ACAO = %q, want *", got)
		}
	})

	t.Run("allowlist match reflects origin and sets Vary", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Origin", "https://app.example.com")
		CORS("https://app.example.com")(okHandler).ServeHTTP(rec, req)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.com" {
			t.Errorf("ACAO = %q, want https://app.example.com", got)
		}
		if got := rec.Header().Get("Vary"); got != "Origin" {
			t.Errorf("Vary = %q, want Origin", got)
		}
	})

	t.Run("allowlist miss omits ACAO", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Origin", "https://evil.example.com")
		CORS("https://app.example.com")(okHandler).ServeHTTP(rec, req)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("ACAO = %q, want empty", got)
		}
	})

	t.Run("OPTIONS preflight returns 204", func(t *testing.T) {
		called := false
		inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true })
		rec := httptest.NewRecorder()
		CORS()(inner).ServeHTTP(rec, httptest.NewRequest(http.MethodOptions, "/api/v1/auctions", nil))
		if rec.Code != http.StatusNoContent {
			t.Errorf("status = %d, want 204", rec.Code)
		}
		if called {
			t.Error("OPTIONS preflight must not call inner handler")
		}
	})
}

func TestMiddleware_ApplyOrder(t *testing.T) {
	var order []string
	mk := func(name string) Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order = append(order, name+"-in")
				next.ServeHTTP(w, r)
				order = append(order, name+"-out")
			})
		}
	}
	h := Apply(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		order = append(order, "handler")
	}), mk("m1"), mk("m2"), mk("m3"))

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	want := []string{"m1-in", "m2-in", "m3-in", "handler", "m3-out", "m2-out", "m1-out"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", order, want)
	}
}

// --- REST Handler tests -------------------------------------------------

func TestHandler_Health(t *testing.T) {
	_, _, mux := newTestHarness(t, &fakeDB{})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var got map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got["status"] != "ok" {
		t.Fatalf("got = %+v", got)
	}
}

func TestHandler_Login(t *testing.T) {
	bidderCols := []string{"id", "nama_bidder", "email", "saldo_tersedia", "saldo_tertahan", "status_akun", "role", "password_hash"}
	pwHash, err := bcrypt.GenerateFromPassword([]byte("secret123"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}

	t.Run("invalid JSON -> 400", func(t *testing.T) {
		_, _, mux := newTestHarness(t, &fakeDB{})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader("{bad")))
		assertErrorResponse(t, rec, http.StatusBadRequest)
	})

	t.Run("oversized body -> 413", func(t *testing.T) {
		_, _, mux := newTestHarness(t, &fakeDB{})
		big := `{"bidderId":1,"email":"` + strings.Repeat("a", maxRequestBodyBytes+10) + `","password":"secret123"}`
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(big)))
		assertErrorResponse(t, rec, http.StatusRequestEntityTooLarge)
	})

	t.Run("missing bidderId, email, or password -> 400", func(t *testing.T) {
		_, _, mux := newTestHarness(t, &fakeDB{})
		for _, body := range []string{`{"bidderId":0,"email":"a@b.c","password":"p"}`, `{"bidderId":1,"email":"","password":"p"}`, `{"bidderId":1,"email":"a@b.c","password":""}`} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body)))
			assertErrorResponse(t, rec, http.StatusBadRequest)
		}
	})

	t.Run("wrong email -> 401", func(t *testing.T) {
		_, _, mux := newTestHarness(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{
					cols: bidderCols,
					data: [][]driver.Value{{int64(1), "Budi", "real@example.com", int64(1000), int64(0), "Aktif", "bidder", string(pwHash)}},
				}, nil
			},
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"bidderId":1,"email":"wrong@example.com","password":"secret123"}`)))
		assertErrorResponse(t, rec, http.StatusUnauthorized)
	})

	t.Run("wrong password -> 401", func(t *testing.T) {
		_, _, mux := newTestHarness(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{
					cols: bidderCols,
					data: [][]driver.Value{{int64(1), "Budi", "real@example.com", int64(1000), int64(0), "Aktif", "bidder", string(pwHash)}},
				}, nil
			},
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"bidderId":1,"email":"real@example.com","password":"bad"}`)))
		assertErrorResponse(t, rec, http.StatusUnauthorized)
	})

	t.Run("missing bidder -> 401", func(t *testing.T) {
		_, _, mux := newTestHarness(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: bidderCols}, nil
			},
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"bidderId":99,"email":"a@b.c","password":"secret123"}`)))
		assertErrorResponse(t, rec, http.StatusUnauthorized)
	})

	t.Run("DB error -> 500 redacted", func(t *testing.T) {
		_, _, mux := newTestHarness(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return nil, errors.New("secret-db-password-leak")
			},
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"bidderId":1,"email":"a@b.c","password":"secret123"}`)))
		ae := assertErrorResponse(t, rec, http.StatusInternalServerError)
		if ae.Message != "internal error" || strings.Contains(rec.Body.String(), "secret-db-password-leak") {
			t.Fatalf("500 error leaked details: %s", rec.Body.String())
		}
	})

	t.Run("success -> 200 and omits password_hash", func(t *testing.T) {
		_, _, mux := newTestHarness(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{
					cols: bidderCols,
					data: [][]driver.Value{{int64(5), "Budi", "budi@example.com", int64(50000), int64(0), "Aktif", "operator", string(pwHash)}},
				}, nil
			},
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"bidderId":5,"email":"budi@example.com","password":"secret123"}`)))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), string(pwHash)) || strings.Contains(rec.Body.String(), "password_hash") {
			t.Fatalf("login response leaked password hash: %s", rec.Body.String())
		}
		var res service.AuthResult
		if err := json.NewDecoder(rec.Body).Decode(&res); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if res.Token == "" || res.Bidder == nil || res.Bidder.ID != 5 || res.Bidder.Role != "operator" {
			t.Fatalf("unexpected AuthResult: %+v", res)
		}
	})
}

func TestHandler_AuthChecksAndPathID(t *testing.T) {
	_, auth, mux := newTestHarness(t, &fakeDB{})

	// Expired token service.
	expiredAuth := service.NewAuthService(nil, "test-secret", -time.Minute, nil)
	expiredTok, err := expiredAuth.Issue(1)
	if err != nil {
		t.Fatalf("Issue expired: %v", err)
	}

	t.Run("auth failures -> 401", func(t *testing.T) {
		cases := []struct {
			name   string
			header string
		}{
			{name: "missing header", header: ""},
			{name: "non-Bearer prefix", header: "Basic abc"},
			{name: "invalid token", header: "Bearer not.a.token"},
			{name: "expired token", header: "Bearer " + expiredTok},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, "/api/v1/bidder/me", nil)
				if tc.header != "" {
					req.Header.Set("Authorization", tc.header)
				}
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				assertErrorResponse(t, rec, http.StatusUnauthorized)
			})
		}
	})

	t.Run("invalid pathID -> 400", func(t *testing.T) {
		tok := mustToken(t, auth, 1)
		for _, bad := range []string{"abc", "0", "-5"} {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/auctions/"+bad, nil)
			req.Header.Set("Authorization", "Bearer "+tok)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			assertErrorResponse(t, rec, http.StatusBadRequest)
		}
	})
}

func TestHandler_BidderMe(t *testing.T) {
	t.Run("200", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{
					cols: []string{"id", "nama_bidder", "email", "saldo_tersedia", "saldo_tertahan", "status_akun", "role", "password_hash"},
					data: [][]driver.Value{{int64(2), "Ani", "ani@example.com", int64(9000), int64(100), "Aktif", "bidder", ""}},
				}, nil
			},
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/bidder/me", nil)
		req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, 2))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var b domain.Bidder
		if err := json.NewDecoder(rec.Body).Decode(&b); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if b.ID != 2 || b.NamaBidder != "Ani" {
			t.Fatalf("got %+v", b)
		}
	})

	t.Run("404", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: []string{"id", "nama_bidder", "email", "saldo_tersedia", "saldo_tertahan", "status_akun", "role", "password_hash"}}, nil
			},
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/bidder/me", nil)
		req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, 2))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusNotFound)
	})

	t.Run("500 redacted", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return nil, errors.New("internal-dsn-leak")
			},
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/bidder/me", nil)
		req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, 2))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		ae := assertErrorResponse(t, rec, http.StatusInternalServerError)
		if ae.Message != "internal error" || strings.Contains(rec.Body.String(), "internal-dsn-leak") {
			t.Fatalf("leaked error: %s", rec.Body.String())
		}
	})
}

func TestHandler_AuctionsListAndGet(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	later := now.Add(time.Hour)
	cols := []string{"id", "id_kurasi_lot", "waktu_mulai", "waktu_selesai", "kelipatan_bid", "harga_saat_ini", "id_pemenang_sementara", "status_sesi"}

	t.Run("GET /api/v1/auctions empty encodes as []", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols}, nil
			},
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auctions", nil)
		req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, 1))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
			t.Fatalf("code=%d body=%q, want 200 []", rec.Code, rec.Body.String())
		}
	})

	t.Run("GET /api/v1/auctions populated", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols, data: [][]driver.Value{{int64(1), int64(10), now, later, int64(500), int64(1000), nil, "Aktif"}}}, nil
			},
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auctions", nil)
		req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, 1))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		var list []domain.SesiLelang
		if err := json.NewDecoder(rec.Body).Decode(&list); err != nil || len(list) != 1 || list[0].ID != 1 {
			t.Fatalf("list=%+v err=%v", list, err)
		}
	})

	t.Run("GET /api/v1/auctions/{id} 200 and 404", func(t *testing.T) {
		detailCols := []string{
			"s.id", "s.id_kurasi_lot", "s.waktu_mulai", "s.waktu_selesai", "s.kelipatan_bid",
			"s.harga_saat_ini", "s.id_pemenang_sementara", "s.status_sesi",
			"i.id", "i.kode_item", "i.id_seller", "i.id_kategori", "i.id_platform", "i.id_rarity",
			"i.nama_item", "i.harga_dasar", "i.stok", "i.status",
			"k.id", "k.id_item", "k.id_jalur_penjualan", "k.status_kurasi", "k.status_lot", "k.catatan_kurator",
		}
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: detailCols, data: [][]driver.Value{{
					int64(3), int64(10), now, later, int64(1000), int64(5000), nil, "Aktif",
					int64(20), "ITM-3", int64(5), int64(1), int64(2), int64(3), "Sword", int64(5000), int64(1), "Aktif",
					int64(10), int64(20), int64(1), "Disetujui", "Siap Lelang", nil,
				}}}, nil
			},
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auctions/3", nil)
		req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, 1))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}

		_, authNF, muxNF := newTestHarness(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: detailCols}, nil
			},
		})
		reqNF := httptest.NewRequest(http.MethodGet, "/api/v1/auctions/99", nil)
		reqNF.Header.Set("Authorization", "Bearer "+mustToken(t, authNF, 1))
		recNF := httptest.NewRecorder()
		muxNF.ServeHTTP(recNF, reqNF)
		assertErrorResponse(t, recNF, http.StatusNotFound)
	})
}

func TestHandler_PlaceBid(t *testing.T) {
	now := time.Now()
	start := now.Add(-time.Hour)
	end := now.Add(time.Hour)
	sesiCols := []string{"id", "id_kurasi_lot", "waktu_mulai", "waktu_selesai", "kelipatan_bid", "harga_saat_ini", "id_pemenang_sementara", "status_sesi"}
	bidderCols := []string{"id", "nama_bidder", "email", "saldo_tersedia", "saldo_tertahan", "status_akun", "role", "password_hash"}

	t.Run("invalid JSON -> 400 and oversized -> 413", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{})
		tok := mustToken(t, auth, 1)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/auctions/1/bids", strings.NewReader("{bad"))
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusBadRequest)

		big := `{"amount":` + strings.Repeat("1", maxRequestBodyBytes+10) + `}`
		reqBig := httptest.NewRequest(http.MethodPost, "/api/v1/auctions/1/bids", strings.NewReader(big))
		reqBig.Header.Set("Authorization", "Bearer "+tok)
		recBig := httptest.NewRecorder()
		mux.ServeHTTP(recBig, reqBig)
		assertErrorResponse(t, recBig, http.StatusRequestEntityTooLarge)
	})

	type bidScenario struct {
		name       string
		bidderID   int
		body       string
		statusSesi string
		sellerID   int64
		bidderRow  []driver.Value // nil -> ErrNotFound
		holdRows   int64
		sesiFound  bool
		wantCode   int
	}

	scenarios := []bidScenario{
		{
			name:     "bid too low (non-positive) -> 422",
			bidderID: 2,
			body:     `{"amount":0}`,
			wantCode: http.StatusUnprocessableEntity,
		},
		{
			name:      "missing session -> 404",
			bidderID:  2,
			body:      `{"amount":2000}`,
			sesiFound: false,
			wantCode:  http.StatusNotFound,
		},
		{
			name:       "inactive session -> 409",
			bidderID:   2,
			body:       `{"amount":2000}`,
			sesiFound:  true,
			statusSesi: "Selesai",
			wantCode:   http.StatusConflict,
		},
		{
			name:       "bid below minimum -> 422",
			bidderID:   2,
			body:       `{"amount":1100}`,
			sesiFound:  true,
			statusSesi: "Aktif",
			wantCode:   http.StatusUnprocessableEntity,
		},
		{
			name:       "seller own lot -> 403",
			bidderID:   5,
			body:       `{"amount":2000}`,
			sesiFound:  true,
			statusSesi: "Aktif",
			sellerID:   5,
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "missing bidder -> 404",
			bidderID:   2,
			body:       `{"amount":2000}`,
			sesiFound:  true,
			statusSesi: "Aktif",
			sellerID:   99,
			bidderRow:  nil,
			wantCode:   http.StatusNotFound,
		},
		{
			name:       "restricted account -> 403",
			bidderID:   2,
			body:       `{"amount":2000}`,
			sesiFound:  true,
			statusSesi: "Aktif",
			sellerID:   99,
			bidderRow:  []driver.Value{int64(2), "Budi", "b@e.com", int64(50000), int64(0), "Ditangguhkan", "bidder", ""},
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "insufficient balance -> 402",
			bidderID:   2,
			body:       `{"amount":2000}`,
			sesiFound:  true,
			statusSesi: "Aktif",
			sellerID:   99,
			bidderRow:  []driver.Value{int64(2), "Budi", "b@e.com", int64(100), int64(0), "Aktif", "bidder", ""},
			holdRows:   0,
			wantCode:   http.StatusPaymentRequired,
		},
		{
			name:       "success -> 201",
			bidderID:   2,
			body:       `{"amount":2000}`,
			sesiFound:  true,
			statusSesi: "Aktif",
			sellerID:   99,
			bidderRow:  []driver.Value{int64(2), "Budi", "b@e.com", int64(50000), int64(0), "Aktif", "bidder", ""},
			holdRows:   1,
			wantCode:   http.StatusCreated,
		},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			f := &fakeDB{
				queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
					switch {
					case strings.Contains(q, "FROM sesi_lelang WHERE id ="):
						if !sc.sesiFound {
							return &fakeRows{cols: sesiCols}, nil
						}
						return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
							int64(1), int64(10), start, end, int64(500), int64(1000), nil, sc.statusSesi,
						}}}, nil
					case strings.Contains(q, "k.id_item"):
						return &fakeRows{cols: []string{"id_item"}, data: [][]driver.Value{{int64(20)}}}, nil
					case strings.Contains(q, "id_seller"):
						return &fakeRows{cols: []string{"id_seller"}, data: [][]driver.Value{{sc.sellerID}}}, nil
					case strings.Contains(q, "FROM bidder"):
						if sc.bidderRow == nil {
							return &fakeRows{cols: bidderCols}, nil
						}
						return &fakeRows{cols: bidderCols, data: [][]driver.Value{sc.bidderRow}}, nil
					default:
						return nil, errors.New("unexpected query: " + q)
					}
				},
				execFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
					if strings.Contains(q, "saldo_tersedia = saldo_tersedia -") {
						return fakeResult{rows: sc.holdRows}, nil
					}
					return fakeResult{rows: 1}, nil
				},
			}
			_, auth, mux := newTestHarness(t, f)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auctions/1/bids", strings.NewReader(sc.body))
			req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, sc.bidderID))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if sc.wantCode == http.StatusCreated {
				if rec.Code != http.StatusCreated {
					t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
				}
				var res service.BidResult
				if err := json.NewDecoder(rec.Body).Decode(&res); err != nil || res.Amount != 2000 {
					t.Fatalf("res=%+v err=%v", res, err)
				}
				return
			}
			assertErrorResponse(t, rec, sc.wantCode)
		})
	}
}

func TestHandler_AuctionBids(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	bidCols := []string{"id", "id_sesi_lelang", "id_bidder", "nominal_bid", "waktu_bid"}

	t.Run("nonexistent session -> 404", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: []string{"1"}}, nil
			},
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auctions/1/bids", nil)
		req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, 1))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusNotFound)
	})

	t.Run("existing session with no bids -> 200 []", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				if strings.Contains(q, "SELECT 1 FROM sesi_lelang") {
					return &fakeRows{cols: []string{"1"}, data: [][]driver.Value{{int64(1)}}}, nil
				}
				return &fakeRows{cols: bidCols}, nil
			},
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auctions/1/bids", nil)
		req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, 1))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
			t.Fatalf("code=%d body=%q, want 200 []", rec.Code, rec.Body.String())
		}
	})

	t.Run("populated -> 200", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				if strings.Contains(q, "SELECT 1 FROM sesi_lelang") {
					return &fakeRows{cols: []string{"1"}, data: [][]driver.Value{{int64(1)}}}, nil
				}
				return &fakeRows{cols: bidCols, data: [][]driver.Value{{int64(10), int64(1), int64(7), int64(5000), now}}}, nil
			},
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auctions/1/bids", nil)
		req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, 1))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		var bids []domain.RiwayatBid
		if err := json.NewDecoder(rec.Body).Decode(&bids); err != nil || len(bids) != 1 || bids[0].NominalBid != 5000 {
			t.Fatalf("bids=%+v err=%v", bids, err)
		}
	})
}

func TestHandler_SettleAndEscrow(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	later := now.Add(time.Hour)
	bidderCols := []string{"id", "nama_bidder", "email", "saldo_tersedia", "saldo_tertahan", "status_akun", "role", "password_hash"}
	trxCols := []string{"id", "kode_transaksi", "id_sesi_lelang", "id_bidder", "id_metode_pembayaran", "id_jenis_pajak", "harga_terbentuk", "biaya_aplikasi", "nominal_pajak", "total_bayar_bidder", "dana_bersih_seller", "waktu_transaksi", "status_serah_terima", "catatan_transaksi"}
	sesiCols := []string{"id", "id_kurasi_lot", "waktu_mulai", "waktu_selesai", "kelipatan_bid", "harga_saat_ini", "id_pemenang_sementara", "status_sesi"}
	opRow := func(role string) driver.Rows {
		return &fakeRows{cols: bidderCols, data: [][]driver.Value{{int64(1), "Op", "op@e.c", int64(0), int64(0), "Aktif", role, ""}}}
	}

	t.Run("regular bidder forbidden on settle and escrow", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				if strings.Contains(q, "FROM bidder") {
					return opRow("bidder"), nil
				}
				return nil, errors.New("unexpected query: " + q)
			},
		})
		tok := mustToken(t, auth, 1)
		for _, tc := range []struct{ method, path string }{
			{http.MethodPost, "/api/v1/auctions/1/settle"},
			{http.MethodGet, "/api/v1/escrow/77"},
		} {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("Authorization", "Bearer "+tok)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			assertErrorResponse(t, rec, http.StatusForbidden)
		}
	})

	t.Run("POST /api/v1/auctions/{id}/settle 200 (operator)", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				if strings.Contains(q, "FROM bidder") {
					return opRow("operator"), nil
				}
				if strings.Contains(q, "FROM transaksi_escrow") {
					return &fakeRows{cols: trxCols, data: [][]driver.Value{{
						int64(77), "ALO-TRX-20261221100000-77", int64(1), int64(5), int64(1), int64(3),
						int64(10000), int64(500), int64(60), int64(11560), int64(9500), now, "Menunggu Serah Terima Aset", "ok",
					}}}, nil
				}
				return nil, errors.New("unexpected query: " + q)
			},
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auctions/1/settle", nil)
		req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, 1))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		var res service.SettlementResult
		if err := json.NewDecoder(rec.Body).Decode(&res); err != nil || res.TransaksiID != 77 {
			t.Fatalf("res=%+v err=%v", res, err)
		}
	})

	t.Run("POST /api/v1/auctions/{id}/settle 404 (admin)", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				if strings.Contains(q, "FROM bidder") {
					return opRow("admin"), nil
				}
				if strings.Contains(q, "FROM transaksi_escrow") {
					return &fakeRows{cols: trxCols}, nil
				}
				return &fakeRows{cols: sesiCols}, nil
			},
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auctions/99/settle", nil)
		req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, 1))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusNotFound)
	})

	t.Run("POST /api/v1/auctions/{id}/settle 409 ErrSessionFinalised", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				if strings.Contains(q, "FROM bidder") {
					return opRow("operator"), nil
				}
				if strings.Contains(q, "FROM transaksi_escrow") {
					return &fakeRows{cols: trxCols}, nil
				}
				return &fakeRows{cols: sesiCols, data: [][]driver.Value{{
					int64(1), int64(10), now, later, int64(500), int64(0), nil, "Dibatalkan",
				}}}, nil
			},
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auctions/1/settle", nil)
		req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, 1))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusConflict)
	})

	t.Run("GET /api/v1/escrow/{id} 200 and 404 (operator)", func(t *testing.T) {
		_, auth, mux := newTestHarness(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				if strings.Contains(q, "FROM bidder") {
					return opRow("operator"), nil
				}
				return &fakeRows{cols: trxCols, data: [][]driver.Value{{
					int64(77), "ALO-TRX-77", int64(1), int64(5), int64(1), int64(3),
					int64(10000), int64(500), int64(60), int64(11560), int64(9500), now, "Menunggu Serah Terima Aset", "ok",
				}}}, nil
			},
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/escrow/77", nil)
		req.Header.Set("Authorization", "Bearer "+mustToken(t, auth, 1))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}

		_, authNF, muxNF := newTestHarness(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				if strings.Contains(q, "FROM bidder") {
					return opRow("operator"), nil
				}
				return &fakeRows{cols: trxCols}, nil
			},
		})
		reqNF := httptest.NewRequest(http.MethodGet, "/api/v1/escrow/999", nil)
		reqNF.Header.Set("Authorization", "Bearer "+mustToken(t, authNF, 1))
		recNF := httptest.NewRecorder()
		muxNF.ServeHTTP(recNF, reqNF)
		assertErrorResponse(t, recNF, http.StatusNotFound)
	})
}
