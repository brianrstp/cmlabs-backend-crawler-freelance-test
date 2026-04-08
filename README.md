# API Crawl - Panduan Menjalankan (Postman)

Project ini adalah API crawler berbasis Golang + Playwright untuk menangkap tampilan halaman (SPA/SSR/PWA), melokalkan aset, dan menyimpan hasil snapshot HTML statis. Aplikasi ini saya buat untuk mengikuti Pre-Assesment dari cmlabs.co

## 1. Prasyarat

- Go (disarankan 1.22+)
- Koneksi internet saat pertama kali menjalankan (untuk dependency + browser Playwright)
- Postman

## 2. Install Dependency

Jalankan di folder project:

```powershell
go mod tidy
```

## 3. Jalankan API

```powershell
go run main.go
```

Jika berhasil, server berjalan di:

- `http://localhost:8080`

Endpoint tersedia:

- `GET /health`
- `POST /crawl`

## 4. Uji dengan Postman

### A. Buat request baru

- Method: `POST`
- URL: `http://localhost:8080/crawl`
- Header:
  - `Content-Type: application/json`

### B. Isi Body (raw JSON)

Gunakan body persis berikut:

```json
{
  "url": "https://www.example.com/",
  "outputDir": "GANTI_KE_DIRECTORY_KAMU/output",
  "strictVisual": false,
  "scriptWhitelistDomains": ["cdn.jsdelivr.net", "unpkg.com", "www.example.com"],
  "scriptWhitelistPaths": ["/dist/", "/vendor/", "/static/js/"]
}
```

### C. Klik Send

Contoh response sukses:

```json
{
  "url": "https://www.example.com/",
  "finalUrl": "https://www.example.com/",
  "outputDir": "DIRECTORY_KAMU/crawl_www.example.com_20260408_120000_123456",
  "status": "success"
}
```

## 5. Lokasi Hasil Crawl

Setiap request akan disimpan ke folder terpisah (per-crawl), misalnya:

- `D:/Dev/api_crawl/output/crawl_www.example.com_YYYYMMDD_HHMMSS_xxxxxx`

Di dalamnya ada:

- `index.html`
- folder `assets/`

## 6. Penjelasan Opsi JSON

- `url`: URL target yang akan di-crawl.
- `outputDir`: folder root output. Sistem otomatis membuat subfolder unik per request.
- `strictVisual`:
  - `false`: mode lebih permisif untuk menjaga script tetap berjalan.
  - `true`: mode ketat, hanya script yang lolos whitelist domain/path yang dipertahankan.
- `scriptWhitelistDomains`: domain script yang diizinkan (khusus saat strict visual aktif).
- `scriptWhitelistPaths`: potongan path script yang diizinkan (khusus saat strict visual aktif).

## 7. Troubleshooting

- Jika `go run main.go` gagal di pertama kali:
  - Pastikan internet aktif (Playwright perlu setup browser).
  - Jalankan ulang `go run main.go`.
- Jika response timeout:
  - Coba URL yang lebih ringan.
  - Perbesar timeout request dari client Postman.
- Jika tampilan belum 100% mirip:
  - Coba set `strictVisual` ke `false`.
  - Tambahkan domain/path script penting ke whitelist saat `strictVisual: true`.
