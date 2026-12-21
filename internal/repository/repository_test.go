package repository

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"alosaurus-backend-go/internal/domain"
)

// --- minimal in-memory sql/driver fake ---------------------------------

type fakeDB struct {
	queryFn func(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error)
	execFn  func(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error)
}

func openFakeDB(t *testing.T, f *fakeDB) *sql.DB {
	t.Helper()
	db := sql.OpenDB(&fakeConnector{f: f})
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type fakeConnector struct{ f *fakeDB }

func (c *fakeConnector) Connect(context.Context) (driver.Conn, error) {
	return &fakeConn{f: c.f}, nil
}
func (c *fakeConnector) Driver() driver.Driver { return fakeDriver{} }

type fakeDriver struct{}

func (fakeDriver) Open(string) (driver.Conn, error) { return nil, errors.New("not supported") }

type fakeConn struct{ f *fakeDB }

func (c *fakeConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not supported") }
func (c *fakeConn) Close() error                        { return nil }
func (c *fakeConn) Begin() (driver.Tx, error)           { return &fakeTx{}, nil }
func (c *fakeConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &fakeTx{}, nil
}
func (c *fakeConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if c.f.execFn == nil {
		return nil, errors.New("unexpected exec: " + query)
	}
	return c.f.execFn(ctx, query, args)
}
func (c *fakeConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if c.f.queryFn == nil {
		return nil, errors.New("unexpected query: " + query)
	}
	return c.f.queryFn(ctx, query, args)
}

type fakeTx struct{}

func (*fakeTx) Commit() error   { return nil }
func (*fakeTx) Rollback() error { return nil }

type fakeResult struct {
	rows    int64
	rowsErr error
}

func (r fakeResult) LastInsertId() (int64, error) { return 0, nil }
func (r fakeResult) RowsAffected() (int64, error) { return r.rows, r.rowsErr }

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

func mustBegin(t *testing.T, db *sql.DB) *sql.Tx {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("db.Begin: %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	return tx
}

// --- BidderRepo tests ---------------------------------------------------

func TestBidderRepo_GetAndGetForUpdate(t *testing.T) {
	ctx := context.Background()
	dbErr := errors.New("db down")

	t.Run("Get found", func(t *testing.T) {
		db := openFakeDB(t, &fakeDB{
			queryFn: func(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
				if strings.Contains(q, "FOR UPDATE") {
					t.Errorf("Get should not use FOR UPDATE: %s", q)
				}
				if len(args) != 1 || args[0].Value != int64(7) {
					t.Errorf("args = %+v", args)
				}
				return &fakeRows{
					cols: []string{"id", "nama_bidder", "email", "saldo_tersedia", "saldo_tertahan", "status_akun", "role", "password_hash"},
					data: [][]driver.Value{{int64(7), "Budi", "budi@example.com", int64(1000), int64(200), "Aktif", "operator", "$2a$04$hash"}},
				}, nil
			},
		})
		b, err := NewBidderRepo(db).Get(ctx, 7)
		if err != nil {
			t.Fatalf("Get err = %v", err)
		}
		if b.ID != 7 || b.NamaBidder != "Budi" || b.Email != "budi@example.com" || b.SaldoTersedia != 1000 || b.SaldoTertahan != 200 || b.StatusAkun != "Aktif" || b.Role != "operator" || b.PasswordHash != "$2a$04$hash" {
			t.Fatalf("got bidder %+v", b)
		}
	})

	t.Run("Get ErrNotFound", func(t *testing.T) {
		db := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: []string{"id", "nama_bidder", "email", "saldo_tersedia", "saldo_tertahan", "status_akun", "role", "password_hash"}}, nil
			},
		})
		if _, err := NewBidderRepo(db).Get(ctx, 99); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("Get DB error", func(t *testing.T) {
		db := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return nil, dbErr
			},
		})
		if _, err := NewBidderRepo(db).Get(ctx, 99); !errors.Is(err, dbErr) {
			t.Fatalf("err = %v, want %v", err, dbErr)
		}
	})

	t.Run("GetForUpdate found", func(t *testing.T) {
		db := openFakeDB(t, &fakeDB{
			queryFn: func(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
				if !strings.Contains(q, "FOR UPDATE") {
					t.Errorf("GetForUpdate missing FOR UPDATE: %s", q)
				}
				return &fakeRows{
					cols: []string{"id", "nama_bidder", "email", "saldo_tersedia", "saldo_tertahan", "status_akun", "role", "password_hash"},
					data: [][]driver.Value{{int64(8), "Siti", "siti@example.com", int64(5000), int64(0), "Aktif", "bidder", "$2a$04$hash2"}},
				}, nil
			},
		})
		tx := mustBegin(t, db)
		b, err := NewBidderRepo(db).GetForUpdate(ctx, tx, 8)
		if err != nil {
			t.Fatalf("GetForUpdate err = %v", err)
		}
		if b.ID != 8 || b.Email != "siti@example.com" || b.Role != "bidder" || b.PasswordHash != "$2a$04$hash2" {
			t.Fatalf("got %+v", b)
		}
	})

	t.Run("GetForUpdate ErrNotFound", func(t *testing.T) {
		db := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: []string{"id", "nama_bidder", "email", "saldo_tersedia", "saldo_tertahan", "status_akun", "role", "password_hash"}}, nil
			},
		})
		tx := mustBegin(t, db)
		if _, err := NewBidderRepo(db).GetForUpdate(ctx, tx, 8); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
}

