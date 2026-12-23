// Command api is the entry point of alosaurus-backend-go.
//
// Wires config, database pool, repositories, services, event publisher
// and the HTTP server; runs the settlement ticker; and shuts down
// gracefully on SIGINT/SIGTERM.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"alosaurus-backend-go/internal/config"
	"alosaurus-backend-go/internal/database"
	"alosaurus-backend-go/internal/handler"
	"alosaurus-backend-go/internal/publisher"
	"alosaurus-backend-go/internal/repository"
	"alosaurus-backend-go/internal/service"
)

const tokenTTL = 24 * time.Hour

func main() {
	showHelp := flag.Bool("h", false, "print usage and exit")
	flag.Parse()
	if *showHelp {
		flag.PrintDefaults()
		return
	}

	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(1)
	}
	log.Info("config loaded", "http_port", cfg.HTTPPort, "ws_url", cfg.WSInternalURL)

	db, err := database.Open(cfg.DSN)
	if err != nil {
		log.Error("db open failed", "err", err)
		os.Exit(1)
	}
	defer db.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Support tables (riwayat_bid) that the schema dump may not carry.
	bidderRepo := repository.NewBidderRepo(db.DB)
	sessionRepo := repository.NewSessionRepo(db.DB)
	escrowRepo := repository.NewEscrowRepo(db.DB)
	masterDAO := repository.NewMasterRepo(db)
	portalDAO := repository.NewUserPortalRepo(db)
	modul56Repo := repository.NewModul56Repo(db.DB)
	pub := publisher.NewHTTPPublisher(cfg.WSInternalURL, cfg.InternalSecret, cfg.WebhookTimeoutMS, log)
	auth := service.NewAuthService(bidderRepo, cfg.InternalSecret, tokenTTL, log)
	auction := service.NewAuctionService(db, bidderRepo, sessionRepo, escrowRepo, pub, cfg, log)
	masterSvc := service.NewMasterService(masterDAO, pub, log)
	portalSvc := service.NewUserPortalService(portalDAO, pub, log)

	if err := portalSvc.EnsureSchema(ctx); err != nil {
		log.Error("portal schema ensure failed", "err", err)
		os.Exit(1)
	}
	if err := auction.EnsureSchema(ctx); err != nil {
		log.Error("schema ensure failed", "err", err)
		os.Exit(1)
	}
	if err := modul56Repo.EnsureSchema(ctx); err != nil {
		log.Error("modul56 schema ensure failed", "err", err)
		os.Exit(1)
	}

	h := handler.NewHandler(auction, sessionRepo, bidderRepo, auth).
		WithModul12(masterSvc).
		WithUserPortal(portalSvc).
		WithModul56(modul56Repo, pub)
	root := handler.Apply(h.Mux(),
		handler.Logging(log),
		handler.Recovery(log),
		handler.CORS(), // permissive default; pass origins in prod
	)

	addr := fmt.Sprintf(":%d", cfg.HTTPPort)
	srv := &http.Server{
		Addr:              addr,
		Handler:           root,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Settlement ticker: sweeps expired Aktif sessions into
	// transaksi_escrow rows. Stops when ctx is cancelled at shutdown.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		runSettleTicker(ctx, auction, time.Duration(cfg.SettleIntervalSecs)*time.Second, log)
	}()

	go func() {
		log.Info("http listening", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("http server error", "err", err)
			os.Exit(1)
		}
	}()

	// Graceful shutdown on SIGINT/SIGTERM.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Info("shutdown signal received")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("http shutdown error", "err", err)
	}
	cancel() // stops the settlement ticker
	wg.Wait()
	log.Info("bye")
}

// runSettleTicker settles expired sessions every tick until ctx ends.
func runSettleTicker(ctx context.Context, a *service.AuctionService, every time.Duration, log *slog.Logger) {
	if every <= 0 {
		log.Warn("settle ticker disabled due to non-positive interval", "every", every)
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n, err := a.SettleDue(ctx)
			if err != nil {
				log.Error("settle sweep failed", "err", err)
			} else if n > 0 {
				log.Info("settle sweep complete", "settled", n)
			}
		}
	}
}
