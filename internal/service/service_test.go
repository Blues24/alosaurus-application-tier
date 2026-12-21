package service

import (
	"context"
	"database/sql/driver"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"alosaurus-backend-go/internal/domain"
	"alosaurus-backend-go/internal/repository"
)

// Tax rule PPN-JASA-12: 12% on biaya_aplikasi, QRIS service fee 1500.
var ppuJasa12 = &repository.TaxRule{
	PersentaseTarif: 0.12,
	DasarPengenaan:  "biaya_aplikasi",
	BiayaLayanan:    1500,
}

func TestComputeFees_JasaBase(t *testing.T) {
	// harga 2_000_000, platform fee 5% => biaya_aplikasi 100_000.
	// pajak 12% of 100_000 = 12_000. total = 2_000_000+12_000+1_500.
	// bersih = 2_000_000-100_000.
	f := ComputeFees(2_000_000, 0.05, ppuJasa12)
	if f.BiayaAplikasi != 100_000 {
		t.Errorf("biaya_aplikasi = %d, want 100000", f.BiayaAplikasi)
	}
	if f.NominalPajak != 12_000 {
		t.Errorf("pajak = %d, want 12000", f.NominalPajak)
	}
	if f.TotalBayar != 2_013_500 {
		t.Errorf("total_bayar = %d, want 2013500", f.TotalBayar)
	}
	if f.DanaBersih != 1_900_000 {
		t.Errorf("dana_bersih = %d, want 1900000", f.DanaBersih)
	}
}

func TestComputeFees_HargaBase(t *testing.T) {
	// PPN-PMSE-12: 12% on harga_terbentuk itself.
	zero := &repository.TaxRule{PersentaseTarif: 0.12, DasarPengenaan: "harga_terbentuk"}
	f := ComputeFees(1_000_000, 0.05, zero)
	if f.NominalPajak != 120_000 {
		t.Errorf("pajak = %d, want 120000", f.NominalPajak)
	}
	if f.TotalBayar != 1_120_000 {
		t.Errorf("total_bayar = %d, want 1120000 (no service fee)", f.TotalBayar)
	}
	if f.DanaBersih != 950_000 {
		t.Errorf("dana_bersih = %d, want 950000", f.DanaBersih)
	}
}

// TestTokenRoundTrip exercises the HMAC issue/parse path without a DB.
func TestTokenRoundTrip(t *testing.T) {
	svc := NewAuthService(nil, "test-secret", 1*time.Hour, nil)
	tok, err := svc.Issue(42)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	id, err := svc.ParseToken(tok)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if id != 42 {
		t.Fatalf("parse = %d, want 42", id)
	}
}

func TestTokenTamper(t *testing.T) {
	svc := NewAuthService(nil, "test-secret", 1*time.Hour, nil)
	tok, _ := svc.Issue(42)
	// Flip one character of the payload.
	changed := string(tok[0]) + "A" + tok[2:]
	if _, err := svc.ParseToken(changed); err != ErrInvalidToken {
		t.Fatalf("tampered token should fail, got %v", err)
	}
}

func TestComputeFees_Rounding(t *testing.T) {
	// 2900 * 0.14 = 405.99999999999994 in IEEE-754; must round to 406.
	rule := &repository.TaxRule{PersentaseTarif: 0.14, DasarPengenaan: "harga_terbentuk"}
	f := ComputeFees(2900, 0.14, rule)
	if f.BiayaAplikasi != 406 {
		t.Errorf("biaya_aplikasi = %d, want 406", f.BiayaAplikasi)
	}
	if f.NominalPajak != 406 {
		t.Errorf("pajak = %d, want 406", f.NominalPajak)
	}
}

func TestTokenRejectsNonPositiveBidderID(t *testing.T) {
	svc := NewAuthService(nil, "test-secret", 1*time.Hour, nil)
	for _, id := range []int{0, -1, -42} {
		tok, err := svc.Issue(id)
		if err != nil {
			t.Fatalf("issue(%d): %v", id, err)
		}
		if _, err := svc.ParseToken(tok); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("ParseToken(id=%d) err = %v, want ErrInvalidToken", id, err)
		}
	}
}

