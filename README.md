# 4 Sehat 5 Haji — Backend

## Setup lokal

Prasyarat: Go sesuai `go.mod`, Docker Compose, dan GNU Make melalui Linux/WSL atau shell POSIX. Jalankan perintah berikut dari root repository.

Salin `.env.example` menjadi `.env` **hanya jika `.env` belum ada**. Isi `DB_PASSWORD` dengan password lokal baru. Jangan commit `.env` atau credential. Konfigurasi JWT existing tetap harus disesuaikan menurut kontrak auth tim.

Aplikasi berjalan di host dengan `DB_HOST=127.0.0.1`. Jika port bentrok, ubah `DB_PORT`; untuk Redis ubah `REDIS_PORT` dan port dalam `REDIS_ADDR` bersamaan.

```sh
make up
make migrate-up
make migrate-version
make run                   # API; juga menjalankan worker internal
# Terminal lain, hanya jika membutuhkan worker tambahan:
make worker
make test
make vet
make ps
make logs
make down                  # Tidak menghapus volume
```

`make migrate-down` membatalkan **satu** versi dan dapat menghapus data tabel terkait. Periksa target DB dan backup sebelum menjalankannya.

Volume PostgreSQL dan Redis bertahan setelah `make down`. Mengubah `.env` tidak mengganti password PostgreSQL pada volume yang sudah diinisialisasi. Infrastruktur ini hanya untuk development lokal.
