//go:build ignore

// End-to-end smoke test for alosaurus-backend-go against a real MariaDB
// with the 500K alosaurus-database dump loaded.
//
// Prereqs:
//   - MariaDB reachable at DB_DSN (default alosaurus:secret@127.0.0.1:3306)
//   - the app running: `go run ./cmd/api` with .env (ANTI_SNIPE_SECONDS=30)
//
// The script seeds its own rows with ids ABOVE the dump's ranges
// (bidder > 500k, lot > 50k) so it never collides with the dump data,
// then drives the real HTTP API: login -> bid -> outbid -> anti-snipe
// -> settle, verifying the ledger at every step. Self-cleans on exit.
//
//   go run ./scripts/smoke.go
package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
)

const apiBase = "http://127.0.0.1:8081"

const (
	smokeSesi     = 500004 // all > dump ranges; ids must stay distinct per table role
	smokeItem     = 500002
	smokeLot      = 500003
	smokeSeller   = 500001 // item owner; must NOT equal any smoke bidder
	bidderA       = 500005
	bidderB       = 500006
	smokeOperator = 500007
	smokePassword = "smoke-password"
)

// httpResult is the two fields we assert on from a REST call.
type httpResult struct {
	Code int
	Body string
}

func main() {
	dsn := os.Getenv("DB_DSN")
	if dsn == "" {
		dsn = "alosaurus:secret@tcp(127.0.0.1:3306)/alosaurus?parseTime=true"
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer db.Close()

	seed(db)
	defer cleanup(db)

	step("GET /health")
	if res := get(http.MethodGet, "/health", "", nil); res.Code != http.StatusOK {
		log.Fatalf("health: %d %s", res.Code, res.Body)
	}

	step("login bidders and operator")
	tokenA := login(bidderA)
	tokenB := login(bidderB)
	tokenOp := login(smokeOperator)

	// --- 1. Bidder A opens the session with a valid bid.
	step("bidder A bids 1,000,000")
	res := post("/api/v1/auctions/500004/bids", tokenA, map[string]any{"amount": 1_000_000})
	if res.Code != http.StatusCreated {
		log.Fatalf("bid A: got %d, want 201: %s", res.Code, res.Body)
	}
	// A's new hold equals the bid price; B still holds nothing.
	assertHolds(db, 1_000_000, 0)

	// --- 2. Bidder B outbids.
	step("bidder B outbids at 1,050,000")
	res = post("/api/v1/auctions/500004/bids", tokenB, map[string]any{"amount": 1_050_000})
	if res.Code != http.StatusCreated {
		log.Fatalf("outbid B: got %d, want 201: %s", res.Code, res.Body)
	}
	var out struct {
		PreviousWinner int `json:"previous_winner"`
	}
	mustJSON(res.Body, &out)
	if out.PreviousWinner != bidderA {
		log.Fatalf("outbid previous_winner=%d, want %d", out.PreviousWinner, bidderA)
	}
	// Ledger: A released in full, B holds the new price.
	assertHolds(db, 0, 1_050_000)

	// --- 3. Anti-snipe: pull the deadline into the window, bid again.
	step("anti-snipe: deadline pushed into the 30s window, A bids 1,100,000")
	_, err = db.Exec(`UPDATE sesi_lelang SET waktu_selesai = NOW() + INTERVAL 10 SECOND WHERE id = ?`, smokeSesi)
	if err != nil {
		log.Fatalf("push deadline: %v", err)
	}
	res = post("/api/v1/auctions/500004/bids", tokenA, map[string]any{"amount": 1_100_000})
	if res.Code != http.StatusCreated {
		log.Fatalf("anti-snipe bid: got %d, want 201: %s", res.Code, res.Body)
	}
	var as struct {
		ExtendedUntil *time.Time `json:"extended_until"`
	}
	mustJSON(res.Body, &as)
	if as.ExtendedUntil == nil {
		log.Fatalf("anti-snipe: extended_until is nil: %s", res.Body)
	}
	var newEnd time.Time
	_ = db.QueryRow(`SELECT waktu_selesai FROM sesi_lelang WHERE id = ?`, smokeSesi).Scan(&newEnd)
	if diff := newEnd.Sub(*as.ExtendedUntil); diff > time.Second || diff < -time.Second {
		log.Fatalf("anti-snipe: db end %s vs reported %s", newEnd, *as.ExtendedUntil)
	}
	step(fmt.Sprintf("anti-snipe OK: deadline now %s", newEnd.Format(time.RFC3339)))
	assertHolds(db, 1_100_000, 0)

	// --- 4. Operator settlement.
	step("settle session 500004")
	res = post("/api/v1/auctions/500004/settle", tokenOp, nil)
	if res.Code != http.StatusOK {
		log.Fatalf("settle: got %d, want 200: %s", res.Code, res.Body)
	}
	var st struct {
		TransaksiID int64 `json:"transaksi_id"`
		WinnerID    *int  `json:"winner_id"`
	}
	mustJSON(res.Body, &st)
	if st.WinnerID == nil || *st.WinnerID != bidderA {
		log.Fatalf("settle winner=%v, want %d", st.WinnerID, bidderA)
	}
	var status string
	_ = db.QueryRow(`SELECT status_sesi FROM sesi_lelang WHERE id = ?`, smokeSesi).Scan(&status)
	if status != "Selesai" {
		log.Fatalf("post-settle status=%q, want Selesai", status)
	}
	// Verify the settlement row's math with the configured defaults:
	// DEFAULT_TAX_ID=3 (PPN-PMSE 12% on harga_terbentuk),
	// DEFAULT_METODE_ID=1 (Saldo Dompet, service fee 0).
	var harga, pajak, total, bersih int64
	_ = db.QueryRow(`SELECT harga_terbentuk, nominal_pajak, total_bayar_bidder, dana_bersih_seller
		FROM transaksi_escrow WHERE id = ?`, st.TransaksiID).Scan(&harga, &pajak, &total, &bersih)
	if wantPajak := harga * 12 / 100; pajak != wantPajak {
		log.Fatalf("pajak=%d, want %d (12%% of %d)", pajak, wantPajak, harga)
	}
	if total != harga+pajak { // service fee 0 for metode 1
		log.Fatalf("total_bayar=%d, want harga+pajak=%d", total, harga+pajak)
	}
	if wantBersih := harga - int64(float64(harga)*0.05); bersih != wantBersih {
		log.Fatalf("dana_bersih=%d, want %d", bersih, wantBersih)
	}
	// Winner's held balance is fully closed out.
	assertHolds(db, 0, 0)
	step(fmt.Sprintf("settle OK: trx %d, harga=%d pajak=%d bersih=%d", st.TransaksiID, harga, pajak, bersih))

	// --- 5. Idempotency: settling again must not duplicate.
	res = post("/api/v1/auctions/500004/settle", tokenOp, nil)
	if res.Code != http.StatusOK && res.Code != http.StatusConflict {
		log.Fatalf("second settle: got %d, want 200/409: %s", res.Code, res.Body)
	}
	var trxCount int
	_ = db.QueryRow(`SELECT COUNT(*) FROM transaksi_escrow WHERE id_sesi_lelang = ?`, smokeSesi).Scan(&trxCount)
	if trxCount != 1 {
		log.Fatalf("idempotency: %d transaksi rows, want 1", trxCount)
	}
	step(fmt.Sprintf("idempotent re-settle OK (res %d, rows=%d)", res.Code, trxCount))

	step("SMOKE PASSED")
}

// --- HTTP + DB helpers ---------------------------------------------------

func step(msg string) { log.Printf("-> %s", msg) }

func post(path, token string, body any) httpResult {
	var buf io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		buf = bytes.NewReader(b)
	}
	req, _ := http.NewRequest("POST", apiBase+path, buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return do(req)
}

func get(method, path, token string, body []byte) httpResult {
	req, _ := http.NewRequest(method, apiBase+path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return do(req)
}

func do(req *http.Request) httpResult {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Fatalf("%s %s: %v", req.Method, req.URL, err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return httpResult{Code: resp.StatusCode, Body: string(b)}
}

// login authenticates a seeded smoke bidder. The dump's 500k bidders have
// faker emails, so the smoke bidders (ids 500001+) use our own emails.
func login(bidderID int) string {
	email := fmt.Sprintf("smoke-%d@example.org", bidderID)
	res := post("/api/v1/auth/login", "", map[string]any{"bidderId": bidderID, "email": email, "password": smokePassword})
	if res.Code != http.StatusOK {
		log.Fatalf("login bidder %d: got %d: %s", bidderID, res.Code, res.Body)
	}
	var out struct {
		Token string `json:"token"`
	}
	mustJSON(res.Body, &out)
	if out.Token == "" {
		log.Fatalf("login returned empty token")
	}
	return out.Token
}

func mustJSON(b string, v any) {
	if err := json.Unmarshal([]byte(b), v); err != nil {
		log.Fatalf("json decode: %v\n%s", err, b)
	}
}

// assertHolds checks both smoke bidders' saldo_tertahan in one shot.
func assertHolds(db *sql.DB, holdA, holdB int64) {
	var gotA, gotB int64
	_ = db.QueryRow(`SELECT
		(SELECT saldo_tertahan FROM bidder WHERE id = ?),
		(SELECT saldo_tertahan FROM bidder WHERE id = ?)`,
		bidderA, bidderB).Scan(&gotA, &gotB)
	if gotA != holdA || gotB != holdB {
		log.Fatalf("holds A=%d B=%d, want A=%d B=%d", gotA, gotB, holdA, holdB)
	}
}

func seed(db *sql.DB) {
	// Pre-delete the smoke block so reruns after a crash (log.Fatalf
	// skips deferred cleanup) stay idempotent.
	deleteBlock(db, true)
	pwHash, err := bcrypt.GenerateFromPassword([]byte(smokePassword), bcrypt.MinCost)
	if err != nil {
		log.Fatalf("bcrypt hash: %v", err)
	}
	type seedStmt struct {
		sql  string
		args []any
	}
	stmts := []seedStmt{
		{
			sql: `INSERT INTO seller (id, nama_seller, kontak, status_verifikasi, rating)
			 VALUES (?, 'Smoke Seller', 'smoke@example.org', 'Terverifikasi', 5.0)`,
			args: []any{smokeSeller},
		},
		{
			sql: `INSERT INTO item (id, kode_item, id_seller, id_kategori, id_platform, id_rarity,
			                   nama_item, harga_dasar, stok, status)
			 VALUES (?, 'ALO-ITM-SMOKE', ?, 1, 1, 5, 'Smoke Item', 500000, 1, 'Tersedia')`,
			args: []any{smokeItem, smokeSeller},
		},
		{
			sql: `INSERT INTO kurasi_lot (id, id_item, id_jalur_penjualan, status_kurasi, status_lot, catatan_kurator)
			 VALUES (?, ?, 1, 'Disetujui', 'Siap Tayang', 'smoke')`,
			args: []any{smokeLot, smokeItem},
		},
		{
			sql: `INSERT INTO sesi_lelang (id, id_kurasi_lot, waktu_mulai, waktu_selesai, kelipatan_bid,
			                          harga_saat_ini, id_pemenang_sementara, status_sesi)
			 VALUES (?, ?, NOW() - INTERVAL 1 HOUR, NOW() + INTERVAL 1 DAY, 50000,
			         500000, NULL, 'Aktif')`,
			args: []any{smokeSesi, smokeLot},
		},
		{
			sql: `INSERT INTO bidder (id, nama_bidder, email, saldo_tersedia, saldo_tertahan, status_akun, role, password_hash)
			 VALUES (?, 'Smoke B-A', ?, 50000000, 0, 'Aktif', 'bidder', ?)`,
			args: []any{bidderA, fmt.Sprintf("smoke-%d@example.org", bidderA), string(pwHash)},
		},
		{
			sql: `INSERT INTO bidder (id, nama_bidder, email, saldo_tersedia, saldo_tertahan, status_akun, role, password_hash)
			 VALUES (?, 'Smoke B-B', ?, 50000000, 0, 'Aktif', 'bidder', ?)`,
			args: []any{bidderB, fmt.Sprintf("smoke-%d@example.org", bidderB), string(pwHash)},
		},
		{
			sql: `INSERT INTO bidder (id, nama_bidder, email, saldo_tersedia, saldo_tertahan, status_akun, role, password_hash)
			 VALUES (?, 'Smoke Operator', ?, 0, 0, 'Aktif', 'operator', ?)`,
			args: []any{smokeOperator, fmt.Sprintf("smoke-%d@example.org", smokeOperator), string(pwHash)},
		},
	}
	for i, s := range stmts {
		if _, err := db.Exec(s.sql, s.args...); err != nil {
			log.Fatalf("seed stmt %d: %v", i, err)
		}
	}
}

// deleteBlock wipes every smoke-owned row, newest-first (FK-safe).
func deleteBlock(db *sql.DB, fatal bool) {
	type del struct {
		sql  string
		args []any
	}
	block := []del{
		{`DELETE FROM riwayat_bid WHERE id_sesi_lelang = ?`, []any{smokeSesi}},
		{`DELETE FROM transaksi_escrow WHERE id_sesi_lelang = ?`, []any{smokeSesi}},
		{`DELETE FROM sesi_lelang WHERE id = ?`, []any{smokeSesi}},
		{`DELETE FROM kurasi_lot WHERE id = ?`, []any{smokeLot}},
		{`DELETE FROM item WHERE id = ?`, []any{smokeItem}},
		{`DELETE FROM seller WHERE id = ?`, []any{smokeSeller}},
		{`DELETE FROM bidder WHERE id = ?`, []any{bidderA}},
		{`DELETE FROM bidder WHERE id = ?`, []any{bidderB}},
		{`DELETE FROM bidder WHERE id = ?`, []any{smokeOperator}},
	}
	for i, d := range block {
		if _, err := db.Exec(d.sql, d.args...); err != nil {
			if fatal {
				log.Fatalf("deleteBlock stmt %d: %v", i, err)
			}
			log.Printf("deleteBlock stmt %d: %v", i, err)
		}
	}
}

func cleanup(db *sql.DB) {
	deleteBlock(db, false)
}
