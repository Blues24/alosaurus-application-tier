package service

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"alosaurus-backend-go/internal/publisher"
	"alosaurus-backend-go/internal/repository"
)

// MasterDAO defines the Data Access Object contract for Modul 1 & Modul 2 persistence.
// Implemented by *repository.MasterRepo.
type MasterDAO interface {
	ListRef(ctx context.Context, slug string) ([]map[string]any, error)
	CreateRef(ctx context.Context, slug, name string) (map[string]any, error)
	UpdateRef(ctx context.Context, slug string, id int, name string) (map[string]any, error)
	DeleteRef(ctx context.Context, slug string, id int) error

	ListSellers(ctx context.Context, search, status string, page, limit int) (*repository.PageResult[repository.SellerDTO], error)
	LookupSellers(ctx context.Context) ([]repository.SellerDTO, error)
	CreateSeller(ctx context.Context, in repository.SellerDTO) (*repository.SellerDTO, error)
	UpdateSeller(ctx context.Context, id int, in repository.SellerDTO) (*repository.SellerDTO, error)
	DeleteSeller(ctx context.Context, id int) error

	ListItems(ctx context.Context, f repository.ItemFilter) (*repository.PageResult[repository.ItemDTO], error)
	LookupItems(ctx context.Context) ([]repository.ItemDTO, error)
	CreateItem(ctx context.Context, in repository.ItemDTO) (*repository.ItemDTO, error)
	UpdateItem(ctx context.Context, id int64, in repository.ItemDTO) (*repository.ItemDTO, error)
	DeleteItem(ctx context.Context, id int64) error

	ListKurasi(ctx context.Context, f repository.KurasiFilter) (*repository.PageResult[repository.KurasiDTO], error)
	CreateKurasi(ctx context.Context, in repository.KurasiDTO) (*repository.KurasiDTO, error)
	UpdateKurasi(ctx context.Context, id int64, in repository.KurasiDTO) (*repository.KurasiDTO, error)
	DeleteKurasi(ctx context.Context, id int64) error
}

// MasterService orchestrates Modul 1 (Referensi & Master Item) and Modul 2 (Seller & Kurasi Lot)
// business validation, DAO persistence, and realtime WebSocket notifications.
type MasterService struct {
	dao MasterDAO
	pub publisher.EventPublisher
	log *slog.Logger
}

func NewMasterService(dao MasterDAO, pub publisher.EventPublisher, log *slog.Logger) *MasterService {
	if pub == nil {
		pub = publisher.NoopPublisher{}
	}
	if log == nil {
		log = slog.Default()
	}
	return &MasterService{dao: dao, pub: pub, log: log}
}

func (s *MasterService) publishAsync(event string, data any) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.pub.Publish(ctx, publisher.EventEnvelope{
			Version: 1,
			Event:   event,
			Source:  "alosaurus-backend-go",
			Data:    data,
		}); err != nil {
			s.log.Warn("ws publish failed", "event", event, "err", err)
		}
	}()
}

// --- Referensi (Modul 1) ---

func (s *MasterService) ListRef(ctx context.Context, slug string) ([]map[string]any, error) {
	return s.dao.ListRef(ctx, slug)
}

func (s *MasterService) CreateRef(ctx context.Context, slug, name string) (map[string]any, error) {
	spec, ok := repository.RefSpecOf(slug)
	if !ok {
		return nil, repository.ErrNotFound
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: %s tidak boleh kosong", repository.ErrBadInput, spec.NameJSONKey)
	}
	row, err := s.dao.CreateRef(ctx, slug, name)
	if err != nil {
		return nil, err
	}
	s.publishAsync("referensi_updated", map[string]any{"type": slug, "action": "create", "data": row})
	return row, nil
}

func (s *MasterService) UpdateRef(ctx context.Context, slug string, id int, name string) (map[string]any, error) {
	spec, ok := repository.RefSpecOf(slug)
	if !ok {
		return nil, repository.ErrNotFound
	}
	name = strings.TrimSpace(name)
	if id <= 0 || name == "" {
		return nil, fmt.Errorf("%w: id dan %s wajib valid", repository.ErrBadInput, spec.NameJSONKey)
	}
	row, err := s.dao.UpdateRef(ctx, slug, id, name)
	if err != nil {
		return nil, err
	}
	s.publishAsync("referensi_updated", map[string]any{"type": slug, "action": "update", "data": row})
	return row, nil
}

