# 4 Sehat 5 Haji — Backend

## Setup lokal

Prasyarat: Go sesuai `go.mod`, Docker dengan Compose v2 (`up --wait`), dan Docker daemon aktif. GNU Make opsional; Makefile memakai shell POSIX (Linux/WSL). Tidak perlu menginstal CLI migrate global.

Salin `.env.example` menjadi `.env` **hanya jika `.env` belum ada**. Isi `DB_PASSWORD` dengan password lokal baru. Jangan commit `.env` atau credential. Konfigurasi JWT existing tetap harus disesuaikan menurut kontrak auth tim.

Aplikasi berjalan di host: `DB_HOST=127.0.0.1`, `DB_PORT` sama dengan port PostgreSQL Compose. Jika port bentrok, ubah `DB_PORT`; untuk Redis ubah **keduanya** `REDIS_PORT` dan port dalam `REDIS_ADDR`. Default binding hanya loopback. `DB_USER`, `DB_PASSWORD`, `DB_NAME`, dan `REDIS_PASSWORD` dipakai Compose; aplikasi memakai variabel existing yang sama. Gunakan `COMPOSE_PROJECT_NAME` berbeda untuk stack terpisah, beserta port host berbeda.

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

`make migrate-down` membatalkan **satu** versi dan dapat menghapus data tabel terkait; jalankan hanya setelah memastikan target DB dan backup. Tidak tersedia target reset. Migration memakai `migrate/migrate:v4.18.3`, network Compose yang diambil dari container PostgreSQL aktif, hostname `postgres:5432`, dan credential dari container tersebut. Mount migration read-only. Kegagalan tool diteruskan sebagai exit nonzero.

Named volume PostgreSQL dan Redis bertahan setelah `down`/`up`. Perubahan credential `.env` tidak mengubah user/password di volume PostgreSQL yang sudah diinisialisasi. Redis memakai AOF. Infrastruktur ini hanya untuk development lokal, bukan konfigurasi produksi.

## Windows PowerShell tanpa Make

```powershell
if (!(Test-Path .env)) { Copy-Item .env.example .env }
# Edit .env, lalu:
docker compose up -d --wait
docker compose ps
docker compose logs --tail=100
go run . -role=api
# Terminal lain bila perlu:
go run . -role=worker
go test ./... -count=1
go vet ./...
docker compose down
```

Migration PowerShell (setelah `up`), tanpa memasukkan password ke URL:

```powershell
$pg = docker compose ps -q postgres
if ($LASTEXITCODE -ne 0 -or !$pg) { throw 'PostgreSQL Compose belum berjalan' }
$network = docker inspect --format '{{range .NetworkSettings.Networks}}{{.NetworkID}}{{end}}' $pg
$migrationEnv = @(
  '-e', "PGUSER=$(docker compose exec -T postgres printenv POSTGRES_USER)",
  '-e', "PGPASSWORD=$(docker compose exec -T postgres printenv POSTGRES_PASSWORD)",
  '-e', "PGDATABASE=$(docker compose exec -T postgres printenv POSTGRES_DB)"
)
$migrationArgs = @('--rm', '--network', $network, '-v', "${PWD}/migrations:/migrations:ro") + $migrationEnv + @(
  'migrate/migrate:v4.18.3', '-path=/migrations',
  '-database', 'postgres://postgres:5432/?sslmode=disable&connect_timeout=5'
)
docker run @migrationArgs up
if ($LASTEXITCODE -ne 0) { throw 'Migration gagal' }
docker run @migrationArgs version
# Rollback satu versi, hanya jika memang diperlukan:
# docker run @migrationArgs down 1
Remove-Variable migrationArgs, migrationEnv
```

`help` setara daftar command di atas. `logs` menampilkan snapshot; tambahkan `-f` ke `docker compose logs` untuk mengikuti log.

## Integration tests

Tes integration bersifat opt-in: tanpa variabel test, tes terkait dilewati. Gunakan runner provisioning berikut dari PowerShell 7 dengan Docker aktif:

```powershell
./scripts/Test-Integration.ps1          # Linux: seluruh integration, vet, dan race
./scripts/Test-Integration.ps1 -HostGo  # Go host; SIGTERM process test SKIP di Windows
```

Runner membuat container PostgreSQL/Redis baru dengan nama acak, port host loopback dinamis, dan token acak per eksekusi. Source di-mount read-only; compiler race hanya dipasang dalam container tool sementara. Cleanup `finally` menghapus hanya container berlabel ownership yang cocok beserta volume anonimnya, lalu memulihkan environment terminal. Container/volume development tidak disentuh. Image cache tetap ada.

Untuk eksekusi manual, variabel existing tetap berlaku: `P3A_TEST_DATABASE_URL` (DB `p3a_tx_verify`), `P3B_TEST_DATABASE_URL` (`p3b_schedule_verify`), `P4_TEST_DATABASE_URL` (`p4_clinic_verify`), `P5A_TEST_DATABASE_URL` (`p5a_pool_verify`), dan `P5A_TEST_REDIS_ADDR`. Host harus `127.0.0.1`. **Nama DB dan loopback saja tidak cukup**: provisioning wajib membuat marker sebelum `go test ./... -count=1` atau `make test`:

- `P6B_TEST_INSTANCE_TOKEN`: hex acak baru minimal 32 karakter; bukan credential aplikasi.
- Setiap DB baru mempunyai schema `p6b_test_guard`, tabel `ownership(database_name text PRIMARY KEY, token text NOT NULL)`, satu row `(current_database(), token)`. Guard diperiksa sebelum mutasi dan diperiksa ulang sebelum DROP/migration down. Schema marker tidak termasuk migration aplikasi.
- Redis instance baru mempunyai key `p6b:disposable-owner` dengan token yang sama pada **DB 15**. Tes tidak membuat marker sendiri. Token hilang/salah menyebabkan FAIL sebelum worker dimulai, bukan SKIP.
- Seluruh worker test memakai Redis DB 15. Retry/timeout memakai queue bernama token; tes konfigurasi production dan child API/worker tetap memakai queue production agar coverage tidak berubah, tetapi hanya pada instance disposable terverifikasi. Runner memeriksa sentinel key dan queue `default` pada DB 0 tidak berubah.

Jangan menambahkan marker ke DB/Redis development agar guard lolos. Marker adalah bukti provisioning eksplisit, bukan batas keamanan terhadap operator yang sengaja salah memberi marker. P3B/P4 menjalankan migration down saat cleanup. Startup-failure test tidak memerlukan Redis: endpoint TCP dimiliki tes dan sengaja menolak handshake.
