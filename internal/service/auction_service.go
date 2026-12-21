package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"alosaurus-backend-go/internal/config"
	"alosaurus-backend-go/internal/database"
	"alosaurus-backend-go/internal/domain"
	"alosaurus-backend-go/internal/publisher"
	"alosaurus-backend-go/internal/repository"
)

// Typed bid/rejection reasons. Handlers map these to HTTP codes.
var (
	ErrBidTooLow         = errors.New("bid below required minimum")
	ErrSessionNotActive  = errors.New("session is not accepting bids")
	ErrInsufficientFunds = errors.New("insufficient wallet balance")
	ErrSellerOwnLot      = errors.New("seller cannot bid on their own lot")
	ErrAccountRestricted = errors.New("bidder account is not Aktif")
	// ErrSessionFinalised: settle called on a Selesai/Dibatalkan session.
	ErrSessionFinalised = errors.New("session already finalised")
)

// BidResult is what a successful place-bid returns.
type BidResult struct {
	SesiID         int        `json:"sesi_id"`
	BidderID       int        `json:"bidder_id"`
	Amount         int64      `json:"amount"`
	PreviousWinner int        `json:"previous_winner,omitempty"`
	ExtendedUntil  *time.Time `json:"extended_until,omitempty"`
}

// SettlementResult is produced by SettleSession.
type SettlementResult struct {
	TransaksiID int64                  `json:"transaksi_id"`
	SesiID      int                    `json:"sesi_id"`
	WinnerID    *int                   `json:"winner_id"`
	Transaksi   domain.TransaksiEscrow `json:"transaksi"`
	NoWinner    bool                   `json:"no_winner"`
}

// AuctionService owns the ACID state machine for sesi_lelang:
// placing bids (with anti-snipe extension and escrow holds) and
// settling expired sessions into transaksi_escrow.
type AuctionService struct {
	db      *database.DB
	bidders *repository.BidderRepo
	sess    *repository.SessionRepo
	escrow  *repository.EscrowRepo
	pubs    publisher.EventPublisher
	log     *slog.Logger
	cfg     config.Config
}

func NewAuctionService(db *database.DB, b *repository.BidderRepo, s *repository.SessionRepo,
	e *repository.EscrowRepo, pub publisher.EventPublisher, cfg config.Config, log *slog.Logger) *AuctionService {
	if log == nil {
		log = slog.Default()
	}
	return &AuctionService{db: db, bidders: b, sess: s, escrow: e,
		pubs: pub, log: log, cfg: cfg}
}

// EnsureSchema creates supporting tables (riwayat_bid) if missing.
func (a *AuctionService) EnsureSchema(ctx context.Context) error {
	return a.sess.EnsureSchema(ctx)
}

// TransaksiByID returns one settlement record (operator read endpoint).
func (a *AuctionService) TransaksiByID(ctx context.Context, id int) (*domain.TransaksiEscrow, error) {
	return a.escrow.GetTransaksi(ctx, id)
}

// Open-hold invariant (the single source of truth for escrow bookkeeping):
//
//   - Only the session's incumbent winner (id_pemenang_sementara) has an
//     open hold; every outbid winner's hold is released in full the
//     moment they lose the top position.
//   - The incumbent's open hold always equals harga_saat_ini, because
//     each bid tops the holder up to the new price.
//
// riwayat_bid is a pure audit log, NOT hold state: its rows survive
// releases, so it must never be used to compute open holds.

