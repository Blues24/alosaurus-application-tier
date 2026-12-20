package service

import (
	"testing"
	"time"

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
