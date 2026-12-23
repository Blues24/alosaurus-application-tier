package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const modul56TimeLayout = "2006-01-02 15:04:05"

// Modul56Repo handles persistence for Modul 5 (Aktivitas Live & Escrow)
// and Modul 6 (Pengaturan Sistem & Log Report).
// It reuses the existing riwayat_bid and mutasi_escrow tables without
// altering their schema, and ensures only the four Modul 5-6 tables.
type Modul56Repo struct {
	db *sql.DB
}

func NewModul56Repo(db *sql.DB) *Modul56Repo {
	return &Modul56Repo{db: db}
}

type RiwayatBidRow struct {
	IDRiwayatBid int    `json:"id_riwayat_bid"`
	IDSesiLelang int    `json:"id_sesi_lelang"`
	IDBidder     int    `json:"id_bidder"`
	NominalBid   int64  `json:"nominal_bid"`
	StatusBid    string `json:"status_bid"`
	WaktuBid     string `json:"waktu_bid"`
}

type KlaimFlashSaleRow struct {
	IDKlaim     int    `json:"id_klaim"`
	IDItem      int    `json:"id_item"`
	IDBidder    int    `json:"id_bidder"`
	JumlahKlaim int    `json:"jumlah_klaim"`
	HargaKlaim  int64  `json:"harga_klaim"`
	StatusKlaim string `json:"status_klaim"`
	WaktuKlaim  string `json:"waktu_klaim"`
}

type NotifikasiLiveRow struct {
	IDNotifikasi int    `json:"id_notifikasi"`
	JenisEvent   string `json:"jenis_event"`
	Pesan        string `json:"pesan"`
	TargetBidder *int   `json:"target_bidder"`
	StatusBaca   string `json:"status_baca"`
	WaktuKirim   string `json:"waktu_kirim"`
}

type MutasiEscrowRow struct {
	IDMutasi    int    `json:"id_mutasi"`
	IDBidder    int    `json:"id_bidder"`
	JenisMutasi string `json:"jenis_mutasi"`
	Nominal     int64  `json:"nominal"`
	SaldoAkhir  int64  `json:"saldo_akhir"`
	Keterangan  string `json:"keterangan"`
	WaktuMutasi string `json:"waktu_mutasi"`
}

type PengaturanSistemRow struct {
	IDPengaturan   int    `json:"id_pengaturan"`
	Kunci          string `json:"kunci"`
	Nilai          string `json:"nilai"`
	Keterangan     string `json:"keterangan"`
	DiperbaruiPada string `json:"diperbarui_pada"`
}

type LogReportRow struct {
	IDLogReport   int    `json:"id_log_report"`
	JenisLaporan  string `json:"jenis_laporan"`
	FormatFile    string `json:"format_file"`
	NamaFile      string `json:"nama_file"`
	DibuatOleh    string `json:"dibuat_oleh"`
	WaktuGenerate string `json:"waktu_generate"`
}

const (
	klaimFlashSaleDDL = `
CREATE TABLE IF NOT EXISTS klaim_flash_sale (
	id_klaim     INT AUTO_INCREMENT PRIMARY KEY,
	id_item      INT          NOT NULL,
	id_bidder    INT          NOT NULL,
	jumlah_klaim INT          NOT NULL DEFAULT 1,
	harga_klaim  BIGINT       NOT NULL,
	status_klaim VARCHAR(30)  NOT NULL DEFAULT 'Berhasil',
	waktu_klaim  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
	INDEX idx_klaim_item (id_item),
	INDEX idx_klaim_bidder (id_bidder)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`

	notifikasiLiveDDL = `
CREATE TABLE IF NOT EXISTS notifikasi_live (
	id_notifikasi INT AUTO_INCREMENT PRIMARY KEY,
	jenis_event   VARCHAR(50)  NOT NULL,
	pesan         VARCHAR(255) NOT NULL,
	target_bidder INT          NULL,
	status_baca   VARCHAR(30)  NOT NULL DEFAULT 'Belum Dibaca',
	waktu_kirim   DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
	INDEX idx_notif_target (target_bidder)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`

	pengaturanSistemDDL = `
CREATE TABLE IF NOT EXISTS pengaturan_sistem (
	id_pengaturan   INT AUTO_INCREMENT PRIMARY KEY,
	kunci           VARCHAR(80)  NOT NULL UNIQUE,
	nilai           VARCHAR(255) NOT NULL,
	keterangan      VARCHAR(255) NULL,
	diperbarui_pada DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`

	logReportDDL = `
CREATE TABLE IF NOT EXISTS log_report (
	id_log_report  INT AUTO_INCREMENT PRIMARY KEY,
	jenis_laporan  VARCHAR(100) NOT NULL,
	format_file    VARCHAR(20)  NOT NULL DEFAULT 'CSV',
	nama_file      VARCHAR(180) NOT NULL,
	dibuat_oleh    VARCHAR(100) NOT NULL,
	waktu_generate DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`
)