func TestSettlementFromExisting(t *testing.T) {
	withWinner := &domain.TransaksiEscrow{ID: 10, IDSesiLelang: 5, IDBidder: 77}
	res := settlementFromExisting(5, withWinner)
	if res.TransaksiID != 10 || res.SesiID != 5 || res.NoWinner {
		t.Fatalf("unexpected settlement result: %+v", res)
	}
	if res.WinnerID == nil || *res.WinnerID != 77 {
		t.Fatalf("WinnerID = %v, want 77", res.WinnerID)
	}

	noWinner := &domain.TransaksiEscrow{ID: 11, IDSesiLelang: 6, IDBidder: 0}
	res2 := settlementFromExisting(6, noWinner)
	if !res2.NoWinner || res2.WinnerID != nil {
		t.Fatalf("expected NoWinner=true and WinnerID=nil, got %+v", res2)
	}
}

func TestComputeFees_ZeroAndRoundingCases(t *testing.T) {
	t.Run("zero price", func(t *testing.T) {
		f := ComputeFees(0, 0.05, ppuJasa12)
		if f.BiayaAplikasi != 0 || f.NominalPajak != 0 || f.TotalBayar != 1500 || f.DanaBersih != 0 {
			t.Fatalf("unexpected breakdown for zero price: %+v", f)
		}
	})

	t.Run("zero fee", func(t *testing.T) {
		rule := &repository.TaxRule{PersentaseTarif: 0.12, DasarPengenaan: "biaya_aplikasi", BiayaLayanan: 0}
		f := ComputeFees(1_000_000, 0, rule)
		if f.BiayaAplikasi != 0 || f.NominalPajak != 0 || f.TotalBayar != 1_000_000 || f.DanaBersih != 1_000_000 {
			t.Fatalf("unexpected breakdown for zero fee: %+v", f)
		}
	})

	t.Run("biaya_aplikasi base rounding", func(t *testing.T) {
		// 105 * 0.05 = 5.25 -> rounds to 5; 5 * 0.12 = 0.6 -> rounds to 1
		rule := &repository.TaxRule{PersentaseTarif: 0.12, DasarPengenaan: "biaya_aplikasi", BiayaLayanan: 500}
		f := ComputeFees(105, 0.05, rule)
		if f.BiayaAplikasi != 5 || f.NominalPajak != 1 || f.TotalBayar != 606 || f.DanaBersih != 100 {
			t.Fatalf("got %+v", f)
		}
	})

	t.Run("harga_terbentuk base rounding", func(t *testing.T) {
		// 105 * 0.05 = 5.25 -> rounds to 5; 105 * 0.12 = 12.6 -> rounds to 13
		rule := &repository.TaxRule{PersentaseTarif: 0.12, DasarPengenaan: "harga_terbentuk", BiayaLayanan: 500}
		f := ComputeFees(105, 0.05, rule)
		if f.BiayaAplikasi != 5 || f.NominalPajak != 13 || f.TotalBayar != 618 || f.DanaBersih != 100 {
			t.Fatalf("got %+v", f)
		}
	})
}

