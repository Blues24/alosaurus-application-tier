package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"

	"alosaurus-backend-go/internal/database"
)

// PortalBidderDTO matches model.Bidder in the Java desktop client.
type PortalBidderDTO struct {
	ID            int    `json:"id_bidder"`
	NamaBidder    string `json:"nama_bidder"`
	Email         string `json:"email"`
	SaldoTersedia int64  `json:"saldo_tersedia"`
	SaldoTertahan int64  `json:"saldo_tertahan"`
	StatusAkun    string `json:"status_akun"`
}

// UserLotDTO matches model.UserLotItem in the Java desktop client.
type UserLotDTO struct {
	IDKurasiLot         int64  `json:"id_kurasi_lot"`
	IDItem              int64  `json:"id_item"`
	KodeItem            string `json:"kode_item"`
	NamaItem            string `json:"nama_item"`
	HargaDasar          int64  `json:"harga_dasar"`
	Stok                int    `json:"stok"`
	StatusItem          string `json:"status_item"`
	NamaSeller          string `json:"nama_seller"`
	NamaKategori        string `json:"nama_kategori"`
	NamaPlatform        string `json:"nama_platform"`
	NamaRarity          string `json:"nama_rarity"`
	IDJalurPenjualan    int    `json:"id_jalur_penjualan"`
	NamaJalur           string `json:"nama_jalur"`
	StatusLot           string `json:"status_lot"`
	IDSesiLelang        int64  `json:"id_sesi_lelang"`
	KelipatanBid        int64  `json:"kelipatan_bid"`
	HargaSaatIni        int64  `json:"harga_saat_ini"`
	IDPemenangSementara *int   `json:"id_pemenang_sementara"`
	PemenangSementara   string `json:"pemenang_sementara"`
	StatusSesi          string `json:"status_sesi"`
	WaktuSelesai        string `json:"waktu_selesai"`
}

// BidEntryDTO matches model.BidEntry in the Java desktop client.
type BidEntryDTO struct {
	ID         int64  `json:"id"`
	IDLot      int64  `json:"id_lot"`
	IDBidder   int    `json:"id_bidder"`
	NamaBidder string `json:"nama_bidder"`
	NominalBid int64  `json:"nominal_bid"`
	WaktuBid   string `json:"waktu_bid"`
	StatusBid  string `json:"status_bid"`
}

// EscrowMutationDTO matches model.EscrowMutation in the Java desktop client.
type EscrowMutationDTO struct {
	ID          int64  `json:"id"`
	IDBidder    int    `json:"id_bidder"`
	JenisMutasi string `json:"jenis_mutasi"`
	Nominal     int64  `json:"nominal"`
	Keterangan  string `json:"keterangan"`
	WaktuMutasi string `json:"waktu_mutasi"`
}

// UserTransactionDTO matches model.UserTransaction in the Java desktop client.
type UserTransactionDTO struct {
	ID                int64  `json:"id"`
	KodeTransaksi     string `json:"kode_transaksi"`
	IDSesiLelang      int64  `json:"id_sesi_lelang"`
	HargaTerbentuk    int64  `json:"harga_terbentuk"`
	BiayaAplikasi     int64  `json:"biaya_aplikasi"`
	NominalPajak      int64  `json:"nominal_pajak"`
	TotalBayarBidder  int64  `json:"total_bayar_bidder"`
	WaktuTransaksi    string `json:"waktu_transaksi"`
	StatusSerahTerima string `json:"status_serah_terima"`
	CatatanTransaksi  string `json:"catatan_transaksi"`
	NamaMetode        string `json:"nama_metode"`
}

// BidActionResult matches UserApiClient.BidActionResult.
type BidActionResult struct {
	Bidder            *PortalBidderDTO `json:"bidder"`
	IDKurasiLot       int64            `json:"id_kurasi_lot"`
	NamaItem          string           `json:"nama_item"`
	HargaSaatIni      int64            `json:"harga_saat_ini"`
	PemenangSementara string           `json:"pemenang_sementara"`
	Bids              []BidEntryDTO    `json:"bids"`
}

