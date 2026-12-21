package service

import (
	"math"

	"alosaurus-backend-go/internal/repository"
)

// FeeBreakdown is the settlement math for one winner.
type FeeBreakdown struct {
	BiayaAplikasi int64
	NominalPajak  int64
	TotalBayar    int64
	DanaBersih    int64
}

// ComputeFees derives the settlement figures from a formed price, the
// platform fee fraction, and the active tax/payment rule.
//
//	biaya_aplikasi = harga * platformFeePct
//	pajak          = rate of (biaya_aplikasi | harga_terbentuk)
//	total_bayar    = harga + pajak + biaya_layanan
//	dana_bersih    = harga - biaya_aplikasi
func ComputeFees(harga int64, platformFeePct float64, rule *repository.TaxRule) FeeBreakdown {
	biayaAplikasi := int64(math.Round(float64(harga) * platformFeePct))
	objek := harga
	if rule.DasarPengenaan == "biaya_aplikasi" {
		objek = biayaAplikasi
	}
	pajak := int64(math.Round(float64(objek) * rule.PersentaseTarif))
	return FeeBreakdown{
		BiayaAplikasi: biayaAplikasi,
		NominalPajak:  pajak,
		TotalBayar:    harga + pajak + rule.BiayaLayanan,
		DanaBersih:    harga - biayaAplikasi,
	}
}