// PlaceBid atomically records a bid on a live session.
//
// Invariants enforced:
//   - bid >= harga_saat_ini + kelipatan_bid
//   - session is Aktif and within [mulai, selesai]
//   - bidder is not the lot's seller
//   - bidder account is Aktif
//   - escrow holds follow the open-hold invariant: only the incumbent
//     winner holds funds, outbid winners are released, the new winner
//     tops up their hold to the bid price, free balance guards
//     against overdraft.
//
// Anti-snipe: a bid landing inside the final AntiSnipeSeconds of the
// session extends waktu_selesai by that window.
func (a *AuctionService) PlaceBid(ctx context.Context, sesiID, bidderID int, amount int64) (*BidResult, error) {
	if amount <= 0 {
		return nil, fmt.Errorf("%w: amount must be positive", ErrBidTooLow)
	}

	var out BidResult
	err := a.db.WithTransaction(ctx, func(tx *sql.Tx) error {
		s, err := a.sess.GetSesiForUpdate(ctx, tx, sesiID)
		if errors.Is(err, repository.ErrNotFound) {
			return fmt.Errorf("%w: session %d", repository.ErrNotFound, sesiID)
		}
		if err != nil {
			return err
		}

		now := time.Now()
		if s.StatusSesi != "Aktif" {
			return fmt.Errorf("%w: status %q", ErrSessionNotActive, s.StatusSesi)
		}
		if now.Before(s.WaktuMulai) || now.After(s.WaktuSelesai) {
			return fmt.Errorf("%w: window [%s, %s]", ErrSessionNotActive,
				s.WaktuMulai.Format(time.RFC3339), s.WaktuSelesai.Format(time.RFC3339))
		}

		// Minimum bid increment: amount must be at least harga_saat_ini + kelipatan_bid.
		if s.KelipatanBid < 0 {
			return fmt.Errorf("invalid session %d kelipatan_bid: %d", sesiID, s.KelipatanBid)
		}
		if s.KelipatanBid > 0 && s.HargaSaatIni > math.MaxInt64-s.KelipatanBid {
			return fmt.Errorf("%w: minimum bid exceeds maximum integer", ErrBidTooLow)
		}
		minBid := s.HargaSaatIni + s.KelipatanBid
		if amount < minBid {
			return fmt.Errorf("%w: need >= %d, got %d", ErrBidTooLow, minBid, amount)
		}

		// Seller cannot bid on their own lot.
		itemID, err := a.sess.ItemOfSesi(ctx, tx, sesiID)
		if err != nil {
			return err
		}
		sellerID, err := a.sess.SellerOfItem(ctx, tx, itemID)
		if err != nil {
			return err
		}
		if sellerID == bidderID {
			return fmt.Errorf("%w: %d", ErrSellerOwnLot, bidderID)
		}

		// Lock the bidder and check account state.
		bidder, err := a.bidders.GetForUpdate(ctx, tx, bidderID)
		if errors.Is(err, repository.ErrNotFound) {
			return fmt.Errorf("%w: bidder %d", repository.ErrNotFound, bidderID)
		}
		if err != nil {
			return err
		}
		if bidder.StatusAkun != "Aktif" {
			return fmt.Errorf("%w: %s", ErrAccountRestricted, bidder.StatusAkun)
		}

		// Move the open holds (see the open-hold invariant above):
		// the outbid incumbent's full hold returns to free balance,
		// the new incumbent tops up (or opens) their hold.
		prevWinner := 0
		if s.IDPemenangSementara != nil {
			prevWinner = *s.IDPemenangSementara
		}
		if prevWinner != 0 && prevWinner != bidderID {
			if err := a.bidders.ReleaseHold(ctx, tx, prevWinner, s.HargaSaatIni); err != nil {
				return err
			}
		}
		// Open hold of the bidding bidder: an incumbent already holds
		// the current price; a new or returning bidder holds zero.
		var myHold int64
		if prevWinner == bidderID {
			myHold = s.HargaSaatIni
		}
		if delta := amount - myHold; delta > 0 {
			n, err := a.bidders.HoldFunds(ctx, tx, bidderID, delta)
			if err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("%w: need %d more, free balance too low",
					ErrInsufficientFunds, delta)
			}
		}

		// Anti-snipe: bid inside the final window pushes the deadline back.
		var extended *time.Time
		window := time.Duration(a.cfg.AntiSnipeSeconds) * time.Second
		if window > 0 && !now.Add(window).Before(s.WaktuSelesai) {
			newEnd := s.WaktuSelesai.Add(window)
			extended = &newEnd
			if _, err := tx.ExecContext(ctx,
				`UPDATE sesi_lelang SET waktu_selesai = ? WHERE id = ?`,
				newEnd, s.ID); err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE sesi_lelang
			    SET harga_saat_ini = ?, id_pemenang_sementara = ?
			  WHERE id = ?`,
			amount, bidderID, s.ID); err != nil {
			return err
		}
		if err := a.sess.RecordBid(ctx, tx, sesiID, bidderID, amount, now); err != nil {
			return err
		}

		out = BidResult{
			SesiID:         sesiID,
			BidderID:       bidderID,
			Amount:         amount,
			PreviousWinner: prevWinner,
			ExtendedUntil:  extended,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Publish after commit so a failed tx never emits an event.
	ev := publisher.EventEnvelope{
		Version: 1,
		Event:   publisher.EventBidPlaced,
		Source:  "alosaurus-backend-go",
		Data:    out,
	}
	if perr := a.pubs.Publish(ctx, ev); perr != nil {
		a.log.Error("publish bid event failed (bid already committed)",
			"sesi", sesiID, "err", perr)
	}
	return &out, nil
}

func settlementFromExisting(sesiID int, existing *domain.TransaksiEscrow) *SettlementResult {
	res := &SettlementResult{
		TransaksiID: int64(existing.ID),
		SesiID:      sesiID,
		Transaksi:   *existing,
		NoWinner:    existing.IDBidder == 0,
	}
	if existing.IDBidder > 0 {
		winner := existing.IDBidder
		res.WinnerID = &winner
	}
	return res
}

// SettleSession finalises one session: writes the transaksi_escrow row,
// closes the winner's open hold into the escrow record, and flips the
// session status. Safe to call repeatedly; already-settled sessions
// return the existing record.
func (a *AuctionService) SettleSession(ctx context.Context, sesiID int) (*SettlementResult, error) {
	// Idempotence check outside the lock: cheap read.
	existing, err := a.sess.LastTransaksiOfSesi(ctx, sesiID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return settlementFromExisting(sesiID, existing), nil
	}

	res := &SettlementResult{SesiID: sesiID}
	endedNoWinner := false
	reusedExisting := false
	err = a.db.WithTransaction(ctx, func(tx *sql.Tx) error {
		s, err := a.sess.GetSesiForUpdate(ctx, tx, sesiID)
		if errors.Is(err, repository.ErrNotFound) {
			return fmt.Errorf("%w: session %d", repository.ErrNotFound, sesiID)
		}
		if err != nil {
			return err
		}
		if s.StatusSesi == "Selesai" {
			existing, err := a.sess.LastTransaksiOfSesiTx(ctx, tx, sesiID)
			if err != nil {
				return err
			}
			if existing != nil {
				*res = *settlementFromExisting(sesiID, existing)
				reusedExisting = true
				return nil
			}
			return ErrSessionFinalised
		}
		if s.StatusSesi == "Dibatalkan" {
			return ErrSessionFinalised
		}

		now := time.Now()
		if s.IDPemenangSementara == nil || *s.IDPemenangSementara == 0 {
			// No winner: cancel, nothing to settle.
			if _, err := tx.ExecContext(ctx,
				`UPDATE sesi_lelang SET status_sesi = 'Dibatalkan' WHERE id = ?`, s.ID); err != nil {
				return err
			}
			res.NoWinner = true
			endedNoWinner = true
			return nil
		}

		winnerID := *s.IDPemenangSementara
		// Lock the winner's bidder row so the hold close and the
		// add-on charge are atomic against concurrent bids.
		if _, err := a.bidders.GetForUpdate(ctx, tx, winnerID); err != nil {
			return err
		}

		// Reference tables rarely change so load outside the row-locked money tables.
		rule, err := a.escrow.LoadTaxRule(ctx, a.cfg.DefaultTaxID, a.cfg.DefaultMetodeID)
		if err != nil {
			return err
		}

		// Compute the settlement figures (see ComputeFees, tested in
		// service_test.go; semantics mirror the alosaurus-database
		// generator).
		harga := s.HargaSaatIni
		f := ComputeFees(harga, a.cfg.PlatformFeePct, rule)
		biayaAplikasi, pajak := f.BiayaAplikasi, f.NominalPajak
		totalBayar, danaBersih := f.TotalBayar, f.DanaBersih

		// Close the winner's open hold into the escrow ledger: the
		// incumbent's hold equals the final price, so move exactly
		// that out of saldo_tertahan (money is in escrow, not free).
		if s.HargaSaatIni > 0 {
			n, err := tx.ExecContext(ctx,
				`UPDATE bidder
				    SET saldo_tertahan = saldo_tertahan - ?
				  WHERE id = ? AND saldo_tertahan >= ?`,
				s.HargaSaatIni, winnerID, s.HargaSaatIni)
			if err != nil {
				return err
			}
			if cnt, _ := n.RowsAffected(); cnt == 0 {
				return fmt.Errorf("winner %d holds less than the final price; ledger inconsistent", winnerID)
			}
		}
		// Collect tax + service fee from free balance. Note that
		// saldo_tertahan for harga_terbentuk has already been closed
		// above; if the bidder cannot pay the add-on from
		// saldo_tersedia, the transaction is created in
		// "Menunggu Serah Terima Aset" state with a pending note.
		addon := pajak + rule.BiayaLayanan
		pendingNote := ""
		if addon > 0 {
			n, err := tx.ExecContext(ctx,
				`UPDATE bidder
				    SET saldo_tersedia = saldo_tersedia - ?
				  WHERE id = ? AND saldo_tersedia >= ?`,
				addon, winnerID, addon)
			if err != nil {
				return err
			}
			if cnt, _ := n.RowsAffected(); cnt == 0 {
				pendingNote = fmt.Sprintf("Pelunasan pajak+layanan Rp%d tertunda; saldo bidder %d tidak cukup",
					addon, winnerID)
			}
		}

		status := "Menunggu Serah Terima Aset"
		catatan := "Pelunasan via saldo tertahan; menunggu konfirmasi serah terima aset"
		if pendingNote != "" {
			catatan = pendingNote
		}

		// transaksi_escrow has a plain INT PK (explicit ids from the
		// seeder, no AUTO_INCREMENT): allocate the next id inside this
		// same transaction before constructing the row.
		trxID, err := a.escrow.NextTransaksiID(ctx, tx)
		if err != nil {
			return err
		}
		trx := domain.TransaksiEscrow{
			ID:                 trxID,
			KodeTransaksi:      fmt.Sprintf("ALO-TRX-%s-%d", now.Format("20060102150405"), trxID),
			IDSesiLelang:       sesiID,
			IDBidder:           winnerID,
			IDMetodePembayaran: a.cfg.DefaultMetodeID,
			IDJenisPajak:       a.cfg.DefaultTaxID,
			HargaTerbentuk:     harga,
			BiayaAplikasi:      biayaAplikasi,
			NominalPajak:       pajak,
			TotalBayarBidder:   totalBayar,
			DanaBersihSeller:   danaBersih,
			WaktuTransaksi:     now,
			StatusSerahTerima:  status,
			CatatanTransaksi:   catatan,
		}
		if _, err := a.escrow.InsertTransaksi(ctx, tx, trx); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE sesi_lelang SET status_sesi = 'Selesai' WHERE id = ?`, s.ID); err != nil {
			return err
		}

		res.TransaksiID = int64(trxID)
		res.WinnerID = &winnerID
		res.Transaksi = trx
		return nil
	})
	if err != nil {
		return nil, err
	}

	if endedNoWinner {
		a.publishAuctionEnded(ctx, sesiID, nil, "dibatalkan-no-winner")
	} else if !res.NoWinner && !reusedExisting {
		a.publishAuctionSettled(ctx, res)
	}
	return res, nil
}

