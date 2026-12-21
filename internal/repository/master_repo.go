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

// ErrBadInput reports a validation or referential-integrity rejection.
var ErrBadInput = errors.New("bad input")

// PaginationMeta matches the Java PageResult pagination contract.
type PaginationMeta struct {
	Page         int   `json:"page"`
	Limit        int   `json:"limit"`
	TotalRecords int64 `json:"total_records"`
	TotalPages   int   `json:"total_pages"`
}

// PageResult wraps paginated rows for SwingWorker table views.
type PageResult[T any] struct {
	Items      []T            `json:"items"`
	Pagination PaginationMeta `json:"pagination"`
}

// SellerDTO mirrors the JSON shape consumed by model.Seller.
type SellerDTO struct {
	ID               int     `json:"id_seller"`
	NamaSeller       string  `json:"nama_seller"`
	Kontak           string  `json:"kontak"`
	StatusVerifikasi string  `json:"status_verifikasi"`
	Rating           float64 `json:"rating"`
}

// ItemDTO mirrors the JSON shape consumed by model.Item.
type ItemDTO struct {
	ID           int64   `json:"id_item"`
	KodeItem     string  `json:"kode_item"`
	IDSeller     int     `json:"id_seller"`
	IDKategori   int     `json:"id_kategori"`
	IDPlatform   int     `json:"id_platform"`
	IDRarity     int     `json:"id_rarity"`
	NamaItem     string  `json:"nama_item"`
	HargaDasar   float64 `json:"harga_dasar"`
	Stok         int     `json:"stok"`
	Status       string  `json:"status"`
	NamaSeller   string  `json:"nama_seller,omitempty"`
	NamaKategori string  `json:"nama_kategori,omitempty"`
	NamaPlatform string  `json:"nama_platform,omitempty"`
	NamaRarity   string  `json:"nama_rarity,omitempty"`
}

// ItemFilter filters paginated /item queries.
type ItemFilter struct {
	Search     string
	IDKategori *int
	IDPlatform *int
	IDRarity   *int
	Status     string
	Page       int
	Limit      int
}

// KurasiDTO mirrors the JSON shape consumed by model.KurasiLot.
type KurasiDTO struct {
	ID             int64   `json:"id_kurasi_lot"`
	IDSeller       int     `json:"id_seller"`
	IDItem         int64   `json:"id_item"`
	IDJalur        int     `json:"id_jalur_penjualan"`
	StatusKurasi   string  `json:"status_kurasi"`
	StatusLot      string  `json:"status_lot"`
	CatatanKurator string  `json:"catatan_kurator"`
	NamaSeller     string  `json:"nama_seller,omitempty"`
	KodeItem       string  `json:"kode_item,omitempty"`
	NamaItem       string  `json:"nama_item,omitempty"`
	HargaDasar     float64 `json:"harga_dasar,omitempty"`
	Stok           int     `json:"stok,omitempty"`
	StatusItem     string  `json:"status_item,omitempty"`
	NamaJalur      string  `json:"nama_jalur,omitempty"`
}

// KurasiFilter filters paginated /kurasi queries.
type KurasiFilter struct {
	Search       string
	IDJalur      *int
	StatusKurasi string
	StatusLot    string
	Page         int
	Limit        int
}

// RefSpec describes one lookup table managed through /kategori, /platform, /rarity, /jalur.
type RefSpec struct {
	Slug        string
	Table       string
	NameCol     string
	IDJSONKey   string
	NameJSONKey string
	Label       string
	RefChildTbl string
	RefChildCol string
}