func (s *MasterService) DeleteRef(ctx context.Context, slug string, id int) error {
	if id <= 0 {
		return fmt.Errorf("%w: invalid id", repository.ErrBadInput)
	}
	if err := s.dao.DeleteRef(ctx, slug, id); err != nil {
		return err
	}
	s.publishAsync("referensi_updated", map[string]any{"type": slug, "action": "delete", "id": id})
	return nil
}

// --- Seller (Modul 2.1) ---

func (s *MasterService) LookupSellers(ctx context.Context) ([]repository.SellerDTO, error) {
	return s.dao.LookupSellers(ctx)
}

func (s *MasterService) ListSellers(ctx context.Context, search, status string, page, limit int) (*repository.PageResult[repository.SellerDTO], error) {
	return s.dao.ListSellers(ctx, search, status, page, limit)
}

func (s *MasterService) CreateSeller(ctx context.Context, in repository.SellerDTO) (*repository.SellerDTO, error) {
	in.NamaSeller = strings.TrimSpace(in.NamaSeller)
	in.Kontak = strings.TrimSpace(in.Kontak)
	if in.NamaSeller == "" {
		return nil, fmt.Errorf("%w: nama_seller wajib diisi", repository.ErrBadInput)
	}
	if in.Rating < 0 || in.Rating > 5 {
		return nil, fmt.Errorf("%w: rating seller harus di antara 0 dan 5", repository.ErrBadInput)
	}
	if in.StatusVerifikasi == "" {
		in.StatusVerifikasi = "Menunggu Verifikasi"
	}
	row, err := s.dao.CreateSeller(ctx, in)
	if err != nil {
		return nil, err
	}
	s.publishAsync("seller_updated", map[string]any{"action": "create", "data": row})
	return row, nil
}

func (s *MasterService) UpdateSeller(ctx context.Context, id int, in repository.SellerDTO) (*repository.SellerDTO, error) {
	if id <= 0 {
		return nil, fmt.Errorf("%w: invalid seller id", repository.ErrBadInput)
	}
	in.NamaSeller = strings.TrimSpace(in.NamaSeller)
	in.Kontak = strings.TrimSpace(in.Kontak)
	if in.NamaSeller == "" {
		return nil, fmt.Errorf("%w: nama_seller wajib diisi", repository.ErrBadInput)
	}
	if in.Rating < 0 || in.Rating > 5 {
		return nil, fmt.Errorf("%w: rating seller harus di antara 0 dan 5", repository.ErrBadInput)
	}
	row, err := s.dao.UpdateSeller(ctx, id, in)
	if err != nil {
		return nil, err
	}
	s.publishAsync("seller_updated", map[string]any{"action": "update", "data": row})
	return row, nil
}

func (s *MasterService) DeleteSeller(ctx context.Context, id int) error {
	if id <= 0 {
		return fmt.Errorf("%w: invalid seller id", repository.ErrBadInput)
	}
	if err := s.dao.DeleteSeller(ctx, id); err != nil {
		return err
	}
	s.publishAsync("seller_updated", map[string]any{"action": "delete", "id_seller": id})
	return nil
}

// --- Item (Modul 1.1 & 1.2) ---

func (s *MasterService) LookupItems(ctx context.Context) ([]repository.ItemDTO, error) {
	return s.dao.LookupItems(ctx)
}

func (s *MasterService) ListItems(ctx context.Context, f repository.ItemFilter) (*repository.PageResult[repository.ItemDTO], error) {
	return s.dao.ListItems(ctx, f)
}

func (s *MasterService) CreateItem(ctx context.Context, in repository.ItemDTO) (*repository.ItemDTO, error) {
	if err := validateItemInput(&in); err != nil {
		return nil, err
	}
	row, err := s.dao.CreateItem(ctx, in)
	if err != nil {
		return nil, err
	}
	s.publishAsync("item_updated", map[string]any{"action": "create", "data": row})
	return row, nil
}