// FlashSaleResult matches UserApiClient.FlashSaleResult.
type FlashSaleResult struct {
	KodeTransaksi string           `json:"kode_transaksi"`
	NamaItem      string           `json:"nama_item"`
	StokTersisa   int              `json:"stok_tersisa"`
	TotalBayar    int64            `json:"total_bayar"`
	Bidder        *PortalBidderDTO `json:"bidder"`
}

// UserPortalRepo backs the bidder/buyer portal endpoints (/user/*).
type UserPortalRepo struct {
	db *database.DB
}

func NewUserPortalRepo(db *database.DB) *UserPortalRepo {
	return &UserPortalRepo{db: db}
}

// EnsureSchema creates isolated User Portal support tables if missing.
func (r *UserPortalRepo) EnsureSchema(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS riwayat_bid_lot (
			id          INT AUTO_INCREMENT PRIMARY KEY,
			id_lot      INT          NOT NULL,
			id_bidder   INT          NOT NULL,
			nama_bidder VARCHAR(100) NOT NULL,
			nominal_bid BIGINT       NOT NULL,
			waktu_bid   DATETIME     NOT NULL,
			status_bid  VARCHAR(30)  NOT NULL,
			INDEX idx_bid_lot (id_lot, nominal_bid)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
	`); err != nil {
		return fmt.Errorf("ensure riwayat_bid_lot: %w", err)
	}

	if _, err := r.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS mutasi_escrow (
			id           INT AUTO_INCREMENT PRIMARY KEY,
			id_bidder    INT          NOT NULL,
			jenis_mutasi VARCHAR(40)  NOT NULL,
			nominal      BIGINT       NOT NULL,
			keterangan   VARCHAR(255) NOT NULL,
			waktu_mutasi DATETIME     NOT NULL,
			INDEX idx_mutasi_bidder (id_bidder)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
	`); err != nil {
		return fmt.Errorf("ensure mutasi_escrow: %w", err)
	}

	return nil
}