var refSpecs = map[string]RefSpec{
	"kategori": {
		Slug:        "kategori",
		Table:       "kategori",
		NameCol:     "nama_kategori",
		IDJSONKey:   "id_kategori",
		NameJSONKey: "nama_kategori",
		Label:       "Kategori",
		RefChildTbl: "item",
		RefChildCol: "id_kategori",
	},
	"platform": {
		Slug:        "platform",
		Table:       "platform",
		NameCol:     "nama_platform",
		IDJSONKey:   "id_platform",
		NameJSONKey: "nama_platform",
		Label:       "Platform",
		RefChildTbl: "item",
		RefChildCol: "id_platform",
	},
	"rarity": {
		Slug:        "rarity",
		Table:       "rarity",
		NameCol:     "nama_rarity",
		IDJSONKey:   "id_rarity",
		NameJSONKey: "nama_rarity",
		Label:       "Rarity",
		RefChildTbl: "item",
		RefChildCol: "id_rarity",
	},
	"jalur": {
		Slug:        "jalur",
		Table:       "jalur_penjualan",
		NameCol:     "nama_jalur",
		IDJSONKey:   "id_jalur_penjualan",
		NameJSONKey: "nama_jalur",
		Label:       "Jalur penjualan",
		RefChildTbl: "kurasi_lot",
		RefChildCol: "id_jalur_penjualan",
	},
}

// MasterRepo serves Modul 1 (Katalog Item & Referensi) and Modul 2 (Seller & Kurasi Lot).
type MasterRepo struct {
	db *database.DB
}

func NewMasterRepo(db *database.DB) *MasterRepo {
	return &MasterRepo{db: db}
}

func makePagination(page, limit int, total int64) PaginationMeta {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	pages := int(math.Ceil(float64(total) / float64(limit)))
	if pages < 1 {
		pages = 1
	}
	return PaginationMeta{
		Page:         page,
		Limit:        limit,
		TotalRecords: total,
		TotalPages:   pages,
	}
}

// RefSpecOf returns metadata for a supported reference slug.
func RefSpecOf(slug string) (RefSpec, bool) {
	s, ok := refSpecs[slug]
	return s, ok
}

func (r *MasterRepo) ListRef(ctx context.Context, slug string) ([]map[string]any, error) {
	spec, ok := refSpecs[slug]
	if !ok {
		return nil, ErrNotFound
	}
	q := fmt.Sprintf("SELECT id, %s FROM %s ORDER BY id ASC", spec.NameCol, spec.Table)
	rows, err := r.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		var id int
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			spec.IDJSONKey:   id,
			spec.NameJSONKey: name,
		})
	}
	return out, rows.Err()
}