func TestBidderRepo_HoldFundsAndReleaseHold(t *testing.T) {
	ctx := context.Background()
	dbErr := errors.New("exec fail")

	t.Run("HoldFunds 1 row and 0 rows", func(t *testing.T) {
		for _, rows := range []int64{1, 0} {
			db := openFakeDB(t, &fakeDB{
				execFn: func(_ context.Context, _ string, args []driver.NamedValue) (driver.Result, error) {
					if len(args) != 4 || args[0].Value != int64(500) || args[2].Value != int64(3) {
						t.Errorf("unexpected args: %+v", args)
					}
					return fakeResult{rows: rows}, nil
				},
			})
			tx := mustBegin(t, db)
			n, err := NewBidderRepo(db).HoldFunds(ctx, tx, 3, 500)
			if err != nil {
				t.Fatalf("HoldFunds err = %v", err)
			}
			if n != rows {
				t.Fatalf("rows = %d, want %d", n, rows)
			}
		}
	})

	t.Run("ReleaseHold 1 row", func(t *testing.T) {
		db := openFakeDB(t, &fakeDB{
			execFn: func(context.Context, string, []driver.NamedValue) (driver.Result, error) {
				return fakeResult{rows: 1}, nil
			},
		})
		tx := mustBegin(t, db)
		if err := NewBidderRepo(db).ReleaseHold(ctx, tx, 3, 500); err != nil {
			t.Fatalf("ReleaseHold err = %v", err)
		}
	})

	t.Run("ReleaseHold 0 rows returns ErrHoldMismatch", func(t *testing.T) {
		db := openFakeDB(t, &fakeDB{
			execFn: func(context.Context, string, []driver.NamedValue) (driver.Result, error) {
				return fakeResult{rows: 0}, nil
			},
		})
		tx := mustBegin(t, db)
		if err := NewBidderRepo(db).ReleaseHold(ctx, tx, 3, 500); !errors.Is(err, ErrHoldMismatch) {
			t.Fatalf("err = %v, want ErrHoldMismatch", err)
		}
	})

	t.Run("ReleaseHold DB error", func(t *testing.T) {
		db := openFakeDB(t, &fakeDB{
			execFn: func(context.Context, string, []driver.NamedValue) (driver.Result, error) {
				return nil, dbErr
			},
		})
		tx := mustBegin(t, db)
		if err := NewBidderRepo(db).ReleaseHold(ctx, tx, 3, 500); !errors.Is(err, dbErr) {
			t.Fatalf("err = %v, want %v", err, dbErr)
		}
	})
}

// --- EscrowRepo tests ---------------------------------------------------