// EnsureSchema creates only the four tables owned by Modul 5 & 6 and seeds
// default pengaturan_sistem rows without overwriting existing values.
func (r *Modul56Repo) EnsureSchema(ctx context.Context) error {
	for name, ddl := range map[string]string{
		"klaim_flash_sale":  klaimFlashSaleDDL,
		"notifikasi_live":   notifikasiLiveDDL,
		"pengaturan_sistem": pengaturanSistemDDL,
		"log_report":        logReportDDL,
	} {
		if _, err := r.db.ExecContext(ctx, ddl); err != nil {
			return fmt.Errorf("ensure %s: %w", name, err)
		}
	}

	seeds := []struct {
		kunci      string
		nilai      string
		keterangan string
	}{
		{"persen_biaya_aplikasi", "5", "Persentase biaya platform per transaksi"},
		{"durasi_default_lelang_menit", "60", "Durasi standar satu sesi lelang"},
		{"batas_retry_ws", "5", "Maksimal percobaan reconnect WebSocket"},
	}
	for _, s := range seeds {
		if _, err := r.db.ExecContext(ctx,
			`INSERT IGNORE INTO pengaturan_sistem (kunci, nilai, keterangan) VALUES (?, ?, ?)`,
			s.kunci, s.nilai, s.keterangan,
		); err != nil {
			return fmt.Errorf("seed pengaturan_sistem %s: %w", s.kunci, err)
		}
	}
	return nil
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return 100
	}
	if limit > 500 {
		return 500
	}
	return limit
}

func formatDBTime(t sql.NullTime) string {
	if !t.Valid {
		return time.Now().Format(modul56TimeLayout)
	}
	return t.Time.Format(modul56TimeLayout)
}

// === Riwayat Bid (reuses existing riwayat_bid table) ===

