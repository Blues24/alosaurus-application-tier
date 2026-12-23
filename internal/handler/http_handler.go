package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"alosaurus-backend-go/internal/publisher"
	"alosaurus-backend-go/internal/repository"
	"alosaurus-backend-go/internal/service"
)

// Handler exposes the REST surface consumed by the Java desktop client.
type Handler struct {
	auction     *service.AuctionService
	sess        *repository.SessionRepo
	bids        *repository.BidderRepo
	auth        *service.AuthService
	masterSvc   *service.MasterService
	portalSvc   *service.UserPortalService
	modul56Repo *repository.Modul56Repo
	pub         publisher.EventPublisher
}

func NewHandler(auction *service.AuctionService, s *repository.SessionRepo,
	b *repository.BidderRepo, auth *service.AuthService) *Handler {
	return &Handler{auction: auction, sess: s, bids: b, auth: auth}
}

// WithModul12 wires the Modul 1 & Modul 2 Service layer alongside /api/v1.
func (h *Handler) WithModul12(svc *service.MasterService) *Handler {
	h.masterSvc = svc
	return h
}

// WithUserPortal wires the desktop User / Bidder Portal Service (/user/*).
func (h *Handler) WithUserPortal(svc *service.UserPortalService) *Handler {
	h.portalSvc = svc
	return h
}

// WithModul56 wires Modul 5 & Modul 6 REST endpoints and realtime publisher.
func (h *Handler) WithModul56(repo *repository.Modul56Repo, pub publisher.EventPublisher) *Handler {
	h.modul56Repo = repo
	h.pub = pub
	return h
}

// Mux wires every route. Go 1.22 routing: literal segments and one
// {id} pattern; the * prefix would mean regex, so we avoid it.
func (h *Handler) Mux() *http.ServeMux {
	mux := http.NewServeMux()

	// Health (no auth).
	mux.HandleFunc("GET /health", h.health)

	// Auth (no auth).
	mux.HandleFunc("POST /api/v1/auth/login", h.login)

	// Bidder session (auth).
	mux.HandleFunc("GET /api/v1/bidder/me", h.me)

	// Auctions (auth; reads are open to any logged-in bidder).
	mux.HandleFunc("GET /api/v1/auctions", h.listAuctions)
	mux.HandleFunc("GET /api/v1/auctions/{id}", h.getAuction)
	mux.HandleFunc("POST /api/v1/auctions/{id}/bids", h.placeBid)
	mux.HandleFunc("GET /api/v1/auctions/{id}/bids", h.auctionBids)

	// Escrow (auth; operator surface on the desktop client).
	mux.HandleFunc("POST /api/v1/auctions/{id}/settle", h.settle)
	mux.HandleFunc("GET /api/v1/escrow/{id}", h.getTransaksi)

	// Modul 1 & 2 (Referensi, Seller, Item, Kurasi Lot), User Portal, & Modul 5-6.
	h.registerModul12Routes(mux)
	h.registerUserPortalRoutes(mux)
	h.registerModul56Routes(mux)
	return mux
}

// --- helpers -----------------------------------------------------------

type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func writeError(w http.ResponseWriter, code int, err error) {
	// Map service errors to stable machine codes the Java client can switch on.
	msg := err.Error()
	switch {
	case errors.Is(err, service.ErrBidTooLow):
		code, msg = http.StatusUnprocessableEntity, "bid below minimum: "+err.Error()
	case errors.Is(err, service.ErrSessionNotActive):
		code, msg = http.StatusConflict, "session not active: "+err.Error()
	case errors.Is(err, service.ErrInsufficientFunds):
		code, msg = http.StatusPaymentRequired, "insufficient balance: "+err.Error()
	case errors.Is(err, service.ErrSellerOwnLot):
		code, msg = http.StatusForbidden, "seller cannot bid on own lot"
	case errors.Is(err, service.ErrAccountRestricted):
		code, msg = http.StatusForbidden, "bidder account restricted"
	case errors.Is(err, service.ErrInvalidToken), errors.Is(err, service.ErrIdentityMismatch):
		code, msg = http.StatusUnauthorized, err.Error()
	case errors.Is(err, repository.ErrNotFound):
		code = http.StatusNotFound
	}
	if code >= 500 {
		msg = "internal error"
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(apiError{Code: code, Message: msg})
}

const maxRequestBodyBytes = 1 << 20

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, errors.New("request body too large"))
			return false
		}
		writeError(w, http.StatusBadRequest, errors.New("invalid JSON body"))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// authed extracts the bearer token and returns the bidder id.