func (r *UserPortalRepo) ListBidders(ctx context.Context) ([]PortalBidderDTO, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, nama_bidder, email, saldo_tersedia, saldo_tertahan, status_akun
		   FROM bidder ORDER BY id ASC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]PortalBidderDTO, 0)
	for rows.Next() {
		var b PortalBidderDTO
		if err := rows.Scan(&b.ID, &b.NamaBidder, &b.Email, &b.SaldoTersedia, &b.SaldoTertahan, &b.StatusAkun); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r *UserPortalRepo) GetBidderByID(ctx context.Context, id int) (*PortalBidderDTO, error) {
	return getBidderQuerier(ctx, r.db.DB, id)
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func getBidderQuerier(ctx context.Context, q rowQuerier, id int) (*PortalBidderDTO, error) {
	b := &PortalBidderDTO{}
	err := q.QueryRowContext(ctx,
		`SELECT id, nama_bidder, email, saldo_tersedia, saldo_tertahan, status_akun
		   FROM bidder WHERE id = ? LIMIT 1`, id).
		Scan(&b.ID, &b.NamaBidder, &b.Email, &b.SaldoTersedia, &b.SaldoTertahan, &b.StatusAkun)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (r *UserPortalRepo) FindCatalog(ctx context.Context, search, jalur string, page, limit int) (*PageResult[UserLotDTO], error) {
	page = max(page, 1)
	if limit < 1 || limit > 100 {
		limit = 20
	}
	offset := (page - 1) * limit

	clauses := []string{"i.status = 'Tersedia'", "i.stok > 0", "kl.status_kurasi = 'Disetujui'"}
	args := make([]any, 0, 3)
	if s := strings.TrimSpace(search); s != "" {
		clauses = append(clauses, "(i.nama_item LIKE ? OR i.kode_item LIKE ?)")
		term := "%" + s + "%"
		args = append(args, term, term)
	}
	if j := strings.TrimSpace(jalur); j != "" && j != "ALL" {
		clauses = append(clauses, "j.nama_jalur = ?")
		args = append(args, j)
	}
	whereSQL := "WHERE " + strings.Join(clauses, " AND ")

	var total int64
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*)
		   FROM kurasi_lot kl
		   INNER JOIN item i ON i.id = kl.id_item
		   INNER JOIN jalur_penjualan j ON j.id = kl.id_jalur_penjualan `+whereSQL, args...).Scan(&total)
	if err != nil {
		return nil, err
	}

	dataArgs := append(append([]any{}, args...), limit, offset)
	rows, err := r.db.QueryContext(ctx,
		`SELECT kl.id, i.id, i.kode_item, i.nama_item, i.harga_dasar, i.stok, i.status,
		        IFNULL(s.nama_seller, ''), IFNULL(k.nama_kategori, ''),
		        IFNULL(p.nama_platform, ''), IFNULL(r.nama_rarity, ''),
		        j.id, j.nama_jalur, kl.status_lot,
		        COALESCE(sl.id, 0), COALESCE(sl.kelipatan_bid, 50000),
		        COALESCE(sl.harga_saat_ini, i.harga_dasar),
		        sl.id_pemenang_sementara, IFNULL(pb.nama_bidder, 'Belum ada'),
		        COALESCE(sl.status_sesi, 'Berlangsung'),
		        IFNULL(DATE_FORMAT(sl.waktu_selesai, '%Y-%m-%d %H:%i:%s'), '')
		   FROM kurasi_lot kl
		   INNER JOIN item i ON i.id = kl.id_item
		   LEFT JOIN seller s ON s.id = i.id_seller
		   LEFT JOIN kategori k ON k.id = i.id_kategori
		   LEFT JOIN platform p ON p.id = i.id_platform
		   LEFT JOIN rarity r ON r.id = i.id_rarity
		   INNER JOIN jalur_penjualan j ON j.id = kl.id_jalur_penjualan
		   LEFT JOIN sesi_lelang sl ON sl.id_kurasi_lot = kl.id
		   LEFT JOIN bidder pb ON pb.id = sl.id_pemenang_sementara
		   `+whereSQL+`
		  ORDER BY kl.id DESC LIMIT ? OFFSET ?`, dataArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]UserLotDTO, 0)
	for rows.Next() {
		var it UserLotDTO
		var winner sql.NullInt64
		if err := rows.Scan(
			&it.IDKurasiLot, &it.IDItem, &it.KodeItem, &it.NamaItem, &it.HargaDasar, &it.Stok, &it.StatusItem,
			&it.NamaSeller, &it.NamaKategori, &it.NamaPlatform, &it.NamaRarity,
			&it.IDJalurPenjualan, &it.NamaJalur, &it.StatusLot,
			&it.IDSesiLelang, &it.KelipatanBid, &it.HargaSaatIni,
			&winner, &it.PemenangSementara, &it.StatusSesi, &it.WaktuSelesai,
		); err != nil {
			return nil, err
		}
		if winner.Valid {
			w := int(winner.Int64)
			it.IDPemenangSementara = &w
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &PageResult[UserLotDTO]{
		Items:      items,
		Pagination: makePagination(page, limit, total),
	}, nil
}

func (r *UserPortalRepo) GetBidHistory(ctx context.Context, lotID int64) ([]BidEntryDTO, error) {
	return getBidHistoryQuerier(ctx, r.db.DB, lotID)
}

type rowsQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func getBidHistoryQuerier(ctx context.Context, q rowsQuerier, lotID int64) ([]BidEntryDTO, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT id, id_lot, id_bidder, nama_bidder, nominal_bid,
		        DATE_FORMAT(waktu_bid, '%Y-%m-%d %H:%i:%s'), status_bid
		   FROM riwayat_bid_lot
		  WHERE id_lot = ?
		  ORDER BY nominal_bid DESC, id DESC LIMIT 30`, lotID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]BidEntryDTO, 0)
	for rows.Next() {
		var b BidEntryDTO
		if err := rows.Scan(&b.ID, &b.IDLot, &b.IDBidder, &b.NamaBidder, &b.NominalBid, &b.WaktuBid, &b.StatusBid); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r *UserPortalRepo) GetMutasiByBidder(ctx context.Context, bidderID int) ([]EscrowMutationDTO, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, id_bidder, jenis_mutasi, nominal, keterangan,
		        DATE_FORMAT(waktu_mutasi, '%Y-%m-%d %H:%i:%s')
		   FROM mutasi_escrow
		  WHERE id_bidder = ?
		  ORDER BY id DESC LIMIT 50`, bidderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]EscrowMutationDTO, 0)
	for rows.Next() {
		var m EscrowMutationDTO
		if err := rows.Scan(&m.ID, &m.IDBidder, &m.JenisMutasi, &m.Nominal, &m.Keterangan, &m.WaktuMutasi); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *UserPortalRepo) GetTransaksiByBidder(ctx context.Context, bidderID int) ([]UserTransactionDTO, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT t.id, t.kode_transaksi, t.id_sesi_lelang, t.harga_terbentuk, t.biaya_aplikasi,
		        t.nominal_pajak, t.total_bayar_bidder,
		        DATE_FORMAT(t.waktu_transaksi, '%Y-%m-%d %H:%i:%s'),
		        t.status_serah_terima, IFNULL(t.catatan_transaksi, ''), IFNULL(mp.nama_metode, 'Escrow')
		   FROM transaksi_escrow t
		   LEFT JOIN metode_pembayaran mp ON mp.id = t.id_metode_pembayaran
		  WHERE t.id_bidder = ?
		  ORDER BY t.id DESC LIMIT 50`, bidderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]UserTransactionDTO, 0)
	for rows.Next() {
		var t UserTransactionDTO
		if err := rows.Scan(
			&t.ID, &t.KodeTransaksi, &t.IDSesiLelang, &t.HargaTerbentuk, &t.BiayaAplikasi,
			&t.NominalPajak, &t.TotalBayarBidder, &t.WaktuTransaksi,
			&t.StatusSerahTerima, &t.CatatanTransaksi, &t.NamaMetode,
		); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *UserPortalRepo) TopUp(ctx context.Context, bidderID int, nominal int64, metode string) (*PortalBidderDTO, error) {
	if bidderID <= 0 || nominal <= 0 {
		return nil, fmt.Errorf("%w: id_bidder dan nominal harus positif", ErrBadInput)
	}
	metode = strings.TrimSpace(metode)
	if metode == "" {
		metode = "QRIS"
	}

	var out *PortalBidderDTO
	err := r.db.WithTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := getBidderQuerier(ctx, tx, bidderID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE bidder SET saldo_tersedia = saldo_tersedia + ? WHERE id = ?", nominal, bidderID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO mutasi_escrow (id_bidder, jenis_mutasi, nominal, keterangan, waktu_mutasi)
			 VALUES (?, 'Top-Up', ?, ?, NOW())`,
			bidderID, nominal, "Top-up saldo via "+metode); err != nil {
			return err
		}
		var err error
		out, err = getBidderQuerier(ctx, tx, bidderID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *UserPortalRepo) PlaceBid(ctx context.Context, lotID int64, bidderID int, nominal int64) (*BidActionResult, error) {
	if lotID <= 0 || bidderID <= 0 || nominal <= 0 {
		return nil, fmt.Errorf("%w: parameter bid tidak lengkap", ErrBadInput)
	}

	var res *BidActionResult
	err := r.db.WithTransaction(ctx, func(tx *sql.Tx) error {
		b, err := getBidderQuerier(ctx, tx, bidderID)
		if err != nil {
			return err
		}

		var namaItem string
		var currentPrice int64
		var sesiID int64
		var prevWinner sql.NullInt64

		err = tx.QueryRowContext(ctx,
			`SELECT i.nama_item,
			        COALESCE(sl.id, 0),
			        COALESCE(sl.harga_saat_ini, i.harga_dasar),
			        sl.id_pemenang_sementara
			   FROM kurasi_lot kl
			   INNER JOIN item i ON i.id = kl.id_item
			   LEFT JOIN sesi_lelang sl ON sl.id_kurasi_lot = kl.id
			  WHERE kl.id = ? LIMIT 1 FOR UPDATE`, lotID).
			Scan(&namaItem, &sesiID, &currentPrice, &prevWinner)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: lot lelang tidak ditemukan", ErrNotFound)
		}
		if err != nil {
			return err
		}

		if nominal <= currentPrice {
			return fmt.Errorf("%w: nominal bid harus lebih besar dari harga saat ini (Rp %d)", ErrBadInput, currentPrice)
		}

		effectiveAvail := b.SaldoTersedia
		if prevWinner.Valid && int(prevWinner.Int64) == bidderID {
			effectiveAvail += currentPrice
		}
		if effectiveAvail < nominal {
			return fmt.Errorf("%w: saldo tersedia tidak mencukupi untuk menahan jaminan escrow sebesar Rp %d", ErrBadInput, nominal)
		}

		if prevWinner.Valid {
			if _, err := tx.ExecContext(ctx,
				`UPDATE bidder
				    SET saldo_tersedia = saldo_tersedia + ?,
				        saldo_tertahan = GREATEST(0, saldo_tertahan - ?)
				  WHERE id = ?`,
				currentPrice, currentPrice, int(prevWinner.Int64)); err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE bidder
			    SET saldo_tersedia = saldo_tersedia - ?,
			        saldo_tertahan = saldo_tertahan + ?
			  WHERE id = ?`, nominal, nominal, bidderID); err != nil {
			return err
		}

		if sesiID == 0 {
			if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) + 1 FROM sesi_lelang").Scan(&sesiID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO sesi_lelang
				 (id, id_kurasi_lot, waktu_mulai, waktu_selesai, kelipatan_bid, harga_saat_ini, id_pemenang_sementara, status_sesi)
				 VALUES (?, ?, NOW(), DATE_ADD(NOW(), INTERVAL 30 MINUTE), 50000, ?, ?, 'Berlangsung')`,
				sesiID, lotID, nominal, bidderID); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx,
				`UPDATE sesi_lelang
				    SET harga_saat_ini = ?, id_pemenang_sementara = ?, status_sesi = 'Berlangsung'
				  WHERE id = ?`, nominal, bidderID, sesiID); err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE riwayat_bid_lot SET status_bid = 'Outbid'
			  WHERE id_lot = ? AND status_bid = 'Tertinggi'`, lotID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO riwayat_bid_lot (id_lot, id_bidder, nama_bidder, nominal_bid, waktu_bid, status_bid)
			 VALUES (?, ?, ?, ?, NOW(), 'Tertinggi')`,
			lotID, bidderID, b.NamaBidder, nominal); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO mutasi_escrow (id_bidder, jenis_mutasi, nominal, keterangan, waktu_mutasi)
			 VALUES (?, 'Tahan Escrow', ?, ?, NOW())`,
			bidderID, nominal, fmt.Sprintf("Jaminan bid Lot #%d (%s)", lotID, namaItem)); err != nil {
			return err
		}

		updatedBidder, err := getBidderQuerier(ctx, tx, bidderID)
		if err != nil {
			return err
		}
		bids, err := getBidHistoryQuerier(ctx, tx, lotID)
		if err != nil {
			return err
		}
		res = &BidActionResult{
			Bidder:            updatedBidder,
			IDKurasiLot:       lotID,
			NamaItem:          namaItem,
			HargaSaatIni:      nominal,
			PemenangSementara: b.NamaBidder,
			Bids:              bids,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (r *UserPortalRepo) BuyFlashSale(ctx context.Context, lotID int64, bidderID int, qty int) (*FlashSaleResult, error) {
	if lotID <= 0 || bidderID <= 0 || qty <= 0 {
		return nil, fmt.Errorf("%w: parameter pembelian flash sale tidak valid", ErrBadInput)
	}

	var res *FlashSaleResult
	err := r.db.WithTransaction(ctx, func(tx *sql.Tx) error {
		b, err := getBidderQuerier(ctx, tx, bidderID)
		if err != nil {
			return err
		}

		var itemID int64
		var namaItem string
		var hargaDasarUnit int64
		var stok int
		var sesiID int64

		err = tx.QueryRowContext(ctx,
			`SELECT i.id, i.nama_item, i.harga_dasar, i.stok, COALESCE(sl.id, 0)
			   FROM kurasi_lot kl
			   INNER JOIN item i ON i.id = kl.id_item
			   LEFT JOIN sesi_lelang sl ON sl.id_kurasi_lot = kl.id
			  WHERE kl.id = ? LIMIT 1 FOR UPDATE`, lotID).
			Scan(&itemID, &namaItem, &hargaDasarUnit, &stok, &sesiID)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: item flash sale tidak ditemukan", ErrNotFound)
		}
		if err != nil {
			return err
		}
		if stok < qty {
			return fmt.Errorf("%w: stok tersisa hanya %d unit", ErrBadInput, stok)
		}

		hargaDasar := hargaDasarUnit * int64(qty)
		biayaApp := int64(math.Round(float64(hargaDasar) * 0.05))
		pajak := int64(math.Round(float64(hargaDasar) * 0.12))
		totalBayar := hargaDasar + biayaApp + pajak
		danaSeller := hargaDasar - biayaApp

		if b.SaldoTersedia < totalBayar {
			return fmt.Errorf("%w: saldo tersedia kurang. Total bayar (+fee & pajak): Rp %d", ErrBadInput, totalBayar)
		}

		newStok := stok - qty
		newStatus := "Tersedia"
		if newStok <= 0 {
			newStatus = "Habis"
		}
		if _, err := tx.ExecContext(ctx, "UPDATE item SET stok = ?, status = ? WHERE id = ?", newStok, newStatus, itemID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE bidder SET saldo_tersedia = saldo_tersedia - ? WHERE id = ?", totalBayar, bidderID); err != nil {
			return err
		}

		if sesiID == 0 {
			if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) + 1 FROM sesi_lelang").Scan(&sesiID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO sesi_lelang
				 (id, id_kurasi_lot, waktu_mulai, waktu_selesai, kelipatan_bid, harga_saat_ini, id_pemenang_sementara, status_sesi)
				 VALUES (?, ?, NOW(), NOW(), 0, ?, ?, 'Selesai')`,
				sesiID, lotID, hargaDasar, bidderID); err != nil {
				return err
			}
		}

		var trxID int64
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) + 1 FROM transaksi_escrow").Scan(&trxID); err != nil {
			return err
		}
		kodeTrx := fmt.Sprintf("ALO-FS-%06d", trxID)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO transaksi_escrow
			 (id, kode_transaksi, id_sesi_lelang, id_bidder, id_metode_pembayaran, id_jenis_pajak,
			  harga_terbentuk, biaya_aplikasi, nominal_pajak, total_bayar_bidder, dana_bersih_seller,
			  waktu_transaksi, status_serah_terima, catatan_transaksi)
			 VALUES (?, ?, ?, ?, 1, 1, ?, ?, ?, ?, ?, NOW(), 'Selesai - Pembelian Flash Sale', ?)`,
			trxID, kodeTrx, sesiID, bidderID, hargaDasar, biayaApp, pajak, totalBayar, danaSeller,
			fmt.Sprintf("Klaim Flash Sale %s (x%d)", namaItem, qty)); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx,
			`INSERT INTO mutasi_escrow (id_bidder, jenis_mutasi, nominal, keterangan, waktu_mutasi)
			 VALUES (?, 'Pelunasan', ?, ?, NOW())`,
			bidderID, totalBayar, fmt.Sprintf("Pembelian Flash Sale %s (%s)", kodeTrx, namaItem)); err != nil {
			return err
		}

		updatedBidder, err := getBidderQuerier(ctx, tx, bidderID)
		if err != nil {
			return err
		}
		res = &FlashSaleResult{
			KodeTransaksi: kodeTrx,
			NamaItem:      namaItem,
			StokTersisa:   newStok,
			TotalBayar:    totalBayar,
			Bidder:        updatedBidder,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}
