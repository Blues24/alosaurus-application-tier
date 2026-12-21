package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"alosaurus-backend-go/internal/publisher"
	"alosaurus-backend-go/internal/repository"
)

type apiEnvelope struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

func writeEnvelope(w http.ResponseWriter, status int, ok bool, msg string, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(apiEnvelope{
		Success: ok,
		Message: msg,
		Data:    data,
	})
}

func handleRepoErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		writeEnvelope(w, http.StatusNotFound, false, err.Error(), nil)
	case errors.Is(err, repository.ErrBadInput):
		writeEnvelope(w, http.StatusBadRequest, false, err.Error(), nil)
	default:
		writeEnvelope(w, http.StatusInternalServerError, false, err.Error(), nil)
	}
}

func (h *Handler) notifyWS(event string, data any) {
	if h.pub == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = h.pub.Publish(ctx, publisher.EventEnvelope{
			Version: 1,
			Event:   event,
			Source:  "alosaurus-backend-go",
			Data:    data,
		})
	}()
}

func queryInt(r *http.Request, key string, def int) int {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func queryIntPtr(r *http.Request, key string) *int {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return nil
	}
	return &n
}

func pathIntID(r *http.Request) (int, error) {
	return strconv.Atoi(r.PathValue("id"))
}

func pathID64(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func decodeMap(r *http.Request) (map[string]any, error) {
	var m map[string]any
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

// --- Referensi CRUD (/kategori, /platform, /rarity, /jalur) ---

func (h *Handler) listRef(slug string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := h.master.ListRef(r.Context(), slug)
		if err != nil {
			handleRepoErr(w, err)
			return
		}
		writeEnvelope(w, http.StatusOK, true, "OK", rows)
	}
}

func (h *Handler) createRef(slug string) http.HandlerFunc {
	spec, _ := repository.RefSpecOf(slug)
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := decodeMap(r)
		if err != nil {
			writeEnvelope(w, http.StatusBadRequest, false, "invalid json", nil)
			return
		}
		name, _ := body[spec.NameJSONKey].(string)
		row, err := h.master.CreateRef(r.Context(), slug, name)
		if err != nil {
			handleRepoErr(w, err)
			return
		}
		h.notifyWS("referensi_updated", map[string]any{"type": slug, "action": "create", "data": row})
		writeEnvelope(w, http.StatusCreated, true, spec.Label+" berhasil ditambahkan", row)
	}
}

func (h *Handler) updateRef(slug string) http.HandlerFunc {
	spec, _ := repository.RefSpecOf(slug)
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathIntID(r)
		if err != nil || id <= 0 {
			writeEnvelope(w, http.StatusBadRequest, false, "invalid id", nil)
			return
		}
		body, err := decodeMap(r)
		if err != nil {
			writeEnvelope(w, http.StatusBadRequest, false, "invalid json", nil)
			return
		}
		name, _ := body[spec.NameJSONKey].(string)
		row, err := h.master.UpdateRef(r.Context(), slug, id, name)
		if err != nil {
			handleRepoErr(w, err)
			return
		}
		h.notifyWS("referensi_updated", map[string]any{"type": slug, "action": "update", "data": row})
		writeEnvelope(w, http.StatusOK, true, spec.Label+" berhasil diperbarui", row)
	}
}

func (h *Handler) deleteRef(slug string) http.HandlerFunc {
	spec, _ := repository.RefSpecOf(slug)
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathIntID(r)
		if err != nil || id <= 0 {
			writeEnvelope(w, http.StatusBadRequest, false, "invalid id", nil)
			return
		}
		if err := h.master.DeleteRef(r.Context(), slug, id); err != nil {
			handleRepoErr(w, err)
			return
		}
		h.notifyWS("referensi_updated", map[string]any{"type": slug, "action": "delete", "id": id})
		writeEnvelope(w, http.StatusOK, true, spec.Label+" berhasil dihapus", nil)
	}
}

// --- Seller CRUD (/seller) ---

