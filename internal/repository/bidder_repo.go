package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"alosaurus-backend-go/internal/domain"
)

var (
	ErrNotFound     = errors.New("not found")
	ErrHoldMismatch = errors.New("escrow hold mismatch")
)

// BidderRepo owns raw SQL against the bidder table.
type BidderRepo struct {
	db *sql.DB
}

func NewBidderRepo(db *sql.DB) *BidderRepo { return &BidderRepo{db: db} }

// Get returns a bidder by ID.
func (r *BidderRepo) Get(ctx context.Context, id int) (*domain.Bidder, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT id, nama_bidder, email, saldo_tersedia, saldo_tertahan, status_akun, role, password_hash
		   FROM bidder WHERE id = ?`, id)
	b := &domain.Bidder{}
	if err := row.Scan(&b.ID, &b.NamaBidder, &b.Email,
		&b.SaldoTersedia, &b.SaldoTertahan, &b.StatusAkun,
		&b.Role, &b.PasswordHash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get bidder %d: %w", id, err)
	}
	return b, nil
}

// GetForUpdate locks the bidder row (must run inside a transaction).
func (r *BidderRepo) GetForUpdate(ctx context.Context, tx *sql.Tx, id int) (*domain.Bidder, error) {
	row := tx.QueryRowContext(ctx,
		`SELECT id, nama_bidder, email, saldo_tersedia, saldo_tertahan, status_akun, role, password_hash
		   FROM bidder WHERE id = ? FOR UPDATE`, id)
	b := &domain.Bidder{}
	if err := row.Scan(&b.ID, &b.NamaBidder, &b.Email,
		&b.SaldoTersedia, &b.SaldoTertahan, &b.StatusAkun,
		&b.Role, &b.PasswordHash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("lock bidder %d: %w", id, err)
	}
	return b, nil
}

// HoldFunds moves amount from free balance to held balance atomically,
// with a guard so saldo_tersedia never goes negative. Returns rows
// affected so callers can detect insufficient funds.
func (r *BidderRepo) HoldFunds(ctx context.Context, tx *sql.Tx, bidderID int, amount int64) (int64, error) {
	res, err := tx.ExecContext(ctx,
		`UPDATE bidder
		    SET saldo_tersedia = saldo_tersedia - ?,
		        saldo_tertahan = saldo_tertahan + ?
		  WHERE id = ? AND saldo_tersedia >= ?`,
		amount, amount, bidderID, amount)
	if err != nil {
		return 0, fmt.Errorf("hold funds: %w", err)
	}
	return res.RowsAffected()
}

// ReleaseHold returns amount from held to free balance (used when a
// bidder gets outbid and the hold moves to the new winner's top-up).
func (r *BidderRepo) ReleaseHold(ctx context.Context, tx *sql.Tx, bidderID int, amount int64) error {
	res, err := tx.ExecContext(ctx,
		`UPDATE bidder
		    SET saldo_tersedia = saldo_tersedia + ?,
		        saldo_tertahan = saldo_tertahan - ?
		  WHERE id = ? AND saldo_tertahan >= ?`,
		amount, amount, bidderID, amount)
	if err != nil {
		return fmt.Errorf("release hold: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("release hold rows affected: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("release hold bidder %d amount %d: %w", bidderID, amount, ErrHoldMismatch)
	}
	return nil
}