func (r *MasterRepo) CreateRef(ctx context.Context, slug, name string) (map[string]any, error) {
	spec, ok := refSpecs[slug]
	if !ok {
		return nil, ErrNotFound
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: %s tidak boleh kosong", ErrBadInput, spec.NameCol)
	}

	var newID int
	err := r.db.WithTransaction(ctx, func(tx *sql.Tx) error {
		qNext := fmt.Sprintf("SELECT COALESCE(MAX(id), 0) + 1 FROM %s", spec.Table)
		if err := tx.QueryRowContext(ctx, qNext).Scan(&newID); err != nil {
			return err
		}
		qIns := fmt.Sprintf("INSERT INTO %s (id, %s) VALUES (?, ?)", spec.Table, spec.NameCol)
		_, err := tx.ExecContext(ctx, qIns, newID, name)
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		spec.IDJSONKey:   newID,
		spec.NameJSONKey: name,
	}, nil
}

func (r *MasterRepo) UpdateRef(ctx context.Context, slug string, id int, name string) (map[string]any, error) {
	spec, ok := refSpecs[slug]
	if !ok {
		return nil, ErrNotFound
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: %s tidak boleh kosong", ErrBadInput, spec.NameCol)
	}

	q := fmt.Sprintf("UPDATE %s SET %s = ? WHERE id = ?", spec.Table, spec.NameCol)
	res, err := r.db.ExecContext(ctx, q, name, id)
	if err != nil {
		return nil, err
	}
	aff, _ := res.RowsAffected()
	if aff == 0 {
		var exists int
		chk := fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE id = ?", spec.Table)
		if err := r.db.QueryRowContext(ctx, chk, id).Scan(&exists); err != nil || exists == 0 {
			return nil, ErrNotFound
		}
	}
	return map[string]any{
		spec.IDJSONKey:   id,
		spec.NameJSONKey: name,
	}, nil
}

func (r *MasterRepo) DeleteRef(ctx context.Context, slug string, id int) error {
	spec, ok := refSpecs[slug]
	if !ok {
		return ErrNotFound
	}
	var refs int64
	qRef := fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s = ?", spec.RefChildTbl, spec.RefChildCol)
	if err := r.db.QueryRowContext(ctx, qRef, id).Scan(&refs); err != nil {
		return err
	}
	if refs > 0 {
		return fmt.Errorf("%w: %s masih digunakan oleh %d data %s", ErrBadInput, spec.Label, refs, spec.RefChildTbl)
	}
	qDel := fmt.Sprintf("DELETE FROM %s WHERE id = ?", spec.Table)
	res, err := r.db.ExecContext(ctx, qDel, id)
	if err != nil {
		return err
	}
	aff, _ := res.RowsAffected()
	if aff == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Seller (Modul 2.1) ---

func (r *MasterRepo) ListSellers(ctx context.Context, search, status string, page, limit int) (*PageResult[SellerDTO], error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 200 {
		limit = 20
	}
	offset := (page - 1) * limit

	clauses := []string{"1=1"}
	args := make([]any, 0, 4)
	if s := strings.TrimSpace(search); s != "" {
		clauses = append(clauses, "(nama_seller LIKE ? OR kontak LIKE ?)")
		term := "%" + s + "%"
		args = append(args, term, term)
	}
	if st := strings.TrimSpace(status); st != "" && st != "ALL" {
		clauses = append(clauses, "status_verifikasi = ?")
		args = append(args, st)
	}
	whereSQL := "WHERE " + strings.Join(clauses, " AND ")

	var total int64
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM seller "+whereSQL, args...).Scan(&total); err != nil {
		return nil, err
	}

	dataArgs := append(append([]any{}, args...), limit, offset)
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, nama_seller, IFNULL(kontak, ''), status_verifikasi, rating
		   FROM seller `+whereSQL+`
		  ORDER BY id DESC LIMIT ? OFFSET ?`, dataArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]SellerDTO, 0)
	for rows.Next() {
		var s SellerDTO
		if err := rows.Scan(&s.ID, &s.NamaSeller, &s.Kontak, &s.StatusVerifikasi, &s.Rating); err != nil {
			return nil, err
		}
		items = append(items, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &PageResult[SellerDTO]{
		Items:      items,
		Pagination: makePagination(page, limit, total),
	}, nil
}

func (r *MasterRepo) LookupSellers(ctx context.Context) ([]SellerDTO, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, nama_seller, IFNULL(kontak, ''), status_verifikasi, rating
		   FROM seller ORDER BY id ASC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SellerDTO, 0)
	for rows.Next() {
		var s SellerDTO
		if err := rows.Scan(&s.ID, &s.NamaSeller, &s.Kontak, &s.StatusVerifikasi, &s.Rating); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *MasterRepo) GetSeller(ctx context.Context, id int) (*SellerDTO, error) {
	s := &SellerDTO{}
	err := r.db.QueryRowContext(ctx,
		`SELECT id, nama_seller, IFNULL(kontak, ''), status_verifikasi, rating
		   FROM seller WHERE id = ?`, id).
		Scan(&s.ID, &s.NamaSeller, &s.Kontak, &s.StatusVerifikasi, &s.Rating)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (r *MasterRepo) CreateSeller(ctx context.Context, in SellerDTO) (*SellerDTO, error) {
	in.NamaSeller = strings.TrimSpace(in.NamaSeller)
	if in.NamaSeller == "" {
		return nil, fmt.Errorf("%w: nama_seller wajib diisi", ErrBadInput)
	}
	if in.StatusVerifikasi == "" {
		in.StatusVerifikasi = "Menunggu Verifikasi"
	}

	var newID int
	err := r.db.WithTransaction(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) + 1 FROM seller").Scan(&newID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO seller (id, nama_seller, kontak, status_verifikasi, rating)
			 VALUES (?, ?, ?, ?, ?)`,
			newID, in.NamaSeller, strings.TrimSpace(in.Kontak), in.StatusVerifikasi, in.Rating)
		return err
	})
	if err != nil {
		return nil, err
	}
	return r.GetSeller(ctx, newID)
}

