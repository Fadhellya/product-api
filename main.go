package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

type Product struct {
	ID    int64   `json:"id"`
	Name  string  `json:"name"`
	Price float64 `json:"price"`
	Stock int     `json:"stock"`
}

type server struct {
	db       *sql.DB
	version  string
	mu       sync.Mutex
	schemaOK bool
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	version := env("VERSION", "1.0.0")
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true&timeout=5s",
		env("DB_USER", "shop"), env("DB_PASS", "shop"),
		env("DB_HOST", "mysql.virtus-shop-db.svc.cluster.local"), env("DB_PORT", "3306"),
		env("DB_NAME", "virtusshop"))

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	db.SetMaxOpenConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)

	s := &server{db: db, version: version}
	if err := s.ensureSchema(); err != nil {
		log.Printf("WARNING: schema init failed (diretry via readyz): %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "service": "product-api", "version": s.version})
	})
	mux.HandleFunc("GET /readyz", s.handleReady)
	mux.HandleFunc("GET /api/products", s.handleList)
	mux.HandleFunc("POST /api/products", s.handleCreate)
	mux.HandleFunc("GET /api/products/{id}", s.handleGet)
	mux.HandleFunc("DELETE /api/products/{id}", s.handleDelete)
	mux.HandleFunc("POST /api/products/{id}/purchase", s.handlePurchase)

	addr := ":" + env("PORT", "8080")
	log.Printf("product-api %s listening on %s", version, addr)
	log.Fatal(http.ListenAndServe(addr, logRequests(mux)))
}

// ensureSchema idempoten dan dipanggil ulang dari readyz sampai berhasil —
// startup pod bisa mendahului sidecar/DB, jadi init sekali di main() tidak cukup.
func (s *server) ensureSchema() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.schemaOK {
		return nil
	}
	if err := s.initSchema(); err != nil {
		return err
	}
	s.schemaOK = true
	return nil
}

func (s *server) initSchema() error {
	if err := s.db.Ping(); err != nil {
		return err
	}
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS products (
		id BIGINT AUTO_INCREMENT PRIMARY KEY,
		name VARCHAR(100) NOT NULL,
		price DECIMAL(10,2) NOT NULL,
		stock INT NOT NULL DEFAULT 0
	)`)
	if err != nil {
		return err
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM products`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		seed := []Product{
			{Name: "OpenShift T-Shirt", Price: 150000, Stock: 50},
			{Name: "Kubernetes Mug", Price: 85000, Stock: 100},
			{Name: "Istio Sticker Pack", Price: 25000, Stock: 200},
		}
		for _, p := range seed {
			if _, err := s.db.Exec(`INSERT INTO products (name, price, stock) VALUES (?, ?, ?)`, p.Name, p.Price, p.Stock); err != nil {
				return err
			}
		}
		log.Printf("seeded %d products", len(seed))
	}
	return nil
}

func (s *server) handleReady(w http.ResponseWriter, r *http.Request) {
	if err := s.ensureSchema(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "db/schema not ready", "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *server) handleList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(`SELECT id, name, price, stock FROM products ORDER BY id`)
	if err != nil {
		writeErr(w, err)
		return
	}
	defer rows.Close()
	products := []Product{}
	for rows.Next() {
		var p Product
		if err := rows.Scan(&p.ID, &p.Name, &p.Price, &p.Stock); err != nil {
			writeErr(w, err)
			return
		}
		products = append(products, p)
	}
	writeJSON(w, http.StatusOK, products)
}

func (s *server) handleCreate(w http.ResponseWriter, r *http.Request) {
	var p Product
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil || p.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name, price, stock required"})
		return
	}
	res, err := s.db.Exec(`INSERT INTO products (name, price, stock) VALUES (?, ?, ?)`, p.Name, p.Price, p.Stock)
	if err != nil {
		writeErr(w, err)
		return
	}
	p.ID, _ = res.LastInsertId()
	writeJSON(w, http.StatusCreated, p)
}

func (s *server) handleGet(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	var p Product
	err = s.db.QueryRow(`SELECT id, name, price, stock FROM products WHERE id = ?`, id).
		Scan(&p.ID, &p.Name, &p.Price, &p.Stock)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "product not found"})
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *server) handleDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	res, err := s.db.Exec(`DELETE FROM products WHERE id = ?`, id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "product not found"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handlePurchase(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var body struct {
		Quantity int `json:"quantity"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Quantity <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "quantity > 0 required"})
		return
	}
	res, err := s.db.Exec(`UPDATE products SET stock = stock - ? WHERE id = ? AND stock >= ?`,
		body.Quantity, id, body.Quantity)
	if err != nil {
		writeErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "insufficient stock or product not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"purchased": body.Quantity, "product_id": id})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	log.Printf("ERROR: %v", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start))
	})
}
