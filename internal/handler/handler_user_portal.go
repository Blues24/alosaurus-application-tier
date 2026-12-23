package handler

import (
	"encoding/json"
	"net/http"
)

func (h *Handler) registerUserPortalRoutes(mux *http.ServeMux) {
	if h.portalSvc == nil {
		return
	}
	mux.HandleFunc("GET /user/bidders", h.listUserBidders)
	mux.HandleFunc("GET /user/profile/{id}", h.getUserProfile)
	mux.HandleFunc("GET /user/catalog", h.listUserCatalog)
	mux.HandleFunc("GET /user/bids/{id}", h.listUserBids)
	mux.HandleFunc("GET /user/mutasi/{id}", h.listUserMutasi)
	mux.HandleFunc("GET /user/transaksi/{id}", h.listUserTransaksi)
	mux.HandleFunc("POST /user/topup", h.postUserTopUp)
	mux.HandleFunc("POST /user/bid", h.postUserBid)
	mux.HandleFunc("POST /user/flashsale", h.postUserFlashSale)
}

func (h *Handler) listUserBidders(w http.ResponseWriter, r *http.Request) {
	rows, err := h.portalSvc.ListBidders(r.Context())
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", rows)
}

func (h *Handler) getUserProfile(w http.ResponseWriter, r *http.Request) {
	id, err := pathIntID(r)
	if err != nil || id <= 0 {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid bidder id", nil)
		return
	}
	row, err := h.portalSvc.GetBidderByID(r.Context(), id)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", row)
}

func (h *Handler) listUserCatalog(w http.ResponseWriter, r *http.Request) {
	res, err := h.portalSvc.FindCatalog(
		r.Context(),
		r.URL.Query().Get("search"),
		r.URL.Query().Get("jalur"),
		queryInt(r, "page", 1),
		queryInt(r, "limit", 20),
	)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", res)
}

func (h *Handler) listUserBids(w http.ResponseWriter, r *http.Request) {
	lotID, err := pathID64(r)
	if err != nil || lotID <= 0 {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid lot id", nil)
		return
	}
	rows, err := h.portalSvc.GetBidHistory(r.Context(), lotID)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", rows)
}

func (h *Handler) listUserMutasi(w http.ResponseWriter, r *http.Request) {
	bidderID, err := pathIntID(r)
	if err != nil || bidderID <= 0 {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid bidder id", nil)
		return
	}
	rows, err := h.portalSvc.GetMutasiByBidder(r.Context(), bidderID)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", rows)
}

func (h *Handler) listUserTransaksi(w http.ResponseWriter, r *http.Request) {
	bidderID, err := pathIntID(r)
	if err != nil || bidderID <= 0 {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid bidder id", nil)
		return
	}
	rows, err := h.portalSvc.GetTransaksiByBidder(r.Context(), bidderID)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", rows)
}

func (h *Handler) postUserTopUp(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDBidder int    `json:"id_bidder"`
		Nominal  int64  `json:"nominal"`
		Metode   string `json:"metode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid json", nil)
		return
	}
	res, err := h.portalSvc.TopUp(r.Context(), body.IDBidder, body.Nominal, body.Metode)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "Top-up saldo berhasil", res)
}

func (h *Handler) postUserBid(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDKurasiLot int64 `json:"id_kurasi_lot"`
		IDBidder    int   `json:"id_bidder"`
		NominalBid  int64 `json:"nominal_bid"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid json", nil)
		return
	}
	res, err := h.portalSvc.PlaceBid(r.Context(), body.IDKurasiLot, body.IDBidder, body.NominalBid)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "Penawaran berhasil masuk!", res)
}

func (h *Handler) postUserFlashSale(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDKurasiLot int64 `json:"id_kurasi_lot"`
		IDBidder    int   `json:"id_bidder"`
		Qty         int   `json:"qty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid json", nil)
		return
	}
	res, err := h.portalSvc.BuyFlashSale(r.Context(), body.IDKurasiLot, body.IDBidder, body.Qty)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "Pembelian Flash Sale berhasil!", res)
}