func (r *MasterRepo) UpdateSeller(ctx context.Context, id int, in SellerDTO) (*SellerDTO, error) {
	in.NamaSeller = strings.TrimSpace(in.NamaSeller)
	if in.NamaSeller == "" {
		return nil, fmt.Errorf("%w: nama_seller wajib diisi", ErrBadInput)
	}
	if _, err := r.GetSeller(ctx, id); err != nil {
		return nil, err
	}
	_, err := r.db.ExecContext(ctx,
		`UPDATE seller SET nama_seller = ?, kontak = ?, status_verifikasi = ?, rating = ?
		  WHERE id = ?`,
		in.NamaSeller, strings.TrimSpace(in.Kontak), in.StatusVerifikasi, in.Rating, id)
	if err != nil {
		return nil, err
	}
	return r.GetSeller(ctx, id)
}

func (r *MasterRepo) DeleteSeller(ctx context.Context, id int) error {
	var refs int64
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM item WHERE id_seller = ?", id).Scan(&refs); err != nil {
		return err
	}
	if refs > 0 {
		return fmt.Errorf("%w: seller masih memiliki %d item terdaftar", ErrBadInput, refs)
	}
	res, err := r.db.ExecContext(ctx, "DELETE FROM seller WHERE id = ?", id)
	if err != nil {
		return err
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Item (Modul 1.1 & 1.2) ---

func (r *MasterRepo) ListItems(ctx context.Context, f ItemFilter) (*PageResult[ItemDTO], error) {
	page := max(f.Page, 1)
	limit := f.Limit
	if limit < 1 || limit > 200 {
		limit = 20
	}
	offset := (page - 1) * limit

	clauses := []string{"1=1"}
	args := make([]any, 0, 6)
	if s := strings.TrimSpace(f.Search); s != "" {
		clauses = append(clauses, "(i.nama_item LIKE ? OR i.kode_item LIKE ?)")
		term := "%" + s + "%"
		args = append(args, term, term)
	}
	if f.IDKategori != nil && *f.IDKategori > 0 {
		clauses = append(clauses, "i.id_kategori = ?")
		args = append(args, *f.IDKategori)
	}
	if f.IDPlatform != nil && *f.IDPlatform > 0 {
		clauses = append(clauses, "i.id_platform = ?")
		args = append(args, *f.IDPlatform)
	}
	if f.IDRarity != nil && *f.IDRarity > 0 {
		clauses = append(clauses, "i.id_rarity = ?")
		args = append(args, *f.IDRarity)
	}
	if st := strings.TrimSpace(f.Status); st != "" && st != "ALL" {
		clauses = append(clauses, "i.status = ?")
		args = append(args, st)
	}
	whereSQL := "WHERE " + strings.Join(clauses, " AND ")

	var total int64
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM item i "+whereSQL, args...).Scan(&total); err != nil {
		return nil, err
	}

	dataArgs := append(append([]any{}, args...), limit, offset)
	rows, err := r.db.QueryContext(ctx,
		`SELECT i.id, i.kode_item, i.id_seller, i.id_kategori, i.id_platform, i.id_rarity,
		        i.nama_item, i.harga_dasar, i.stok, i.status,
		        IFNULL(s.nama_seller, ''), IFNULL(k.nama_kategori, ''),
		        IFNULL(p.nama_platform, ''), IFNULL(r.nama_rarity, '')
		   FROM item i
		   LEFT JOIN seller s ON s.id = i.id_seller
		   LEFT JOIN kategori k ON k.id = i.id_kategori
		   LEFT JOIN platform p ON p.id = i.id_platform
		   LEFT JOIN rarity r ON r.id = i.id_rarity
		   `+whereSQL+`
		  ORDER BY i.id DESC LIMIT ? OFFSET ?`, dataArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]ItemDTO, 0)
	for rows.Next() {
		var it ItemDTO
		if err := rows.Scan(&it.ID, &it.KodeItem, &it.IDSeller, &it.IDKategori, &it.IDPlatform,
			&it.IDRarity, &it.NamaItem, &it.HargaDasar, &it.Stok, &it.Status,
			&it.NamaSeller, &it.NamaKategori, &it.NamaPlatform, &it.NamaRarity); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &PageResult[ItemDTO]{
		Items:      items,
		Pagination: makePagination(page, limit, total),
	}, nil
}