func (h *Handler) listSeller(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("all") == "true" {
		rows, err := h.master.LookupSellers(r.Context())
		if err != nil {
			handleRepoErr(w, err)
			return
		}
		writeEnvelope(w, http.StatusOK, true, "OK", rows)
		return
	}
	res, err := h.master.ListSellers(
		r.Context(),
		r.URL.Query().Get("search"),
		r.URL.Query().Get("status_verifikasi"),
		queryInt(r, "page", 1),
		queryInt(r, "limit", 20),
	)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", res)
}

func (h *Handler) createSeller(w http.ResponseWriter, r *http.Request) {
	var in repository.SellerDTO
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid json", nil)
		return
	}
	row, err := h.master.CreateSeller(r.Context(), in)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	h.notifyWS("seller_updated", map[string]any{"action": "create", "data": row})
	writeEnvelope(w, http.StatusCreated, true, "Seller berhasil ditambahkan", row)
}

func (h *Handler) updateSeller(w http.ResponseWriter, r *http.Request) {
	id, err := pathIntID(r)
	if err != nil || id <= 0 {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid id", nil)
		return
	}
	var in repository.SellerDTO
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid json", nil)
		return
	}
	row, err := h.master.UpdateSeller(r.Context(), id, in)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	h.notifyWS("seller_updated", map[string]any{"action": "update", "data": row})
	writeEnvelope(w, http.StatusOK, true, "Seller berhasil diperbarui", row)
}

func (h *Handler) deleteSeller(w http.ResponseWriter, r *http.Request) {
	id, err := pathIntID(r)
	if err != nil || id <= 0 {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid id", nil)
		return
	}
	if err := h.master.DeleteSeller(r.Context(), id); err != nil {
		handleRepoErr(w, err)
		return
	}
	h.notifyWS("seller_updated", map[string]any{"action": "delete", "id_seller": id})
	writeEnvelope(w, http.StatusOK, true, "Seller berhasil dihapus", nil)
}

// --- Item CRUD (/item) ---

func (h *Handler) listItem(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("all") == "true" {
		rows, err := h.master.LookupItems(r.Context())
		if err != nil {
			handleRepoErr(w, err)
			return
		}
		writeEnvelope(w, http.StatusOK, true, "OK", rows)
		return
	}
	res, err := h.master.ListItems(r.Context(), repository.ItemFilter{
		Search:     r.URL.Query().Get("search"),
		IDKategori: queryIntPtr(r, "id_kategori"),
		IDPlatform: queryIntPtr(r, "id_platform"),
		IDRarity:   queryIntPtr(r, "id_rarity"),
		Status:     r.URL.Query().Get("status"),
		Page:       queryInt(r, "page", 1),
		Limit:      queryInt(r, "limit", 20),
	})
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", res)
}

func (h *Handler) createItem(w http.ResponseWriter, r *http.Request) {
	var in repository.ItemDTO
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid json", nil)
		return
	}
	row, err := h.master.CreateItem(r.Context(), in)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	h.notifyWS("item_updated", map[string]any{"action": "create", "data": row})
	writeEnvelope(w, http.StatusCreated, true, "Item berhasil ditambahkan", row)
}

func (h *Handler) updateItem(w http.ResponseWriter, r *http.Request) {
	id, err := pathID64(r)
	if err != nil || id <= 0 {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid id", nil)
		return
	}
	var in repository.ItemDTO
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid json", nil)
		return
	}
	row, err := h.master.UpdateItem(r.Context(), id, in)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	h.notifyWS("item_updated", map[string]any{"action": "update", "data": row})
	writeEnvelope(w, http.StatusOK, true, "Item berhasil diperbarui", row)
}

func (h *Handler) deleteItem(w http.ResponseWriter, r *http.Request) {
	id, err := pathID64(r)
	if err != nil || id <= 0 {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid id", nil)
		return
	}
	if err := h.master.DeleteItem(r.Context(), id); err != nil {
		handleRepoErr(w, err)
		return
	}
	h.notifyWS("item_updated", map[string]any{"action": "delete", "id_item": id})
	writeEnvelope(w, http.StatusOK, true, "Item berhasil dihapus", nil)
}

