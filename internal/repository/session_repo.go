package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"alosaurus-backend-go/internal/domain"
)

// SessionRepo owns raw SQL against sesi_lelang, item, kurasi_lot and
// riwayat_bid.
type SessionRepo struct {
	db *sql.DB
}

func NewSessionRepo(db *sql.DB) *SessionRepo { return &SessionRepo{db: db} }

// riwayatBidDDL is applied at boot so the audit-trail table exists
// regardless of whether the alosaurus-database dump included it.
const riwayatBidDDL = `
CREATE TABLE IF NOT EXISTS riwayat_bid (
    id INT AUTO_INCREMENT PRIMARY KEY,
    id_sesi_lelang INT NOT NULL,
    id_bidder INT NOT NULL,
    nominal_bid BIGINT NOT NULL,
    waktu_bid TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    INDEX idx_sesi (id_sesi_lelang),
    INDEX idx_bidder (id_bidder)
)`

// EnsureSchema creates riwayat_bid if missing.
func (r *SessionRepo) EnsureSchema(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, riwayatBidDDL)
	if err != nil {
		return fmt.Errorf("ensure riwayat_bid: %w", err)
	}
	return nil
}

// GetSesiForUpdate locks a session row and returns it (transaction only).
func (r *SessionRepo) GetSesiForUpdate(ctx context.Context, tx *sql.Tx, id int) (*domain.SesiLelang, error) {
	s := &domain.SesiLelang{}
	row := tx.QueryRowContext(ctx,
		`SELECT id, id_kurasi_lot, waktu_mulai, waktu_selesai, kelipatan_bid,
		        harga_saat_ini, id_pemenang_sementara, status_sesi
		   FROM sesi_lelang WHERE id = ? FOR UPDATE`, id)
	var winner sql.NullInt64
	if err := row.Scan(&s.ID, &s.IDKurasiLot, &s.WaktuMulai, &s.WaktuSelesai,
		&s.KelipatanBid, &s.HargaSaatIni, &winner, &s.StatusSesi); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("lock sesi %d: %w", id, err)
	}
	if winner.Valid {
		w := int(winner.Int64)
		s.IDPemenangSementara = &w
	}
	return s, nil
}

// GetSesi returns a session plus its item, without locks (read endpoint).
type SesiDetail struct {
	*domain.SesiLelang
	*domain.Item
	*domain.KurasiLot
}

func (r *SessionRepo) GetSesi(ctx context.Context, id int) (*SesiDetail, error) {
	d := &SesiDetail{}
	s := &domain.SesiLelang{}
	d.SesiLelang = s
	d.Item = &domain.Item{}
	d.KurasiLot = &domain.KurasiLot{}
	row := r.db.QueryRowContext(ctx,
		`SELECT s.id, s.id_kurasi_lot, s.waktu_mulai, s.waktu_selesai, s.kelipatan_bid,
		        s.harga_saat_ini, s.id_pemenang_sementara, s.status_sesi,
		        i.id, i.kode_item, i.id_seller, i.id_kategori, i.id_platform, i.id_rarity,
		        i.nama_item, i.harga_dasar, i.stok, i.status,
		        k.id, k.id_item, k.id_jalur_penjualan, k.status_kurasi, k.status_lot,
		        k.catatan_kurator
		   FROM sesi_lelang s
		   JOIN kurasi_lot k ON k.id = s.id_kurasi_lot
		   JOIN item i ON i.id = k.id_item
		  WHERE s.id = ?`, id)
	var winner sql.NullInt64
	var catatan sql.NullString
	if err := row.Scan(
		&s.ID, &s.IDKurasiLot, &s.WaktuMulai, &s.WaktuSelesai, &s.KelipatanBid,
		&s.HargaSaatIni, &winner, &s.StatusSesi,
		&d.Item.ID, &d.Item.KodeItem, &d.Item.IDSeller, &d.Item.IDKategori,
		&d.Item.IDPlatform, &d.Item.IDRarity, &d.Item.NamaItem,
		&d.Item.HargaDasar, &d.Item.Stok, &d.Item.Status,
		&d.KurasiLot.ID, &d.KurasiLot.IDItem, &d.KurasiLot.IDJalurPenjualan,
		&d.KurasiLot.StatusKurasi, &d.KurasiLot.StatusLot, &catatan,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get sesi %d: %w", id, err)
	}
	if winner.Valid {
		w := int(winner.Int64)
		s.IDPemenangSementara = &w
	}
	if catatan.Valid {
		d.KurasiLot.CatatanKurator = &catatan.String
	}
	return d, nil
}