func TestEscrowRepo(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	t.Run("LoadTaxRule converts pct and handles ErrNotFound", func(t *testing.T) {
		db := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{
					cols: []string{"id", "persentase_tarif", "dasar_pengenaan", "id", "biaya_layanan_tetap"},
					data: [][]driver.Value{{int64(3), 12.00, "biaya_aplikasi", int64(1), int64(1500)}},
				}, nil
			},
		})
		rule, err := NewEscrowRepo(db).LoadTaxRule(ctx, 3, 1)
		if err != nil {
			t.Fatalf("LoadTaxRule err = %v", err)
		}
		if rule.PersentaseTarif != 0.12 || rule.DasarPengenaan != "biaya_aplikasi" || rule.BiayaLayanan != 1500 || rule.PajakID != 3 || rule.MetodeID != 1 {
			t.Fatalf("unexpected rule %+v", rule)
		}

		dbNF := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: []string{"id", "persentase_tarif", "dasar_pengenaan", "id", "biaya_layanan_tetap"}}, nil
			},
		})
		if _, err := NewEscrowRepo(dbNF).LoadTaxRule(ctx, 3, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("NextTransaksiID", func(t *testing.T) {
		db := openFakeDB(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				if !strings.Contains(q, "FOR UPDATE") {
					t.Errorf("expected FOR UPDATE: %s", q)
				}
				return &fakeRows{cols: []string{"next_id"}, data: [][]driver.Value{{int64(42)}}}, nil
			},
		})
		tx := mustBegin(t, db)
		id, err := NewEscrowRepo(db).NextTransaksiID(ctx, tx)
		if err != nil || id != 42 {
			t.Fatalf("id=%d err=%v, want 42, nil", id, err)
		}
	})

	t.Run("InsertTransaksi passes explicit ID", func(t *testing.T) {
		var gotArgs []driver.NamedValue
		db := openFakeDB(t, &fakeDB{
			execFn: func(_ context.Context, _ string, args []driver.NamedValue) (driver.Result, error) {
				gotArgs = args
				return fakeResult{rows: 1}, nil
			},
		})
		tx := mustBegin(t, db)
		trx := domain.TransaksiEscrow{
			ID:                 99,
			KodeTransaksi:      "ALO-TRX-20261221100000-99",
			IDSesiLelang:       5,
			IDBidder:           12,
			IDMetodePembayaran: 1,
			IDJenisPajak:       3,
			HargaTerbentuk:     100_000,
			BiayaAplikasi:      5_000,
			NominalPajak:       600,
			TotalBayarBidder:   102_100,
			DanaBersihSeller:   95_000,
			WaktuTransaksi:     now,
			StatusSerahTerima:  "Menunggu Serah Terima Aset",
			CatatanTransaksi:   "ok",
		}
		id, err := NewEscrowRepo(db).InsertTransaksi(ctx, tx, trx)
		if err != nil || id != 99 {
			t.Fatalf("id=%d err=%v", id, err)
		}
		if len(gotArgs) != 14 || gotArgs[0].Value != int64(99) || gotArgs[1].Value != trx.KodeTransaksi {
			t.Fatalf("unexpected insert args: %+v", gotArgs)
		}
	})

	t.Run("GetTransaksi found and ErrNotFound", func(t *testing.T) {
		db := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{
					cols: []string{"id", "kode_transaksi", "id_sesi_lelang", "id_bidder", "id_metode_pembayaran", "id_jenis_pajak", "harga_terbentuk", "biaya_aplikasi", "nominal_pajak", "total_bayar_bidder", "dana_bersih_seller", "waktu_transaksi", "status_serah_terima", "catatan_transaksi"},
					data: [][]driver.Value{{int64(99), "ALO-TRX-1", int64(5), int64(12), int64(1), int64(3), int64(100000), int64(5000), int64(600), int64(102100), int64(95000), now, "Menunggu Serah Terima Aset", "note"}},
				}, nil
			},
		})
		got, err := NewEscrowRepo(db).GetTransaksi(ctx, 99)
		if err != nil {
			t.Fatalf("GetTransaksi err = %v", err)
		}
		if got.ID != 99 || got.KodeTransaksi != "ALO-TRX-1" || got.CatatanTransaksi != "note" {
			t.Fatalf("got = %+v", got)
		}

		dbNF := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: []string{"id", "kode_transaksi", "id_sesi_lelang", "id_bidder", "id_metode_pembayaran", "id_jenis_pajak", "harga_terbentuk", "biaya_aplikasi", "nominal_pajak", "total_bayar_bidder", "dana_bersih_seller", "waktu_transaksi", "status_serah_terima", "catatan_transaksi"}}, nil
			},
		})
		if _, err := NewEscrowRepo(dbNF).GetTransaksi(ctx, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
}