// SettleDue runs one settlement-tick: finalises every Aktif session
// whose deadline has passed.
func (a *AuctionService) SettleDue(ctx context.Context) (int, error) {
	ids, err := a.sess.DueSessions(ctx, time.Now())
	if err != nil {
		return 0, err
	}
	settled := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return settled, err
		}
		if _, err := a.SettleSession(ctx, id); err != nil {
			// One failure must not stall the rest; log and continue.
			a.log.Error("settle session failed", "sesi", id, "err", err)
			continue
		}
		settled++
	}
	return settled, nil
}

func (a *AuctionService) publishAuctionEnded(ctx context.Context, sesiID int, winner *int, reason string) {
	_ = a.pubs.Publish(ctx, publisher.EventEnvelope{
		Version: 1,
		Event:   publisher.EventAuctionEnded,
		Source:  "alosaurus-backend-go",
		Data:    map[string]any{"sesi_id": sesiID, "winner_id": winner, "reason": reason},
	})
}

func (a *AuctionService) publishAuctionSettled(ctx context.Context, res *SettlementResult) {
	_ = a.pubs.Publish(ctx, publisher.EventEnvelope{
		Version: 1,
		Event:   publisher.EventAuctionSettled,
		Source:  "alosaurus-backend-go",
		Data:    res,
	})
}