// ActiveSessions lists sessions that are currently running.
func (r *SessionRepo) ActiveSessions(ctx context.Context) ([]domain.SesiLelang, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, id_kurasi_lot, waktu_mulai, waktu_selesai, kelipatan_bid,
		        harga_saat_ini, id_pemenang_sementara, status_sesi
		   FROM sesi_lelang
		  WHERE status_sesi = 'Aktif'
			ORDER BY waktu_selesai ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.SesiLelang{}
	for rows.Next() {
		s := domain.SesiLelang{}
		var winner sql.NullInt64
		if err := rows.Scan(&s.ID, &s.IDKurasiLot, &s.WaktuMulai, &s.WaktuSelesai,
			&s.KelipatanBid, &s.HargaSaatIni, &winner, &s.StatusSesi); err != nil {
			return nil, err
		}
		if winner.Valid {
			w := int(winner.Int64)
			s.IDPemenangSementara = &w
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DueSessions returns active sessions whose end time has passed, for the
// settlement ticker.
func (r *SessionRepo) DueSessions(ctx context.Context, now time.Time) ([]int, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id FROM sesi_lelang
		  WHERE status_sesi = 'Aktif' AND waktu_selesai <= ?
			ORDER BY id`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ItemOfSesi returns the itemID for a session within a tx.
func (r *SessionRepo) ItemOfSesi(ctx context.Context, tx *sql.Tx, sesiID int) (int, error) {
	var itemID int
	err := tx.QueryRowContext(ctx,
		`SELECT k.id_item FROM sesi_lelang s
		   JOIN kurasi_lot k ON k.id = s.id_kurasi_lot
		  WHERE s.id = ? FOR UPDATE`, sesiID).Scan(&itemID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return itemID, nil
}

// SellerOfItem returns the seller owning an item.
func (r *SessionRepo) SellerOfItem(ctx context.Context, tx *sql.Tx, itemID int) (int, error) {
	var sellerID int
	err := tx.QueryRowContext(ctx,
		`SELECT id_seller FROM item WHERE id = ? FOR UPDATE`, itemID).Scan(&sellerID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return sellerID, nil
}

const lastTransaksiQuery = `SELECT id, kode_transaksi, id_sesi_lelang, id_bidder, id_metode_pembayaran,
		        id_jenis_pajak, harga_terbentuk, biaya_aplikasi, nominal_pajak,
		        total_bayar_bidder, dana_bersih_seller, waktu_transaksi,
		        status_serah_terima, IFNULL(catatan_transaksi, '')
		   FROM transaksi_escrow
		  WHERE id_sesi_lelang = ?
		  ORDER BY id DESC LIMIT 1`

func scanLastTransaksi(row *sql.Row) (*domain.TransaksiEscrow, error) {
	t := &domain.TransaksiEscrow{}
	err := row.Scan(&t.ID, &t.KodeTransaksi, &t.IDSesiLelang, &t.IDBidder,
		&t.IDMetodePembayaran, &t.IDJenisPajak, &t.HargaTerbentuk,
		&t.BiayaAplikasi, &t.NominalPajak, &t.TotalBayarBidder,
		&t.DanaBersihSeller, &t.WaktuTransaksi, &t.StatusSerahTerima,
		&t.CatatanTransaksi)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

// Exists reports whether a session row with id exists.
func (r *SessionRepo) Exists(ctx context.Context, id int) (bool, error) {
	var one int
	err := r.db.QueryRowContext(ctx, `SELECT 1 FROM sesi_lelang WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("exists sesi %d: %w", id, err)
	}
	return true, nil
}

// LastTransaksiOfSesi returns the most recent settlement row for a
// session, or nil if none exists (idempotent settle check).
func (r *SessionRepo) LastTransaksiOfSesi(ctx context.Context, sesiID int) (*domain.TransaksiEscrow, error) {
	return scanLastTransaksi(r.db.QueryRowContext(ctx, lastTransaksiQuery, sesiID))
}

// LastTransaksiOfSesiTx returns the most recent settlement row for a
// session within a transaction, or nil if none exists.
func (r *SessionRepo) LastTransaksiOfSesiTx(ctx context.Context, tx *sql.Tx, sesiID int) (*domain.TransaksiEscrow, error) {
	return scanLastTransaksi(tx.QueryRowContext(ctx, lastTransaksiQuery, sesiID))
}

// RecordBid appends one audit row to riwayat_bid.
func (r *SessionRepo) RecordBid(ctx context.Context, tx *sql.Tx, sesiID, bidderID int, amount int64, at time.Time) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO riwayat_bid (id_sesi_lelang, id_bidder, nominal_bid, waktu_bid)
		 VALUES (?, ?, ?, ?)`, sesiID, bidderID, amount, at)
	if err != nil {
		return fmt.Errorf("record bid: %w", err)
	}
	return nil
}

// BidsOfSesi returns the bid history for one session, newest first.
func (r *SessionRepo) BidsOfSesi(ctx context.Context, sesiID int) ([]domain.RiwayatBid, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, id_sesi_lelang, id_bidder, nominal_bid, waktu_bid
		   FROM riwayat_bid WHERE id_sesi_lelang = ?
			ORDER BY id DESC`, sesiID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.RiwayatBid{}
	for rows.Next() {
		b := domain.RiwayatBid{}
		if err := rows.Scan(&b.ID, &b.IDSesi, &b.IDBidder, &b.NominalBid, &b.WaktuBid); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
