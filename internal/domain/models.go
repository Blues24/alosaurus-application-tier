package domain

import "time"

// Money values are IDR as int64.

// ---- Reference tables ---------------------------------------------------

type Kategori struct {
	ID   int    `json:"id"`
	Nama string `json:"nama_kategori"`
}

type Rarity struct {
	ID   int    `json:"id"`
	Nama string `json:"nama_rarity"`
}

type Platform struct {
	ID   int    `json:"id"`
	Nama string `json:"nama_platform"`
}

type JalurPenjualan struct {
	ID   int    `json:"id"`
	Nama string `json:"nama_jalur"`
}

type MetodePembayaran struct {
	ID             int    `json:"id"`
	NamaMetode     string `json:"nama_metode"`
	KategoriMetode string `json:"kategori_metode"`
	BiayaLayanan   int64  `json:"biaya_layanan_tetap"`
	Status         string `json:"status"`
}

// JenisPajak: tax type. DasarPengenaan is "biaya_aplikasi" or "harga_terbentuk".
type JenisPajak struct {
	ID              int     `json:"id"`
	KodePajak       string  `json:"kode_pajak"`
	NamaPajak       string  `json:"nama_pajak"`
	PersentaseTarif float64 `json:"persentase_tarif"`
	DasarPengenaan  string  `json:"dasar_pengenaan"`
	Status          string  `json:"status"`
}

// ---- Actors --------------------------------------------------------------

type Seller struct {
	ID               int     `json:"id"`
	NamaSeller       string  `json:"nama_seller"`
	Kontak           string  `json:"kontak"`
	StatusVerifikasi string  `json:"status_verifikasi"`
	Rating           float64 `json:"rating"`
}

// Bidder is a platform buyer. SaldoTersedia is the free wallet balance
// (IDR); SaldoTertahan is money held in escrow.
type Bidder struct {
	ID            int    `json:"id"`
	NamaBidder    string `json:"nama_bidder"`
	Email         string `json:"email"`
	SaldoTersedia int64  `json:"saldo_tersedia"`
	SaldoTertahan int64  `json:"saldo_tertahan"`
	StatusAkun    string `json:"status_akun"`
	Role          string `json:"role"`
	PasswordHash  string `json:"-"`
}

// ---- Catalogue ------------------------------------------------------------

type Item struct {
	ID         int    `json:"id"`
	KodeItem   string `json:"kode_item"`
	IDSeller   int    `json:"id_seller"`
	IDKategori int    `json:"id_kategori"`
	IDPlatform int    `json:"id_platform"`
	IDRarity   int    `json:"id_rarity"`
	NamaItem   string `json:"nama_item"`
	HargaDasar int64  `json:"harga_dasar"`
	Stok       int    `json:"stok"`
	Status     string `json:"status"`
}

type KurasiLot struct {
	ID               int     `json:"id"`
	IDItem           int     `json:"id_item"`
	IDJalurPenjualan int     `json:"id_jalur_penjualan"`
	StatusKurasi     string  `json:"status_kurasi"`
	StatusLot        string  `json:"status_lot"`
	CatatanKurator   *string `json:"catatan_kurator,omitempty"`
}

// SesiLelang is one live auction session.
// Status values: "Menunggu", "Aktif", "Selesai", "Dibatalkan".
type SesiLelang struct {
	ID                  int       `json:"id"`
	IDKurasiLot         int       `json:"id_kurasi_lot"`
	WaktuMulai          time.Time `json:"waktu_mulai"`
	WaktuSelesai        time.Time `json:"waktu_selesai"`
	KelipatanBid        int64     `json:"kelipatan_bid"`
	HargaSaatIni        int64     `json:"harga_saat_ini"`
	IDPemenangSementara *int      `json:"id_pemenang_sementara"`
	StatusSesi          string    `json:"status_sesi"`
}

// RiwayatBid is the audit trail of every bid placed on a session.
// The table is not present in the 500K dump; the repo creates it
// idempotently at boot.
type RiwayatBid struct {
	ID         int64     `json:"id"`
	IDSesi     int       `json:"id_sesi_lelang"`
	IDBidder   int       `json:"id_bidder"`
	NominalBid int64     `json:"nominal_bid"`
	WaktuBid   time.Time `json:"waktu_bid"`
}

// TransaksiEscrow is one settlement record produced when a session ends.
type TransaksiEscrow struct {
	ID                 int       `json:"id"`
	KodeTransaksi      string    `json:"kode_transaksi"`
	IDSesiLelang       int       `json:"id_sesi_lelang"`
	IDBidder           int       `json:"id_bidder"`
	IDMetodePembayaran int       `json:"id_metode_pembayaran"`
	IDJenisPajak       int       `json:"id_jenis_pajak"`
	HargaTerbentuk     int64     `json:"harga_terbentuk"`
	BiayaAplikasi      int64     `json:"biaya_aplikasi"`
	NominalPajak       int64     `json:"nominal_pajak"`
	TotalBayarBidder   int64     `json:"total_bayar_bidder"`
	DanaBersihSeller   int64     `json:"dana_bersih_seller"`
	WaktuTransaksi     time.Time `json:"waktu_transaksi"`
	StatusSerahTerima  string    `json:"status_serah_terima"`
	CatatanTransaksi   string    `json:"catatan_transaksi"`
}
