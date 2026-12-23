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

// UserPortalDAO defines the Data Access Object contract for User / Bidder Portal actions.
// Implemented by *repository.UserPortalRepo.
type UserPortalDAO interface {
	EnsureSchema(ctx context.Context) error
	ListBidders(ctx context.Context) ([]repository.PortalBidderDTO, error)
	GetBidderByID(ctx context.Context, id int) (*repository.PortalBidderDTO, error)
	FindCatalog(ctx context.Context, search, jalur string, page, limit int) (*repository.PageResult[repository.UserLotDTO], error)
	GetBidHistory(ctx context.Context, lotID int64) ([]repository.BidEntryDTO, error)
	GetMutasiByBidder(ctx context.Context, bidderID int) ([]repository.EscrowMutationDTO, error)
	GetTransaksiByBidder(ctx context.Context, bidderID int) ([]repository.UserTransactionDTO, error)
	TopUp(ctx context.Context, bidderID int, nominal int64, metode string) (*repository.PortalBidderDTO, error)
	PlaceBid(ctx context.Context, lotID int64, bidderID int, nominal int64) (*repository.BidActionResult, error)
	BuyFlashSale(ctx context.Context, lotID int64, bidderID int, qty int) (*repository.FlashSaleResult, error)
}

// UserPortalService coordinates bidder wallet top-ups, live bids, and flash-sale claims.
type UserPortalService struct {
	dao UserPortalDAO
	pub publisher.EventPublisher
	log *slog.Logger
}

func NewUserPortalService(dao UserPortalDAO, pub publisher.EventPublisher, log *slog.Logger) *UserPortalService {
	if pub == nil {
		pub = publisher.NoopPublisher{}
	}
	if log == nil {
		log = slog.Default()
	}
	return &UserPortalService{dao: dao, pub: pub, log: log}
}

func (s *UserPortalService) EnsureSchema(ctx context.Context) error {
	return s.dao.EnsureSchema(ctx)
}

func (s *UserPortalService) publishAsync(event string, data any) {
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

func (s *UserPortalService) ListBidders(ctx context.Context) ([]repository.PortalBidderDTO, error) {
	return s.dao.ListBidders(ctx)
}

func (s *UserPortalService) GetBidderByID(ctx context.Context, id int) (*repository.PortalBidderDTO, error) {
	return s.dao.GetBidderByID(ctx, id)
}

func (s *UserPortalService) FindCatalog(ctx context.Context, search, jalur string, page, limit int) (*repository.PageResult[repository.UserLotDTO], error) {
	return s.dao.FindCatalog(ctx, search, jalur, page, limit)
}

func (s *UserPortalService) GetBidHistory(ctx context.Context, lotID int64) ([]repository.BidEntryDTO, error) {
	return s.dao.GetBidHistory(ctx, lotID)
}

func (s *UserPortalService) GetMutasiByBidder(ctx context.Context, bidderID int) ([]repository.EscrowMutationDTO, error) {
	return s.dao.GetMutasiByBidder(ctx, bidderID)
}

func (s *UserPortalService) GetTransaksiByBidder(ctx context.Context, bidderID int) ([]repository.UserTransactionDTO, error) {
	return s.dao.GetTransaksiByBidder(ctx, bidderID)
}

func (s *UserPortalService) TopUp(ctx context.Context, bidderID int, nominal int64, metode string) (*repository.PortalBidderDTO, error) {
	if bidderID <= 0 || nominal <= 0 {
		return nil, fmt.Errorf("%w: id_bidder dan nominal harus positif", repository.ErrBadInput)
	}
	metode = strings.TrimSpace(metode)
	if metode == "" {
		metode = "QRIS"
	}
	res, err := s.dao.TopUp(ctx, bidderID, nominal, metode)
	if err != nil {
		return nil, err
	}
	s.publishAsync("SALDO_UPDATE", map[string]any{
		"id_bidder":      bidderID,
		"saldo_tersedia": res.SaldoTersedia,
	})
	return res, nil
}

func (s *UserPortalService) PlaceBid(ctx context.Context, lotID int64, bidderID int, nominal int64) (*repository.BidActionResult, error) {
	if lotID <= 0 || bidderID <= 0 || nominal <= 0 {
		return nil, fmt.Errorf("%w: parameter bid tidak lengkap", repository.ErrBadInput)
	}
	res, err := s.dao.PlaceBid(ctx, lotID, bidderID, nominal)
	if err != nil {
		return nil, err
	}
	s.publishAsync("BID_MASUK", map[string]any{
		"id_lot":    lotID,
		"bidder":    res.PemenangSementara,
		"nominal":   res.HargaSaatIni,
		"nama_item": res.NamaItem,
	})
	return res, nil
}

func (s *UserPortalService) BuyFlashSale(ctx context.Context, lotID int64, bidderID int, qty int) (*repository.FlashSaleResult, error) {
	if qty <= 0 {
		qty = 1
	}
	if lotID <= 0 || bidderID <= 0 {
		return nil, fmt.Errorf("%w: parameter pembelian flash sale tidak valid", repository.ErrBadInput)
	}
	res, err := s.dao.BuyFlashSale(ctx, lotID, bidderID, qty)
	if err != nil {
		return nil, err
	}
	s.publishAsync("STOK_UPDATE", map[string]any{
		"id_lot":       lotID,
		"nama_item":    res.NamaItem,
		"stok_tersisa": res.StokTersisa,
	})
	return res, nil
}