// --- SessionRepo tests --------------------------------------------------

func TestSessionRepo(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	later := now.Add(time.Hour)
	dbErr := errors.New("boom")

	t.Run("EnsureSchema", func(t *testing.T) {
		var executed string
		db := openFakeDB(t, &fakeDB{
			execFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
				executed = q
				return fakeResult{}, nil
			},
		})
		if err := NewSessionRepo(db).EnsureSchema(ctx); err != nil {
			t.Fatalf("EnsureSchema err = %v", err)
		}
		if !strings.Contains(executed, "CREATE TABLE IF NOT EXISTS riwayat_bid") {
			t.Errorf("unexpected DDL: %s", executed)
		}

		dbFail := openFakeDB(t, &fakeDB{
			execFn: func(context.Context, string, []driver.NamedValue) (driver.Result, error) {
				return nil, dbErr
			},
		})
		if err := NewSessionRepo(dbFail).EnsureSchema(ctx); !errors.Is(err, dbErr) {
			t.Fatalf("err = %v, want %v", err, dbErr)
		}
	})

	t.Run("Exists true, false, and DB error", func(t *testing.T) {
		dbTrue := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: []string{"1"}, data: [][]driver.Value{{int64(1)}}}, nil
			},
		})
		ok, err := NewSessionRepo(dbTrue).Exists(ctx, 1)
		if err != nil || !ok {
			t.Fatalf("ok=%v err=%v, want true, nil", ok, err)
		}

		dbFalse := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: []string{"1"}}, nil
			},
		})
		ok, err = NewSessionRepo(dbFalse).Exists(ctx, 1)
		if err != nil || ok {
			t.Fatalf("ok=%v err=%v, want false, nil", ok, err)
		}

		dbFail := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return nil, dbErr
			},
		})
		if _, err := NewSessionRepo(dbFail).Exists(ctx, 1); !errors.Is(err, dbErr) {
			t.Fatalf("err = %v, want %v", err, dbErr)
		}
	})

	t.Run("GetSesiForUpdate NULL winner, non-NULL winner, ErrNotFound", func(t *testing.T) {
		cols := []string{"id", "id_kurasi_lot", "waktu_mulai", "waktu_selesai", "kelipatan_bid", "harga_saat_ini", "id_pemenang_sementara", "status_sesi"}
		dbNull := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols, data: [][]driver.Value{{int64(1), int64(10), now, later, int64(1000), int64(5000), nil, "Aktif"}}}, nil
			},
		})
		s, err := NewSessionRepo(dbNull).GetSesiForUpdate(ctx, mustBegin(t, dbNull), 1)
		if err != nil || s.IDPemenangSementara != nil || s.StatusSesi != "Aktif" {
			t.Fatalf("got s=%+v err=%v", s, err)
		}

		dbWin := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols, data: [][]driver.Value{{int64(1), int64(10), now, later, int64(1000), int64(6000), int64(77), "Aktif"}}}, nil
			},
		})
		s, err = NewSessionRepo(dbWin).GetSesiForUpdate(ctx, mustBegin(t, dbWin), 1)
		if err != nil || s.IDPemenangSementara == nil || *s.IDPemenangSementara != 77 {
			t.Fatalf("got s=%+v err=%v", s, err)
		}

		dbNF := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols}, nil
			},
		})
		if _, err := NewSessionRepo(dbNF).GetSesiForUpdate(ctx, mustBegin(t, dbNF), 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("GetSesi NULL and non-NULL fields and ErrNotFound", func(t *testing.T) {
		cols := []string{
			"s.id", "s.id_kurasi_lot", "s.waktu_mulai", "s.waktu_selesai", "s.kelipatan_bid",
			"s.harga_saat_ini", "s.id_pemenang_sementara", "s.status_sesi",
			"i.id", "i.kode_item", "i.id_seller", "i.id_kategori", "i.id_platform", "i.id_rarity",
			"i.nama_item", "i.harga_dasar", "i.stok", "i.status",
			"k.id", "k.id_item", "k.id_jalur_penjualan", "k.status_kurasi", "k.status_lot", "k.catatan_kurator",
		}
		dbNull := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols, data: [][]driver.Value{{
					int64(1), int64(10), now, later, int64(1000), int64(5000), nil, "Aktif",
					int64(20), "ITM-1", int64(5), int64(1), int64(2), int64(3), "Dragon", int64(5000), int64(1), "Aktif",
					int64(10), int64(20), int64(1), "Disetujui", "Siap Lelang", nil,
				}}}, nil
			},
		})
		d, err := NewSessionRepo(dbNull).GetSesi(ctx, 1)
		if err != nil {
			t.Fatalf("GetSesi err = %v", err)
		}
		if d.IDPemenangSementara != nil || d.CatatanKurator != nil || d.NamaItem != "Dragon" {
			t.Fatalf("unexpected detail: %+v", d)
		}

		dbPop := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols, data: [][]driver.Value{{
					int64(1), int64(10), now, later, int64(1000), int64(6000), int64(42), "Aktif",
					int64(20), "ITM-1", int64(5), int64(1), int64(2), int64(3), "Dragon", int64(5000), int64(1), "Aktif",
					int64(10), int64(20), int64(1), "Disetujui", "Siap Lelang", "mint condition",
				}}}, nil
			},
		})
		d, err = NewSessionRepo(dbPop).GetSesi(ctx, 1)
		if err != nil {
			t.Fatalf("GetSesi err = %v", err)
		}
		if d.IDPemenangSementara == nil || *d.IDPemenangSementara != 42 {
			t.Fatalf("expected winner 42, got %v", d.IDPemenangSementara)
		}
		if d.CatatanKurator == nil || *d.CatatanKurator != "mint condition" {
			t.Fatalf("expected catatan, got %v", d.CatatanKurator)
		}

		dbNF := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols}, nil
			},
		})
		if _, err := NewSessionRepo(dbNF).GetSesi(ctx, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("ActiveSessions empty non-nil and populated", func(t *testing.T) {
		cols := []string{"id", "id_kurasi_lot", "waktu_mulai", "waktu_selesai", "kelipatan_bid", "harga_saat_ini", "id_pemenang_sementara", "status_sesi"}
		dbEmpty := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols}, nil
			},
		})
		list, err := NewSessionRepo(dbEmpty).ActiveSessions(ctx)
		if err != nil || list == nil || len(list) != 0 {
			t.Fatalf("list=%#v err=%v, want non-nil empty slice", list, err)
		}

		dbPop := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols, data: [][]driver.Value{
					{int64(1), int64(10), now, later, int64(100), int64(1000), nil, "Aktif"},
					{int64(2), int64(11), now, later, int64(200), int64(2000), int64(9), "Aktif"},
				}}, nil
			},
		})
		list, err = NewSessionRepo(dbPop).ActiveSessions(ctx)
		if err != nil || len(list) != 2 || list[0].IDPemenangSementara != nil || *list[1].IDPemenangSementara != 9 {
			t.Fatalf("list=%+v err=%v", list, err)
		}
	})

	t.Run("DueSessions", func(t *testing.T) {
		db := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: []string{"id"}, data: [][]driver.Value{{int64(3)}, {int64(7)}}}, nil
			},
		})
		ids, err := NewSessionRepo(db).DueSessions(ctx, now)
		if err != nil || len(ids) != 2 || ids[0] != 3 || ids[1] != 7 {
			t.Fatalf("ids=%v err=%v", ids, err)
		}
	})

	t.Run("ItemOfSesi and SellerOfItem", func(t *testing.T) {
		db := openFakeDB(t, &fakeDB{
			queryFn: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				if strings.Contains(q, "id_item") {
					return &fakeRows{cols: []string{"id_item"}, data: [][]driver.Value{{int64(55)}}}, nil
				}
				return &fakeRows{cols: []string{"id_seller"}, data: [][]driver.Value{{int64(88)}}}, nil
			},
		})
		tx := mustBegin(t, db)
		repo := NewSessionRepo(db)
		itemID, err := repo.ItemOfSesi(ctx, tx, 1)
		if err != nil || itemID != 55 {
			t.Fatalf("itemID=%d err=%v", itemID, err)
		}
		sellerID, err := repo.SellerOfItem(ctx, tx, 55)
		if err != nil || sellerID != 88 {
			t.Fatalf("sellerID=%d err=%v", sellerID, err)
		}

		dbNF := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: []string{"id"}}, nil
			},
		})
		txNF := mustBegin(t, dbNF)
		repoNF := NewSessionRepo(dbNF)
		if _, err := repoNF.ItemOfSesi(ctx, txNF, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("ItemOfSesi err = %v, want ErrNotFound", err)
		}
		if _, err := repoNF.SellerOfItem(ctx, txNF, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("SellerOfItem err = %v, want ErrNotFound", err)
		}
	})

	t.Run("LastTransaksiOfSesi and LastTransaksiOfSesiTx", func(t *testing.T) {
		cols := []string{"id", "kode_transaksi", "id_sesi_lelang", "id_bidder", "id_metode_pembayaran", "id_jenis_pajak", "harga_terbentuk", "biaya_aplikasi", "nominal_pajak", "total_bayar_bidder", "dana_bersih_seller", "waktu_transaksi", "status_serah_terima", "catatan_transaksi"}
		dbEmpty := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols}, nil
			},
		})
		repoEmpty := NewSessionRepo(dbEmpty)
		got, err := repoEmpty.LastTransaksiOfSesi(ctx, 1)
		if err != nil || got != nil {
			t.Fatalf("got=%v err=%v, want nil, nil", got, err)
		}
		gotTx, err := repoEmpty.LastTransaksiOfSesiTx(ctx, mustBegin(t, dbEmpty), 1)
		if err != nil || gotTx != nil {
			t.Fatalf("gotTx=%v err=%v, want nil, nil", gotTx, err)
		}

		dbPop := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols, data: [][]driver.Value{{int64(12), "ALO-TRX-X", int64(1), int64(9), int64(1), int64(3), int64(5000), int64(250), int64(30), int64(6530), int64(4750), now, "Selesai", "cat"}}}, nil
			},
		})
		repoPop := NewSessionRepo(dbPop)
		got, err = repoPop.LastTransaksiOfSesi(ctx, 1)
		if err != nil || got == nil || got.ID != 12 {
			t.Fatalf("got=%+v err=%v", got, err)
		}
		gotTx, err = repoPop.LastTransaksiOfSesiTx(ctx, mustBegin(t, dbPop), 1)
		if err != nil || gotTx == nil || gotTx.ID != 12 {
			t.Fatalf("gotTx=%+v err=%v", gotTx, err)
		}
	})

	t.Run("RecordBid and BidsOfSesi", func(t *testing.T) {
		var recArgs []driver.NamedValue
		dbExec := openFakeDB(t, &fakeDB{
			execFn: func(_ context.Context, _ string, args []driver.NamedValue) (driver.Result, error) {
				recArgs = args
				return fakeResult{rows: 1}, nil
			},
		})
		if err := NewSessionRepo(dbExec).RecordBid(ctx, mustBegin(t, dbExec), 5, 9, 15000, now); err != nil {
			t.Fatalf("RecordBid err = %v", err)
		}
		if len(recArgs) != 4 || recArgs[0].Value != int64(5) || recArgs[1].Value != int64(9) || recArgs[2].Value != int64(15000) {
			t.Fatalf("unexpected RecordBid args: %+v", recArgs)
		}

		cols := []string{"id", "id_sesi_lelang", "id_bidder", "nominal_bid", "waktu_bid"}
		dbEmpty := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols}, nil
			},
		})
		bids, err := NewSessionRepo(dbEmpty).BidsOfSesi(ctx, 5)
		if err != nil || bids == nil || len(bids) != 0 {
			t.Fatalf("bids=%#v err=%v, want non-nil empty slice", bids, err)
		}

		dbPop := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols, data: [][]driver.Value{{int64(1), int64(5), int64(9), int64(15000), now}}}, nil
			},
		})
		bids, err = NewSessionRepo(dbPop).BidsOfSesi(ctx, 5)
		if err != nil || len(bids) != 1 || bids[0].NominalBid != 15000 {
			t.Fatalf("bids=%+v err=%v", bids, err)
		}
	})
}