// --- Kurasi Lot CRUD (/kurasi) ---

func (h *Handler) listKurasi(w http.ResponseWriter, r *http.Request) {
	res, err := h.master.ListKurasi(r.Context(), repository.KurasiFilter{
		Search:       r.URL.Query().Get("search"),
		IDJalur:      queryIntPtr(r, "id_jalur_penjualan"),
		StatusKurasi: r.URL.Query().Get("status_kurasi"),
		StatusLot:    r.URL.Query().Get("status_lot"),
		Page:         queryInt(r, "page", 1),
		Limit:        queryInt(r, "limit", 20),
	})
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	writeEnvelope(w, http.StatusOK, true, "OK", res)
}

func (h *Handler) createKurasi(w http.ResponseWriter, r *http.Request) {
	var in repository.KurasiDTO
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid json", nil)
		return
	}
	row, err := h.master.CreateKurasi(r.Context(), in)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	h.notifyWS("lot_status_changed", map[string]any{"action": "create", "data": row})
	writeEnvelope(w, http.StatusCreated, true, "Kurasi lot berhasil ditambahkan", row)
}

func (h *Handler) updateKurasi(w http.ResponseWriter, r *http.Request) {
	id, err := pathID64(r)
	if err != nil || id <= 0 {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid id", nil)
		return
	}
	var in repository.KurasiDTO
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid json", nil)
		return
	}
	row, err := h.master.UpdateKurasi(r.Context(), id, in)
	if err != nil {
		handleRepoErr(w, err)
		return
	}
	h.notifyWS("lot_status_changed", map[string]any{"action": "update", "data": row})
	writeEnvelope(w, http.StatusOK, true, "Kurasi lot berhasil diperbarui", row)
}

func (h *Handler) deleteKurasi(w http.ResponseWriter, r *http.Request) {
	id, err := pathID64(r)
	if err != nil || id <= 0 {
		writeEnvelope(w, http.StatusBadRequest, false, "invalid id", nil)
		return
	}
	if err := h.master.DeleteKurasi(r.Context(), id); err != nil {
		handleRepoErr(w, err)
		return
	}
	h.notifyWS("lot_status_changed", map[string]any{"action": "delete", "id_kurasi_lot": id})
	writeEnvelope(w, http.StatusOK, true, "Kurasi lot berhasil dihapus", nil)
}

func (h *Handler) registerModul12Routes(mux *http.ServeMux) {
	if h.master == nil {
		return
	}
	for _, slug := range []string{"kategori", "platform", "rarity", "jalur"} {
		mux.HandleFunc("GET /"+slug, h.listRef(slug))
		mux.HandleFunc("POST /"+slug, h.createRef(slug))
		mux.HandleFunc("PUT /"+slug+"/{id}", h.updateRef(slug))
		mux.HandleFunc("DELETE /"+slug+"/{id}", h.deleteRef(slug))
	}
	mux.HandleFunc("GET /seller", h.listSeller)
	mux.HandleFunc("POST /seller", h.createSeller)
	mux.HandleFunc("PUT /seller/{id}", h.updateSeller)
	mux.HandleFunc("DELETE /seller/{id}", h.deleteSeller)

	mux.HandleFunc("GET /item", h.listItem)
	mux.HandleFunc("POST /item", h.createItem)
	mux.HandleFunc("PUT /item/{id}", h.updateItem)
	mux.HandleFunc("DELETE /item/{id}", h.deleteItem)

	mux.HandleFunc("GET /kurasi", h.listKurasi)
	mux.HandleFunc("POST /kurasi", h.createKurasi)
	mux.HandleFunc("PUT /kurasi/{id}", h.updateKurasi)
	mux.HandleFunc("DELETE /kurasi/{id}", h.deleteKurasi)
}
