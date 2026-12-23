package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"alosaurus-backend-go/internal/publisher"
	"alosaurus-backend-go/internal/repository"
)

func (h *Handler) registerModul56Routes(mux *http.ServeMux) {
	if h.modul56Repo == nil {
		return
	}
	// Modul 5: Aktivitas Live & Escrow
	mux.HandleFunc("GET /riwayat-bid", h.listRiwayatBid)
	mux.HandleFunc("POST /riwayat-bid", h.createRiwayatBid)
	mux.HandleFunc("GET /klaim-flash-sale", h.listKlaimFlashSale)
	mux.HandleFunc("POST /klaim-flash-sale", h.createKlaimFlashSale)
	mux.HandleFunc("GET /notifikasi-live", h.listNotifikasiLive)
	mux.HandleFunc("POST /notifikasi-live", h.createNotifikasiLive)
	mux.HandleFunc("GET /mutasi-escrow", h.listMutasiEscrow)
	mux.HandleFunc("POST /mutasi-escrow", h.createMutasiEscrow)

	// Modul 6: Pengaturan Sistem & Log Report (full CRUD: Create, Read, Update, Delete)
	mux.HandleFunc("GET /pengaturan-sistem", h.listPengaturanSistem)
	mux.HandleFunc("PUT /pengaturan-sistem/{id}", h.updatePengaturanSistem)
	mux.HandleFunc("GET /log-report", h.listLogReport)
	mux.HandleFunc("POST /log-report", h.createLogReport)
	mux.HandleFunc("DELETE /log-report/{id}", h.deleteLogReport)
}

func (h *Handler) publishModul56Event(event string, data any) {
	if h.pub == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = h.pub.Publish(ctx, publisher.EventEnvelope{
			Version: 1,
			Event:   event,
			Source:  "alosaurus-backend-go",
			Data:    data,
		})
	}()
}

// === Modul 5 ===

func (h *Handler) listRiwayatBid(w http.ResponseWriter, r *http.Request) {
	rows, err := h.modul56Repo.ListRiwayatBid(r.Context(), queryInt(r, "limit", 100))
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", rows)
}

func (h *Handler) createRiwayatBid(w http.ResponseWriter, r *http.Request) {
	var in repository.RiwayatBidRow
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid JSON body", nil)
		return
	}
	created, err := h.modul56Repo.CreateRiwayatBid(r.Context(), in)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	h.publishModul56Event("bid_baru", created)
	writeEnvelope(w, http.StatusCreated, true, "Bid berhasil disimpan", created)
}

func (h *Handler) listKlaimFlashSale(w http.ResponseWriter, r *http.Request) {
	rows, err := h.modul56Repo.ListKlaimFlashSale(r.Context(), queryInt(r, "limit", 100))
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", rows)
}

func (h *Handler) createKlaimFlashSale(w http.ResponseWriter, r *http.Request) {
	var in repository.KlaimFlashSaleRow
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid JSON body", nil)
		return
	}
	created, err := h.modul56Repo.CreateKlaimFlashSale(r.Context(), in)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	h.publishModul56Event("klaim_flash_sale", created)
	writeEnvelope(w, http.StatusCreated, true, "Klaim flash sale berhasil disimpan", created)
}

func (h *Handler) listNotifikasiLive(w http.ResponseWriter, r *http.Request) {
	rows, err := h.modul56Repo.ListNotifikasiLive(r.Context(), queryInt(r, "limit", 100))
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", rows)
}

func (h *Handler) createNotifikasiLive(w http.ResponseWriter, r *http.Request) {
	var in repository.NotifikasiLiveRow
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid JSON body", nil)
		return
	}
	created, err := h.modul56Repo.CreateNotifikasiLive(r.Context(), in)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	h.publishModul56Event("notifikasi_live", created)
	writeEnvelope(w, http.StatusCreated, true, "Notifikasi live berhasil disimpan", created)
}

func (h *Handler) listMutasiEscrow(w http.ResponseWriter, r *http.Request) {
	rows, err := h.modul56Repo.ListMutasiEscrow(r.Context(), queryInt(r, "limit", 100))
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", rows)
}

func (h *Handler) createMutasiEscrow(w http.ResponseWriter, r *http.Request) {
	var in repository.MutasiEscrowRow
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid JSON body", nil)
		return
	}
	created, err := h.modul56Repo.CreateMutasiEscrow(r.Context(), in)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusCreated, true, "Mutasi escrow berhasil disimpan", created)
}

// === Modul 6 ===

func (h *Handler) listPengaturanSistem(w http.ResponseWriter, r *http.Request) {
	rows, err := h.modul56Repo.ListPengaturanSistem(r.Context())
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", rows)
}

func (h *Handler) updatePengaturanSistem(w http.ResponseWriter, r *http.Request) {
	id, err := pathIntID(r)
	if err != nil || id <= 0 {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid pengaturan id", nil)
		return
	}
	var in struct {
		Nilai string `json:"nilai"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid JSON body", nil)
		return
	}
	updated, err := h.modul56Repo.UpdatePengaturanSistem(r.Context(), id, in.Nilai)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "Pengaturan berhasil diperbarui", updated)
}

func (h *Handler) listLogReport(w http.ResponseWriter, r *http.Request) {
	rows, err := h.modul56Repo.ListLogReport(r.Context(), queryInt(r, "limit", 100))
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", rows)
}

func (h *Handler) createLogReport(w http.ResponseWriter, r *http.Request) {
	var in repository.LogReportRow
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid JSON body", nil)
		return
	}
	created, err := h.modul56Repo.CreateLogReport(r.Context(), in)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusCreated, true, "Log report berhasil disimpan", created)
}

func (h *Handler) deleteLogReport(w http.ResponseWriter, r *http.Request) {
	id, err := pathIntID(r)
	if err != nil || id <= 0 {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid log report id", nil)
		return
	}
	if err := h.modul56Repo.DeleteLogReport(r.Context(), id); err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "Log report berhasil dihapus", map[string]int{"id_log_report": id})
}
