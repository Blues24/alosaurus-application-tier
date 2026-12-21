package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"alosaurus-backend-go/internal/domain"
)

// EscrowRepo owns raw SQL against transaksi_escrow, jenis_pajak,
// metode_pembayaran and seller.
type EscrowRepo struct {
	db *sql.DB
}

func NewEscrowRepo(db *sql.DB) *EscrowRepo { return &EscrowRepo{db: db} }

// TaxRule is the resolved tax + payment-method parameters used to compute
// settlement figures. PersentaseTarif is normalised to a fraction on load:
// the DB column stores a percentage (12.00 = 12%), but the math works in
// fractions (0.12).
type TaxRule struct {
	PersentaseTarif float64
	DasarPengenaan  string
	BiayaLayanan    int64
	MetodeID        int
	PajakID         int
}

// LoadTaxRule resolves the tax type and payment method by their IDs
// (used at settlement to build the transaksi_escrow row).
func (r *EscrowRepo) LoadTaxRule(ctx context.Context, taxID, metodeID int) (*TaxRule, error) {
	t := &TaxRule{PajakID: taxID, MetodeID: metodeID}
	row := r.db.QueryRowContext(ctx,
		`SELECT j.id, j.persentase_tarif, j.dasar_pengenaan,
		        m.id, m.biaya_layanan_tetap
		   FROM jenis_pajak j
		   JOIN metode_pembayaran m ON m.id = ?
		  WHERE j.id = ? AND j.status = 'Aktif' AND m.status = 'Aktif'`,
		metodeID, taxID)
	if err := row.Scan(&t.PajakID, &t.PersentaseTarif, &t.DasarPengenaan,
		&t.MetodeID, &t.BiayaLayanan); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("tax rule %d/%d: %w", taxID, metodeID, ErrNotFound)
		}
		return nil, fmt.Errorf("tax rule %d/%d: %w", taxID, metodeID, err)
	}
	t.PersentaseTarif /= 100.0 // DB stores a percentage, math uses a fraction
	return t, nil
}

// InsertTransaksi writes one settlement record (transaction only).
// The caller must have allocated t.ID via NextTransaksiID: the
// transaksi_escrow table uses a plain INT primary key (explicit ids
// from the seeder), not AUTO_INCREMENT.
func (r *EscrowRepo) InsertTransaksi(ctx context.Context, tx *sql.Tx, t domain.TransaksiEscrow) (int, error) {
	res, err := tx.ExecContext(ctx,
		`INSERT INTO transaksi_escrow (
		    id, kode_transaksi, id_sesi_lelang, id_bidder, id_metode_pembayaran,
		    id_jenis_pajak, harga_terbentuk, biaya_aplikasi, nominal_pajak,
		    total_bayar_bidder, dana_bersih_seller, waktu_transaksi,
		    status_serah_terima, catatan_transaksi
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.KodeTransaksi, t.IDSesiLelang, t.IDBidder, t.IDMetodePembayaran,
		t.IDJenisPajak, t.HargaTerbentuk, t.BiayaAplikasi, t.NominalPajak,
		t.TotalBayarBidder, t.DanaBersihSeller, t.WaktuTransaksi,
		t.StatusSerahTerima, t.CatatanTransaksi)
	if err != nil {
		return 0, fmt.Errorf("insert transaksi_escrow: %w", err)
	}
	if _, err := res.RowsAffected(); err != nil {
		return 0, err
	}
	return t.ID, nil
}

// NextTransaksiID allocates the next transaksi_escrow.id within a
// transaction. The schema table has a plain INT PK (the seeder inserts
// explicit ids), so there is no AUTO_INCREMENT: MAX+1 is serialised
// by the FOR UPDATE lock on the PK supremum.
func (r *EscrowRepo) NextTransaksiID(ctx context.Context, tx *sql.Tx) (int, error) {
	var id int
	err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(id), 0) + 1 FROM transaksi_escrow FOR UPDATE`).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("next transaksi id: %w", err)
	}
	return id, nil
}

// GetTransaksi fetches a settlement by ID.
func (r *EscrowRepo) GetTransaksi(ctx context.Context, id int) (*domain.TransaksiEscrow, error) {
	t := &domain.TransaksiEscrow{}
	err := r.db.QueryRowContext(ctx,
		`SELECT id, kode_transaksi, id_sesi_lelang, id_bidder, id_metode_pembayaran,
		        id_jenis_pajak, harga_terbentuk, biaya_aplikasi, nominal_pajak,
		        total_bayar_bidder, dana_bersih_seller, waktu_transaksi,
		        status_serah_terima, IFNULL(catatan_transaksi, '')
		   FROM transaksi_escrow WHERE id = ?`, id).
		Scan(&t.ID, &t.KodeTransaksi, &t.IDSesiLelang, &t.IDBidder,
			&t.IDMetodePembayaran, &t.IDJenisPajak, &t.HargaTerbentuk,
			&t.BiayaAplikasi, &t.NominalPajak, &t.TotalBayarBidder,
			&t.DanaBersihSeller, &t.WaktuTransaksi, &t.StatusSerahTerima,
			&t.CatatanTransaksi)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get transaksi %d: %w", id, err)
	}
	return t, nil
}

// ConfirmHandover marks a settlement as "Selesai - Dana Cair ke Seller"
// and releases the bidder's held balance to the platform's outflow
// (seller payout is modelled as money leaving escrow, not credited to a
// seller wallet column in this schema).
func (r *EscrowRepo) ConfirmHandover(ctx context.Context, tx *sql.Tx, transaksiID int, at time.Time) error {
	res, err := tx.ExecContext(ctx,
		`UPDATE transaksi_escrow
		    SET status_serah_terima = 'Selesai - Dana Cair ke Seller'
		  WHERE id = ? AND status_serah_terima <> 'Selesai - Dana Cair ke Seller'`,
		transaksiID)
	if err != nil {
		return fmt.Errorf("confirm handover: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("transaksi %d already settled", transaksiID)
	}
	return nil
}