func (s *MasterService) UpdateItem(ctx context.Context, id int64, in repository.ItemDTO) (*repository.ItemDTO, error) {
	if id <= 0 {
		return nil, fmt.Errorf("%w: invalid item id", repository.ErrBadInput)
	}
	if err := validateItemInput(&in); err != nil {
		return nil, err
	}
	row, err := s.dao.UpdateItem(ctx, id, in)
	if err != nil {
		return nil, err
	}
	s.publishAsync("item_updated", map[string]any{"action": "update", "data": row})
	return row, nil
}

func (s *MasterService) DeleteItem(ctx context.Context, id int64) error {
	if id <= 0 {
		return fmt.Errorf("%w: invalid item id", repository.ErrBadInput)
	}
	if err := s.dao.DeleteItem(ctx, id); err != nil {
		return err
	}
	s.publishAsync("item_updated", map[string]any{"action": "delete", "id_item": id})
	return nil
}

func validateItemInput(in *repository.ItemDTO) error {
	in.KodeItem = strings.TrimSpace(in.KodeItem)
	in.NamaItem = strings.TrimSpace(in.NamaItem)
	if in.KodeItem == "" || in.NamaItem == "" {
		return fmt.Errorf("%w: kode_item dan nama_item wajib diisi", repository.ErrBadInput)
	}
	if in.IDSeller <= 0 || in.IDKategori <= 0 || in.IDPlatform <= 0 || in.IDRarity <= 0 {
		return fmt.Errorf("%w: seller, kategori, platform, dan rarity wajib dipilih", repository.ErrBadInput)
	}
	if in.HargaDasar < 0 || in.Stok < 0 {
		return fmt.Errorf("%w: harga_dasar dan stok tidak boleh negatif", repository.ErrBadInput)
	}
	if in.Status == "" {
		in.Status = "Tersedia"
	}
	return nil
}

// --- Kurasi Lot (Modul 2.2) ---

func (s *MasterService) ListKurasi(ctx context.Context, f repository.KurasiFilter) (*repository.PageResult[repository.KurasiDTO], error) {
	return s.dao.ListKurasi(ctx, f)
}

func (s *MasterService) CreateKurasi(ctx context.Context, in repository.KurasiDTO) (*repository.KurasiDTO, error) {
	if in.IDItem <= 0 || in.IDJalur <= 0 {
		return nil, fmt.Errorf("%w: id_item dan id_jalur_penjualan wajib dipilih", repository.ErrBadInput)
	}
	if in.StatusKurasi == "" {
		in.StatusKurasi = "Menunggu Cek"
	}
	if in.StatusLot == "" {
		in.StatusLot = "Siap"
	}
	row, err := s.dao.CreateKurasi(ctx, in)
	if err != nil {
		return nil, err
	}
	s.publishAsync("lot_status_changed", map[string]any{"action": "create", "data": row})
	return row, nil
}

func (s *MasterService) UpdateKurasi(ctx context.Context, id int64, in repository.KurasiDTO) (*repository.KurasiDTO, error) {
	if id <= 0 || in.IDItem <= 0 || in.IDJalur <= 0 {
		return nil, fmt.Errorf("%w: id, id_item, dan id_jalur_penjualan wajib valid", repository.ErrBadInput)
	}
	row, err := s.dao.UpdateKurasi(ctx, id, in)
	if err != nil {
		return nil, err
	}
	s.publishAsync("lot_status_changed", map[string]any{"action": "update", "data": row})
	return row, nil
}

func (s *MasterService) DeleteKurasi(ctx context.Context, id int64) error {
	if id <= 0 {
		return fmt.Errorf("%w: invalid kurasi id", repository.ErrBadInput)
	}
	if err := s.dao.DeleteKurasi(ctx, id); err != nil {
		return err
	}
	s.publishAsync("lot_status_changed", map[string]any{"action": "delete", "id_kurasi_lot": id})
	return nil
}