func (h *Handler) authed(w http.ResponseWriter, r *http.Request) (int, bool) {
	tok := bearerToken(r.Header.Get("Authorization"))
	if tok == "" {
		writeError(w, http.StatusUnauthorized, service.ErrInvalidToken)
		return 0, false
	}
	id, err := h.auth.ParseToken(tok)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err)
		return 0, false
	}
	return id, true
}

func bearerToken(h string) string {
	const p = "Bearer "
	if len(h) > len(p) && h[:len(p)] == p {
		return h[len(p):]
	}
	return ""
}

// --- endpoints ----------------------------------------------------------

func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// requireOperator authenticates the request and verifies the caller holds
// an operator or admin role in the database.
func (h *Handler) requireOperator(w http.ResponseWriter, r *http.Request) (int, bool) {
	id, ok := h.authed(w, r)
	if !ok {
		return 0, false
	}
	b, err := h.bids.Get(r.Context(), id)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, service.ErrInvalidToken)
		return 0, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return 0, false
	}
	if b.Role != "operator" && b.Role != "admin" {
		writeError(w, http.StatusForbidden, errors.New("operator or admin role required"))
		return 0, false
	}
	return id, true
}

// POST /api/v1/auth/login
type loginReq struct {
	BidderID int    `json:"bidderId"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var req loginReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.BidderID <= 0 || req.Email == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, errors.New("bidderId, email, and password required"))
		return
	}
	res, err := h.auth.Login(r.Context(), req.BidderID, req.Email, req.Password)
	if err != nil {
		if errors.Is(err, service.ErrIdentityMismatch) {
			writeError(w, http.StatusUnauthorized, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// GET /api/v1/bidder/me
func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	id, ok := h.authed(w, r)
	if !ok {
		return
	}
	b, err := h.bids.Get(r.Context(), id)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

// GET /api/v1/auctions
func (h *Handler) listAuctions(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authed(w, r); !ok {
		return
	}
	list, err := h.sess.ActiveSessions(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// GET /api/v1/auctions/{id}
func (h *Handler) getAuction(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authed(w, r); !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	d, err := h.sess.GetSesi(r.Context(), id)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// POST /api/v1/auctions/{id}/bids
type bidReq struct {
	Amount int64 `json:"amount"`
}

func (h *Handler) placeBid(w http.ResponseWriter, r *http.Request) {
	bidderID, ok := h.authed(w, r)
	if !ok {
		return
	}
	sesiID, ok := pathID(w, r)
	if !ok {
		return
	}
	var req bidReq
	if !decodeJSON(w, r, &req) {
		return
	}
	res, err := h.auction.PlaceBid(r.Context(), sesiID, bidderID, req.Amount)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

// GET /api/v1/auctions/{id}/bids
func (h *Handler) auctionBids(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authed(w, r); !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	exists, err := h.sess.Exists(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, repository.ErrNotFound)
		return
	}
	bids, err := h.sess.BidsOfSesi(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, bids)
}

// POST /api/v1/auctions/{id}/settle
func (h *Handler) settle(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireOperator(w, r); !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	res, err := h.auction.SettleSession(r.Context(), id)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if errors.Is(err, service.ErrSessionFinalised) {
		writeError(w, http.StatusConflict, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// GET /api/v1/escrow/{id}
func (h *Handler) getTransaksi(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireOperator(w, r); !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	t, err := h.auction.TransaksiByID(r.Context(), id)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func pathID(w http.ResponseWriter, r *http.Request) (int, bool) {
	v, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || v <= 0 {
		writeError(w, http.StatusBadRequest, errors.New("invalid id"))
		return 0, false
	}
	return v, true
}