func TestAuthService_Login(t *testing.T) {
	ctx := context.Background()
	cols := []string{"id", "nama_bidder", "email", "saldo_tersedia", "saldo_tertahan", "status_akun", "role", "password_hash"}
	pwHash, err := bcrypt.GenerateFromPassword([]byte("secret123"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}

	t.Run("success", func(t *testing.T) {
		db, _ := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols, data: [][]driver.Value{{int64(7), "Budi", "budi@example.com", int64(5000), int64(0), "Aktif", "bidder", string(pwHash)}}}, nil
			},
		})
		auth := NewAuthService(repository.NewBidderRepo(db), "sec", time.Hour, nil)
		res, err := auth.Login(ctx, 7, "budi@example.com", "secret123")
		if err != nil {
			t.Fatalf("Login err = %v", err)
		}
		if res.Bidder == nil || res.Bidder.ID != 7 || res.Token == "" {
			t.Fatalf("unexpected AuthResult: %+v", res)
		}
		gotID, err := auth.ParseToken(res.Token)
		if err != nil || gotID != 7 {
			t.Fatalf("ParseToken got %d, %v", gotID, err)
		}
	})

	t.Run("missing bidder -> ErrIdentityMismatch", func(t *testing.T) {
		db, _ := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols}, nil
			},
		})
		auth := NewAuthService(repository.NewBidderRepo(db), "sec", time.Hour, nil)
		if _, err := auth.Login(ctx, 7, "budi@example.com", "secret123"); !errors.Is(err, ErrIdentityMismatch) {
			t.Fatalf("err = %v, want ErrIdentityMismatch", err)
		}
	})

	t.Run("wrong email -> ErrIdentityMismatch", func(t *testing.T) {
		db, _ := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols, data: [][]driver.Value{{int64(7), "Budi", "real@example.com", int64(5000), int64(0), "Aktif", "bidder", string(pwHash)}}}, nil
			},
		})
		auth := NewAuthService(repository.NewBidderRepo(db), "sec", time.Hour, nil)
		if _, err := auth.Login(ctx, 7, "other@example.com", "secret123"); !errors.Is(err, ErrIdentityMismatch) {
			t.Fatalf("err = %v, want ErrIdentityMismatch", err)
		}
	})

	t.Run("wrong password -> ErrIdentityMismatch", func(t *testing.T) {
		db, _ := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return &fakeRows{cols: cols, data: [][]driver.Value{{int64(7), "Budi", "budi@example.com", int64(5000), int64(0), "Aktif", "bidder", string(pwHash)}}}, nil
			},
		})
		auth := NewAuthService(repository.NewBidderRepo(db), "sec", time.Hour, nil)
		if _, err := auth.Login(ctx, 7, "budi@example.com", "wrong-pass"); !errors.Is(err, ErrIdentityMismatch) {
			t.Fatalf("err = %v, want ErrIdentityMismatch", err)
		}
	})

	t.Run("DB error propagated", func(t *testing.T) {
		dbErr := errors.New("db connection lost")
		db, _ := openFakeDB(t, &fakeDB{
			queryFn: func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				return nil, dbErr
			},
		})
		auth := NewAuthService(repository.NewBidderRepo(db), "sec", time.Hour, nil)
		if _, err := auth.Login(ctx, 7, "budi@example.com", "secret123"); !errors.Is(err, dbErr) {
			t.Fatalf("err = %v, want %v", err, dbErr)
		}
	})
}

func TestAuthService_ParseTokenErrors(t *testing.T) {
	auth := NewAuthService(nil, "secret-1", time.Hour, nil)
	expiredAuth := NewAuthService(nil, "secret-1", -time.Minute, nil)
	otherAuth := NewAuthService(nil, "secret-2", time.Hour, nil)

	expiredTok, _ := expiredAuth.Issue(10)
	otherTok, _ := otherAuth.Issue(10)

	// Valid signature over invalid JSON payload.
	badJSONRaw := []byte("{not-json")
	badJSONTok := base64.RawURLEncoding.EncodeToString(badJSONRaw) + "." +
		base64.RawURLEncoding.EncodeToString(auth.sign(badJSONRaw))

	cases := []struct {
		name string
		tok  string
	}{
		{name: "expired", tok: expiredTok},
		{name: "wrong secret", tok: otherTok},
		{name: "missing dot", tok: "nodothere"},
		{name: "bad base64 payload", tok: "!!!.abc"},
		{name: "bad base64 sig", tok: "e30.!!!"},
		{name: "invalid JSON", tok: badJSONTok},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := auth.ParseToken(tc.tok); !errors.Is(err, ErrInvalidToken) {
				t.Fatalf("ParseToken(%q) err = %v, want ErrInvalidToken", tc.tok, err)
			}
		})
	}
}