func (r *MasterRepo) LookupItems(ctx context.Context) ([]ItemDTO, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT i.id, i.kode_item, i.id_seller, i.id_kategori, i.id_platform, i.id_rarity,
		        i.nama_item, i.harga_dasar, i.stok, i.status, IFNULL(s.nama_seller, '')
		   FROM item i
		   LEFT JOIN seller s ON s.id = i.id_seller
		  ORDER BY i.id DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ItemDTO, 0)
	for rows.Next() {
		var it ItemDTO
		if err := rows.Scan(&it.ID, &it.KodeItem, &it.IDSeller, &it.IDKategori, &it.IDPlatform,
			&it.IDRarity, &it.NamaItem, &it.HargaDasar, &it.Stok, &it.Status, &it.NamaSeller); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (r *MasterRepo) GetItem(ctx context.Context, id int64) (*ItemDTO, error) {
	it := &ItemDTO{}
	err := r.db.QueryRowContext(ctx,
		`SELECT i.id, i.kode_item, i.id_seller, i.id_kategori, i.id_platform, i.id_rarity,
		        i.nama_item, i.harga_dasar, i.stok, i.status,
		        IFNULL(s.nama_seller, ''), IFNULL(k.nama_kategori, ''),
		        IFNULL(p.nama_platform, ''), IFNULL(r.nama_rarity, '')
		   FROM item i
		   LEFT JOIN seller s ON s.id = i.id_seller
		   LEFT JOIN kategori k ON k.id = i.id_kategori
		   LEFT JOIN platform p ON p.id = i.id_platform
		   LEFT JOIN rarity r ON r.id = i.id_rarity
		  WHERE i.id = ?`, id).
		Scan(&it.ID, &it.KodeItem, &it.IDSeller, &it.IDKategori, &it.IDPlatform,
			&it.IDRarity, &it.NamaItem, &it.HargaDasar, &it.Stok, &it.Status,
			&it.NamaSeller, &it.NamaKategori, &it.NamaPlatform, &it.NamaRarity)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return it, nil
}

func (r *MasterRepo) CreateItem(ctx context.Context, in ItemDTO) (*ItemDTO, error) {
	in.KodeItem = strings.TrimSpace(in.KodeItem)
	in.NamaItem = strings.TrimSpace(in.NamaItem)
	if in.KodeItem == "" || in.NamaItem == "" {
		return nil, fmt.Errorf("%w: kode_item dan nama_item wajib diisi", ErrBadInput)
	}
	if in.IDSeller <= 0 || in.IDKategori <= 0 || in.IDPlatform <= 0 || in.IDRarity <= 0 {
		return nil, fmt.Errorf("%w: seller, kategori, platform, dan rarity wajib dipilih", ErrBadInput)
	}
	if in.Status == "" {
		in.Status = "Tersedia"
	}

	var newID int64
	err := r.db.WithTransaction(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) + 1 FROM item").Scan(&newID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO item
			 (id, kode_item, id_seller, id_kategori, id_platform, id_rarity, nama_item, harga_dasar, stok, status)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, in.KodeItem, in.IDSeller, in.IDKategori, in.IDPlatform, in.IDRarity,
			in.NamaItem, int64(math.Round(in.HargaDasar)), in.Stok, in.Status)
		return err
	})
	if err != nil {
		return nil, err
	}
	return r.GetItem(ctx, newID)
}

