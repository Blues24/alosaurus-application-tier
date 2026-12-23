package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"alosaurus-backend-go/internal/publisher"
	"alosaurus-backend-go/internal/repository"
)

type stubMasterDAO struct {
	createdItem *repository.ItemDTO
}

func (s *stubMasterDAO) ListRef(context.Context, string) ([]map[string]any, error) {
	return nil, nil
}
func (s *stubMasterDAO) CreateRef(_ context.Context, slug, name string) (map[string]any, error) {
	return map[string]any{"slug": slug, "name": name}, nil
}
func (s *stubMasterDAO) UpdateRef(_ context.Context, slug string, id int, name string) (map[string]any, error) {
	return map[string]any{"id": id, "name": name}, nil
}
func (s *stubMasterDAO) DeleteRef(context.Context, string, int) error { return nil }
func (s *stubMasterDAO) ListSellers(context.Context, string, string, int, int) (*repository.PageResult[repository.SellerDTO], error) {
	return nil, nil
}
func (s *stubMasterDAO) LookupSellers(context.Context) ([]repository.SellerDTO, error) {
	return nil, nil
}
func (s *stubMasterDAO) CreateSeller(_ context.Context, in repository.SellerDTO) (*repository.SellerDTO, error) {
	in.ID = 10
	return &in, nil
}
func (s *stubMasterDAO) UpdateSeller(_ context.Context, id int, in repository.SellerDTO) (*repository.SellerDTO, error) {
	in.ID = id
	return &in, nil
}
func (s *stubMasterDAO) DeleteSeller(context.Context, int) error { return nil }
func (s *stubMasterDAO) ListItems(context.Context, repository.ItemFilter) (*repository.PageResult[repository.ItemDTO], error) {
	return nil, nil
}
func (s *stubMasterDAO) LookupItems(context.Context) ([]repository.ItemDTO, error) {
	return nil, nil
}
func (s *stubMasterDAO) CreateItem(_ context.Context, in repository.ItemDTO) (*repository.ItemDTO, error) {
	in.ID = 99
	s.createdItem = &in
	return &in, nil
}
func (s *stubMasterDAO) UpdateItem(_ context.Context, id int64, in repository.ItemDTO) (*repository.ItemDTO, error) {
	in.ID = id
	return &in, nil
}
func (s *stubMasterDAO) DeleteItem(context.Context, int64) error { return nil }
func (s *stubMasterDAO) ListKurasi(context.Context, repository.KurasiFilter) (*repository.PageResult[repository.KurasiDTO], error) {
	return nil, nil
}
func (s *stubMasterDAO) CreateKurasi(_ context.Context, in repository.KurasiDTO) (*repository.KurasiDTO, error) {
	in.ID = 55
	return &in, nil
}
func (s *stubMasterDAO) UpdateKurasi(_ context.Context, id int64, in repository.KurasiDTO) (*repository.KurasiDTO, error) {
	in.ID = id
	return &in, nil
}
func (s *stubMasterDAO) DeleteKurasi(context.Context, int64) error { return nil }

type recordingPublisher struct {
	mu     sync.Mutex
	events []string
}

func (p *recordingPublisher) Publish(_ context.Context, ev publisher.EventEnvelope) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, ev.Event)
	return nil
}

func TestMasterService_CreateItemValidatesAndPublishes(t *testing.T) {
	dao := &stubMasterDAO{}
	pub := &recordingPublisher{}
	svc := NewMasterService(dao, pub, nil)

	_, err := svc.CreateItem(context.Background(), repository.ItemDTO{
		KodeItem:   "ITM-1",
		NamaItem:   "Test",
		IDSeller:   1,
		IDKategori: 1,
		IDPlatform: 1,
		IDRarity:   1,
		HargaDasar: -100,
	})
	if !errors.Is(err, repository.ErrBadInput) {
		t.Fatalf("expected ErrBadInput for negative harga_dasar, got %v", err)
	}

	got, err := svc.CreateItem(context.Background(), repository.ItemDTO{
		KodeItem:   " ITM-2 ",
		NamaItem:   " Akun MLBB ",
		IDSeller:   1,
		IDKategori: 1,
		IDPlatform: 1,
		IDRarity:   2,
		HargaDasar: 500000,
		Stok:       1,
	})
	if err != nil {
		t.Fatalf("CreateItem unexpected err: %v", err)
	}
	if got.KodeItem != "ITM-2" || got.Status != "Tersedia" {
		t.Fatalf("unexpected normalized item: %+v", got)
	}

	time.Sleep(50 * time.Millisecond)
	pub.mu.Lock()
	defer pub.mu.Unlock()
	if len(pub.events) != 1 || pub.events[0] != "item_updated" {
		t.Fatalf("expected item_updated event, got %v", pub.events)
	}
}

func TestMasterService_CreateSellerRatingBounds(t *testing.T) {
	svc := NewMasterService(&stubMasterDAO{}, nil, nil)
	_, err := svc.CreateSeller(context.Background(), repository.SellerDTO{
		NamaSeller: "Seller X",
		Rating:     5.5,
	})
	if !errors.Is(err, repository.ErrBadInput) {
		t.Fatalf("expected ErrBadInput for rating > 5, got %v", err)
	}
}
