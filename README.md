# product-api

Microservice pemilik data produk (virtus-shop). Satu-satunya service yang boleh
mengakses MySQL — ditegakkan lewat NetworkPolicy di namespace `virtus-shop-db`.

## Endpoint

| Method | Path | Deskripsi |
|---|---|---|
| GET | /healthz | Liveness + versi |
| GET | /readyz | Readiness (ping DB) |
| GET | /api/products | List produk |
| POST | /api/products | Tambah produk `{name, price, stock}` |
| GET | /api/products/{id} | Detail produk |
| DELETE | /api/products/{id} | Hapus produk |
| POST | /api/products/{id}/purchase | Kurangi stok `{quantity}` (dipakai order-api) |

## Konfigurasi (env)

`DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASS`, `DB_NAME`, `PORT` (default 8080), `VERSION`

Schema dibuat otomatis saat start + seed 3 produk kalau tabel kosong.
# -product-api