func (r *MasterRepo) UpdateItem(ctx context.Context, id int64, in ItemDTO) (*ItemDTO, error) {
	in.KodeItem = strings.TrimSpace(in.KodeItem)
	in.NamaItem = strings.TrimSpace(in.NamaItem)
	if in.KodeItem == "" || in.NamaItem == "" {
		return nil, fmt.Errorf("%w: kode_item dan nama_item wajib diisi", ErrBadInput)
	}
	if _, err := r.GetItem(ctx, id); err != nil {
		return nil, err
	}
	_, err := r.db.ExecContext(ctx,
		`UPDATE item
		    SET kode_item = ?, id_seller = ?, id_kategori = ?, id_platform = ?, id_rarity = ?,
		        nama_item = ?, harga_dasar = ?, stok = ?, status = ?
		  WHERE id = ?`,
		in.KodeItem, in.IDSeller, in.IDKategori, in.IDPlatform, in.IDRarity,
		in.NamaItem, int64(math.Round(in.HargaDasar)), in.Stok, in.Status, id)
	if err != nil {
		return nil, err
	}
	return r.GetItem(ctx, id)
}

func (r *MasterRepo) DeleteItem(ctx context.Context, id int64) error {
	var refs int64
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kurasi_lot WHERE id_item = ?", id).Scan(&refs); err != nil {
		return err
	}
	if refs > 0 {
		return fmt.Errorf("%w: item sudah masuk %d data kurasi lot", ErrBadInput, refs)
	}
	res, err := r.db.ExecContext(ctx, "DELETE FROM item WHERE id = ?", id)
	if err != nil {
		return err
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Kurasi Lot (Modul 2.2) ---

func (r *MasterRepo) ListKurasi(ctx context.Context, f KurasiFilter) (*PageResult[KurasiDTO], error) {
	page := max(f.Page, 1)
	limit := f.Limit
	if limit < 1 || limit > 200 {
		limit = 20
	}
	offset := (page - 1) * limit

	clauses := []string{"1=1"}
	args := make([]any, 0, 6)
	if s := strings.TrimSpace(f.Search); s != "" {
		clauses = append(clauses, "(i.nama_item LIKE ? OR i.kode_item LIKE ? OR s.nama_seller LIKE ?)")
		term := "%" + s + "%"
		args = append(args, term, term, term)
	}
	if f.IDJalur != nil && *f.IDJalur > 0 {
		clauses = append(clauses, "kl.id_jalur_penjualan = ?")
		args = append(args, *f.IDJalur)
	}
	if st := strings.TrimSpace(f.StatusKurasi); st != "" && st != "ALL" {
		clauses = append(clauses, "kl.status_kurasi = ?")
		args = append(args, st)
	}
	if sl := strings.TrimSpace(f.StatusLot); sl != "" && sl != "ALL" {
		clauses = append(clauses, "kl.status_lot = ?")
		args = append(args, sl)
	}
	whereSQL := "WHERE " + strings.Join(clauses, " AND ")

	var total int64
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*)
		   FROM kurasi_lot kl
		   INNER JOIN item i ON i.id = kl.id_item
		   LEFT JOIN seller s ON s.id = i.id_seller `+whereSQL, args...).Scan(&total)
	if err != nil {
		return nil, err
	}

	dataArgs := append(append([]any{}, args...), limit, offset)
	rows, err := r.db.QueryContext(ctx,
		`SELECT kl.id, i.id_seller, kl.id_item, kl.id_jalur_penjualan,
		        kl.status_kurasi, kl.status_lot, IFNULL(kl.catatan_kurator, ''),
		        IFNULL(s.nama_seller, ''), IFNULL(i.kode_item, ''), IFNULL(i.nama_item, ''),
		        IFNULL(i.harga_dasar, 0), IFNULL(i.stok, 0), IFNULL(i.status, ''),
		        IFNULL(j.nama_jalur, '')
		   FROM kurasi_lot kl
		   INNER JOIN item i ON i.id = kl.id_item
		   LEFT JOIN seller s ON s.id = i.id_seller
		   LEFT JOIN jalur_penjualan j ON j.id = kl.id_jalur_penjualan
		   `+whereSQL+`
		  ORDER BY kl.id DESC LIMIT ? OFFSET ?`, dataArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]KurasiDTO, 0)
	for rows.Next() {
		var k KurasiDTO
		if err := rows.Scan(&k.ID, &k.IDSeller, &k.IDItem, &k.IDJalur,
			&k.StatusKurasi, &k.StatusLot, &k.CatatanKurator,
			&k.NamaSeller, &k.KodeItem, &k.NamaItem,
			&k.HargaDasar, &k.Stok, &k.StatusItem, &k.NamaJalur); err != nil {
			return nil, err
		}
		items = append(items, k)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &PageResult[KurasiDTO]{
		Items:      items,
		Pagination: makePagination(page, limit, total),
	}, nil
}

func (r *MasterRepo) GetKurasi(ctx context.Context, id int64) (*KurasiDTO, error) {
	k := &KurasiDTO{}
	err := r.db.QueryRowContext(ctx,
		`SELECT kl.id, i.id_seller, kl.id_item, kl.id_jalur_penjualan,
		        kl.status_kurasi, kl.status_lot, IFNULL(kl.catatan_kurator, ''),
		        IFNULL(s.nama_seller, ''), IFNULL(i.kode_item, ''), IFNULL(i.nama_item, ''),
		        IFNULL(i.harga_dasar, 0), IFNULL(i.stok, 0), IFNULL(i.status, ''),
		        IFNULL(j.nama_jalur, '')
		   FROM kurasi_lot kl
		   INNER JOIN item i ON i.id = kl.id_item
		   LEFT JOIN seller s ON s.id = i.id_seller
		   LEFT JOIN jalur_penjualan j ON j.id = kl.id_jalur_penjualan
		  WHERE kl.id = ?`, id).
		Scan(&k.ID, &k.IDSeller, &k.IDItem, &k.IDJalur,
			&k.StatusKurasi, &k.StatusLot, &k.CatatanKurator,
			&k.NamaSeller, &k.KodeItem, &k.NamaItem,
			&k.HargaDasar, &k.Stok, &k.StatusItem, &k.NamaJalur)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return k, nil
}

func (r *MasterRepo) CreateKurasi(ctx context.Context, in KurasiDTO) (*KurasiDTO, error) {
	if in.IDItem <= 0 || in.IDJalur <= 0 {
		return nil, fmt.Errorf("%w: id_item dan id_jalur_penjualan wajib dipilih", ErrBadInput)
	}
	if in.StatusKurasi == "" {
		in.StatusKurasi = "Menunggu Cek"
	}
	if in.StatusLot == "" {
		in.StatusLot = "Siap"
	}

	var newID int64
	err := r.db.WithTransaction(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) + 1 FROM kurasi_lot").Scan(&newID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO kurasi_lot (id, id_item, id_jalur_penjualan, status_kurasi, status_lot, catatan_kurator)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			newID, in.IDItem, in.IDJalur, in.StatusKurasi, in.StatusLot, strings.TrimSpace(in.CatatanKurator))
		return err
	})
	if err != nil {
		return nil, err
	}
	return r.GetKurasi(ctx, newID)
}

func (r *MasterRepo) UpdateKurasi(ctx context.Context, id int64, in KurasiDTO) (*KurasiDTO, error) {
	if in.IDItem <= 0 || in.IDJalur <= 0 {
		return nil, fmt.Errorf("%w: id_item dan id_jalur_penjualan wajib dipilih", ErrBadInput)
	}
	if _, err := r.GetKurasi(ctx, id); err != nil {
		return nil, err
	}
	_, err := r.db.ExecContext(ctx,
		`UPDATE kurasi_lot
		    SET id_item = ?, id_jalur_penjualan = ?, status_kurasi = ?, status_lot = ?, catatan_kurator = ?
		  WHERE id = ?`,
		in.IDItem, in.IDJalur, in.StatusKurasi, in.StatusLot, strings.TrimSpace(in.CatatanKurator), id)
	if err != nil {
		return nil, err
	}
	return r.GetKurasi(ctx, id)
}

func (r *MasterRepo) DeleteKurasi(ctx context.Context, id int64) error {
	var refs int64
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sesi_lelang WHERE id_kurasi_lot = ?", id).Scan(&refs); err != nil {
		return err
	}
	if refs > 0 {
		return fmt.Errorf("%w: kurasi lot sudah memiliki %d sesi lelang", ErrBadInput, refs)
	}
	res, err := r.db.ExecContext(ctx, "DELETE FROM kurasi_lot WHERE id = ?", id)
	if err != nil {
		return err
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return ErrNotFound
	}
	return nil
}