func (r *Modul56Repo) ListRiwayatBid(ctx context.Context, limit int) ([]RiwayatBidRow, error) {
	limit = clampLimit(limit)
	rows, err := r.db.QueryContext(ctx,
		`SELECT rb.id, rb.id_sesi_lelang, rb.id_bidder, rb.nominal_bid, rb.waktu_bid
		   FROM riwayat_bid rb
		  ORDER BY rb.id DESC
		  LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]RiwayatBidRow, 0)
	maxBySession := make(map[int]int64)
	for rows.Next() {
		var row RiwayatBidRow
		var ts sql.NullTime
		if err := rows.Scan(&row.IDRiwayatBid, &row.IDSesiLelang, &row.IDBidder, &row.NominalBid, &ts); err != nil {
			return nil, err
		}
		row.WaktuBid = formatDBTime(ts)
		if row.NominalBid > maxBySession[row.IDSesiLelang] {
			maxBySession[row.IDSesiLelang] = row.NominalBid
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].NominalBid >= maxBySession[out[i].IDSesiLelang] {
			out[i].StatusBid = "Tertinggi"
		} else {
			out[i].StatusBid = "Tersalip"
		}
	}
	return out, nil
}

func (r *Modul56Repo) CreateRiwayatBid(ctx context.Context, in RiwayatBidRow) (*RiwayatBidRow, error) {
	if in.IDSesiLelang <= 0 || in.IDBidder <= 0 || in.NominalBid <= 0 {
		return nil, fmt.Errorf("%w: id_sesi_lelang, id_bidder, dan nominal_bid wajib > 0", ErrBadInput)
	}
	now := time.Now()
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO riwayat_bid (id_sesi_lelang, id_bidder, nominal_bid, waktu_bid) VALUES (?, ?, ?, ?)`,
		in.IDSesiLelang, in.IDBidder, in.NominalBid, now,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	status := strings.TrimSpace(in.StatusBid)
	if status == "" {
		status = "Tertinggi"
	}
	return &RiwayatBidRow{
		IDRiwayatBid: int(id),
		IDSesiLelang: in.IDSesiLelang,
		IDBidder:     in.IDBidder,
		NominalBid:   in.NominalBid,
		StatusBid:    status,
		WaktuBid:     now.Format(modul56TimeLayout),
	}, nil
}

// === Klaim Flash Sale ===

func (r *Modul56Repo) ListKlaimFlashSale(ctx context.Context, limit int) ([]KlaimFlashSaleRow, error) {
	limit = clampLimit(limit)
	rows, err := r.db.QueryContext(ctx,
		`SELECT id_klaim, id_item, id_bidder, jumlah_klaim, harga_klaim, status_klaim, waktu_klaim
		   FROM klaim_flash_sale
		  ORDER BY id_klaim DESC
		  LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]KlaimFlashSaleRow, 0)
	for rows.Next() {
		var row KlaimFlashSaleRow
		var ts sql.NullTime
		if err := rows.Scan(&row.IDKlaim, &row.IDItem, &row.IDBidder, &row.JumlahKlaim, &row.HargaKlaim, &row.StatusKlaim, &ts); err != nil {
			return nil, err
		}
		row.WaktuKlaim = formatDBTime(ts)
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *Modul56Repo) CreateKlaimFlashSale(ctx context.Context, in KlaimFlashSaleRow) (*KlaimFlashSaleRow, error) {
	if in.IDItem <= 0 || in.IDBidder <= 0 || in.HargaKlaim <= 0 {
		return nil, fmt.Errorf("%w: id_item, id_bidder, dan harga_klaim wajib > 0", ErrBadInput)
	}
	if in.JumlahKlaim <= 0 {
		in.JumlahKlaim = 1
	}
	status := strings.TrimSpace(in.StatusKlaim)
	if status == "" {
		status = "Berhasil"
	}
	now := time.Now()
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO klaim_flash_sale (id_item, id_bidder, jumlah_klaim, harga_klaim, status_klaim, waktu_klaim)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		in.IDItem, in.IDBidder, in.JumlahKlaim, in.HargaKlaim, status, now,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &KlaimFlashSaleRow{
		IDKlaim:     int(id),
		IDItem:      in.IDItem,
		IDBidder:    in.IDBidder,
		JumlahKlaim: in.JumlahKlaim,
		HargaKlaim:  in.HargaKlaim,
		StatusKlaim: status,
		WaktuKlaim:  now.Format(modul56TimeLayout),
	}, nil
}

// === Notifikasi Live ===

func (r *Modul56Repo) ListNotifikasiLive(ctx context.Context, limit int) ([]NotifikasiLiveRow, error) {
	limit = clampLimit(limit)
	rows, err := r.db.QueryContext(ctx,
		`SELECT id_notifikasi, jenis_event, pesan, target_bidder, status_baca, waktu_kirim
		   FROM notifikasi_live
		  ORDER BY id_notifikasi DESC
		  LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]NotifikasiLiveRow, 0)
	for rows.Next() {
		var row NotifikasiLiveRow
		var target sql.NullInt64
		var ts sql.NullTime
		if err := rows.Scan(&row.IDNotifikasi, &row.JenisEvent, &row.Pesan, &target, &row.StatusBaca, &ts); err != nil {
			return nil, err
		}
		if target.Valid {
			v := int(target.Int64)
			row.TargetBidder = &v
		}
		row.WaktuKirim = formatDBTime(ts)
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *Modul56Repo) CreateNotifikasiLive(ctx context.Context, in NotifikasiLiveRow) (*NotifikasiLiveRow, error) {
	jenis := strings.TrimSpace(in.JenisEvent)
	pesan := strings.TrimSpace(in.Pesan)
	if jenis == "" || pesan == "" {
		return nil, fmt.Errorf("%w: jenis_event dan pesan wajib diisi", ErrBadInput)
	}
	status := strings.TrimSpace(in.StatusBaca)
	if status == "" {
		status = "Belum Dibaca"
	}
	var target any
	if in.TargetBidder != nil && *in.TargetBidder > 0 {
		target = *in.TargetBidder
	}
	now := time.Now()
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO notifikasi_live (jenis_event, pesan, target_bidder, status_baca, waktu_kirim)
		 VALUES (?, ?, ?, ?, ?)`,
		jenis, pesan, target, status, now,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &NotifikasiLiveRow{
		IDNotifikasi: int(id),
		JenisEvent:   jenis,
		Pesan:        pesan,
		TargetBidder: in.TargetBidder,
		StatusBaca:   status,
		WaktuKirim:   now.Format(modul56TimeLayout),
	}, nil
}

// === Mutasi Escrow (reuses existing mutasi_escrow table) ===

func (r *Modul56Repo) ListMutasiEscrow(ctx context.Context, limit int) ([]MutasiEscrowRow, error) {
	limit = clampLimit(limit)
	rows, err := r.db.QueryContext(ctx,
		`SELECT m.id, m.id_bidder, m.jenis_mutasi, m.nominal,
		        COALESCE(b.saldo_tersedia, 0), m.keterangan, m.waktu_mutasi
		   FROM mutasi_escrow m
		   LEFT JOIN bidder b ON b.id = m.id_bidder
		  ORDER BY m.id DESC
		  LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]MutasiEscrowRow, 0)
	for rows.Next() {
		var row MutasiEscrowRow
		var ts sql.NullTime
		if err := rows.Scan(&row.IDMutasi, &row.IDBidder, &row.JenisMutasi, &row.Nominal, &row.SaldoAkhir, &row.Keterangan, &ts); err != nil {
			return nil, err
		}
		row.WaktuMutasi = formatDBTime(ts)
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *Modul56Repo) CreateMutasiEscrow(ctx context.Context, in MutasiEscrowRow) (*MutasiEscrowRow, error) {
	jenis := strings.TrimSpace(in.JenisMutasi)
	if in.IDBidder <= 0 || jenis == "" || in.Nominal <= 0 {
		return nil, fmt.Errorf("%w: id_bidder, jenis_mutasi, dan nominal wajib diisi", ErrBadInput)
	}
	now := time.Now()
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO mutasi_escrow (id_bidder, jenis_mutasi, nominal, keterangan, waktu_mutasi)
		 VALUES (?, ?, ?, ?, ?)`,
		in.IDBidder, jenis, in.Nominal, strings.TrimSpace(in.Keterangan), now,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	var saldoAkhir int64
	_ = r.db.QueryRowContext(ctx, `SELECT COALESCE(saldo_tersedia, 0) FROM bidder WHERE id = ?`, in.IDBidder).Scan(&saldoAkhir)
	if saldoAkhir == 0 && in.SaldoAkhir > 0 {
		saldoAkhir = in.SaldoAkhir
	}
	return &MutasiEscrowRow{
		IDMutasi:    int(id),
		IDBidder:    in.IDBidder,
		JenisMutasi: jenis,
		Nominal:     in.Nominal,
		SaldoAkhir:  saldoAkhir,
		Keterangan:  strings.TrimSpace(in.Keterangan),
		WaktuMutasi: now.Format(modul56TimeLayout),
	}, nil
}

// === Pengaturan Sistem ===

func (r *Modul56Repo) ListPengaturanSistem(ctx context.Context) ([]PengaturanSistemRow, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id_pengaturan, kunci, nilai, COALESCE(keterangan, ''), diperbarui_pada
		   FROM pengaturan_sistem
		  ORDER BY id_pengaturan ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]PengaturanSistemRow, 0)
	for rows.Next() {
		var row PengaturanSistemRow
		var ts sql.NullTime
		if err := rows.Scan(&row.IDPengaturan, &row.Kunci, &row.Nilai, &row.Keterangan, &ts); err != nil {
			return nil, err
		}
		row.DiperbaruiPada = formatDBTime(ts)
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *Modul56Repo) UpdatePengaturanSistem(ctx context.Context, id int, nilai string) (*PengaturanSistemRow, error) {
	nilai = strings.TrimSpace(nilai)
	if id <= 0 || nilai == "" {
		return nil, fmt.Errorf("%w: id dan nilai wajib valid", ErrBadInput)
	}
	res, err := r.db.ExecContext(ctx,
		`UPDATE pengaturan_sistem SET nilai = ? WHERE id_pengaturan = ?`,
		nilai, id,
	)
	if err != nil {
		return nil, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		// Distinguish missing row from unchanged value.
		var exists int
		if qErr := r.db.QueryRowContext(ctx,
			`SELECT id_pengaturan FROM pengaturan_sistem WHERE id_pengaturan = ?`, id,
		).Scan(&exists); errors.Is(qErr, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: pengaturan %d", ErrNotFound, id)
		} else if qErr != nil {
			return nil, qErr
		}
	}
	var out PengaturanSistemRow
	var ts sql.NullTime
	err = r.db.QueryRowContext(ctx,
		`SELECT id_pengaturan, kunci, nilai, COALESCE(keterangan, ''), diperbarui_pada
		   FROM pengaturan_sistem WHERE id_pengaturan = ?`, id,
	).Scan(&out.IDPengaturan, &out.Kunci, &out.Nilai, &out.Keterangan, &ts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: pengaturan %d", ErrNotFound, id)
	}
	if err != nil {
		return nil, err
	}
	out.DiperbaruiPada = formatDBTime(ts)
	return &out, nil
}

// === Log Report (Create, Read, Delete) ===

func (r *Modul56Repo) ListLogReport(ctx context.Context, limit int) ([]LogReportRow, error) {
	limit = clampLimit(limit)
	rows, err := r.db.QueryContext(ctx,
		`SELECT id_log_report, jenis_laporan, format_file, nama_file, dibuat_oleh, waktu_generate
		   FROM log_report
		  ORDER BY id_log_report DESC
		  LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]LogReportRow, 0)
	for rows.Next() {
		var row LogReportRow
		var ts sql.NullTime
		if err := rows.Scan(&row.IDLogReport, &row.JenisLaporan, &row.FormatFile, &row.NamaFile, &row.DibuatOleh, &ts); err != nil {
			return nil, err
		}
		row.WaktuGenerate = formatDBTime(ts)
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *Modul56Repo) CreateLogReport(ctx context.Context, in LogReportRow) (*LogReportRow, error) {
	jenis := strings.TrimSpace(in.JenisLaporan)
	namaFile := strings.TrimSpace(in.NamaFile)
	if jenis == "" || namaFile == "" {
		return nil, fmt.Errorf("%w: jenis_laporan dan nama_file wajib diisi", ErrBadInput)
	}
	format := strings.TrimSpace(in.FormatFile)
	if format == "" {
		format = "CSV"
	}
	oleh := strings.TrimSpace(in.DibuatOleh)
	if oleh == "" {
		oleh = "System"
	}
	now := time.Now()
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO log_report (jenis_laporan, format_file, nama_file, dibuat_oleh, waktu_generate)
		 VALUES (?, ?, ?, ?, ?)`,
		jenis, format, namaFile, oleh, now,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &LogReportRow{
		IDLogReport:   int(id),
		JenisLaporan:  jenis,
		FormatFile:    format,
		NamaFile:      namaFile,
		DibuatOleh:    oleh,
		WaktuGenerate: now.Format(modul56TimeLayout),
	}, nil
}

func (r *Modul56Repo) DeleteLogReport(ctx context.Context, id int) error {
	if id <= 0 {
		return fmt.Errorf("%w: id log report wajib > 0", ErrBadInput)
	}
	res, err := r.db.ExecContext(ctx, `DELETE FROM log_report WHERE id_log_report = ?`, id)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("%w: log_report %d", ErrNotFound, id)
	}
	return nil
}
