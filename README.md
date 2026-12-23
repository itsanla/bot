# itsanla/bot

Platform background worker deterministik berbasis **Golang + SQLite + Docker** untuk mengotomasi notifikasi dan job terjadwal secara modular, hemat resource (~15MB RAM), dan 100% self-contained.

---

## 🏗 Arsitektur

```text
bot/
├── cmd/
│   └── bot/
│       └── main.go           # Entry point daemon & graceful shutdown
├── internal/
│   ├── config/
│   │   └── config.go         # Konfigurasi dari .env / environment variables
│   ├── db/
│   │   └── db.go             # SQLite engine (WAL mode, state tracking, deduplication)
│   ├── telegram/
│   │   └── client.go         # Telegram Bot API client (HTML formatting, auto-retry)
│   └── service/              # Modular service layer
│       ├── service.go        # Interface Service: Name(), Interval(), Run(ctx)
│       ├── manager.go        # Concurrent runner untuk semua service
│       └── activecollab/     # Service 1: ActiveCollab notification poller
│           ├── client.go     # HTTP client ke ActiveCollab API (WAF Cloudflare safe)
│           ├── models.go     # Struct JSON ActiveCollab
│           └── service.go    # Polling, parser event, dan dispatcher notifikasi
├── Dockerfile                # Multi-stage build (image ~20MB)
├── docker-compose.yml        # Docker compose dengan persistent volume ./data:/app/data
├── Makefile                  # Perintah build & run cepat
└── .env.example
```

---

## 🗂 Topik per project (v1.2.0)

Kalau `TELEGRAM_CHAT_ID` menunjuk supergroup dengan Topics aktif dan bot admin dengan hak Manage Topics,
tiap project ActiveCollab yang diikuti pemilik token punya satu topik. Notifikasi masuk ke topik project-nya;
yang tidak bisa dikaitkan ke project jatuh ke General.

- Topik dibuat saat pertama ada notifikasi project itu (mis. `NewProjectNotification` saat ditambahkan), dan oleh
  sinkronisasi `/projects` tiap 5 menit sebagai jaring pengaman. Pemetaan `project_id` ke `thread_id` ada di tabel `project_topics`.
- Topik yang dihapus di Telegram dilupakan dan dibuat ulang pada event berikutnya.
- Untuk DM biasa, semuanya tetap berjalan tanpa topik (thread 0).

## 📎 Format pesan dan lampiran (v1.4.0)

Pesan teks tanpa ikon: judul tebal, `Task`, `Oleh`, isi komentar sebagai kutipan, lalu tautan. Satu notifikasi = satu pesan Telegram.
Lampiran komentar (komentar baru) dan lampiran task (task baru atau dialihkan) diunduh lewat API dan dikirim bersama teksnya:
teks menjadi caption file; beberapa gambar menjadi satu album (maks 10), dengan caption di gambar pertama. Gambar PNG/JPEG/WebP
sampai 10 MB tampil sebagai foto, selain itu dokumen sampai 50 MB. Kalau teks lebih dari 1024 karakter (batas caption), teks
dikirim lebih dulu dan file menyusul sebagai balasannya. Berkas yang gagal atau terlalu besar diganti tautan di teks.
Tiap lampiran hanya dikirim sekali (tabel `sent_attachments`).

---

## Daily Work Monitoring dari Telegram (v1.5.0)

Service `dwm` memberi tahu di chat pribadi saat task Plan atau Report Today's Activities (proses
`Work---Daily-Report-BBO6P` di AlurKerja) terbuka untuk satu akun, lalu mengirimnya dari balasan.

- Polling Camunda REST tiap 1 menit, Senin sampai Jumat jam 07:00 sampai 20:00 WIB. Tiap task diumumkan sekali, lalu
  diingatkan tiap 15 menit sampai dikirim.
- Plan: balas pengumuman. `+ kategori` membuka kelompok dan tiap `- poin` di bawahnya satu rencana, disimpan sebagai
  `[kategori] poin`. Baris `+` tanpa `-` jadi satu rencana sendiri, baris `-` tanpa `+` jadi rencana tanpa kategori.
  Pengumuman menampilkan rencana dari laporan kemarin. Balasan `ok` memakainya apa adanya, `ok` lalu baris `+`/`-`
  menambah poin, dan balasan tanpa `ok` menggantikan seluruh rencana.
- Report: semua rencana dianggap selesai. `+ kategori` dan `- poin` = aktivitas di luar rencana. `2 sebagian: alasan`
  atau `2 tidak: alasan` mengubah status rencana nomor 2. Baris `besok` (atau `+ besok`) membuka rencana besok (wajib):
  tiap `- poin` di bawahnya satu rencana. `mood: great|okay|tough` (wajib), `tantangan: teks` (wajib bila ada
  task overdue). Kalau ada yang kurang, bot membalas apa yang kurang dan tidak mengirim apa pun.
- Hanya pesan dari `DWM_CHAT_ID` yang diterima. Pesan lama yang menumpuk saat bot mati dilewati.
- Variabel: `CAMUNDA_URL` (engine-rest), `CAMUNDA_USER`, `CAMUNDA_PASSWORD`, `DWM_EMAIL`, `DWM_CHAT_ID`; opsional
  `DWM_PROCESS_KEY`, `DWM_TENANT_ID`, `DWM_POLL_INTERVAL`, `DWM_REMIND_EVERY` (0 = tanpa pengingat),
  `DWM_START_HOUR`, `DWM_END_HOUR`. Tanpa `CAMUNDA_URL` service ini mati.

## 🧩 Menambah Service Notifikasi Baru di Masa Depan

Setiap service baru cukup mengimplementasikan interface `service.Service`:

```go
type Service interface {
    Name() string
    Interval() time.Duration
    Run(ctx context.Context) error
}
```

Langkah:
1. Buat folder baru di `internal/service/<nama_service>/`.
2. Implementasikan logika polling / fetch data dan kirim via Telegram client.
3. Daftarkan di `cmd/bot/main.go`:
   ```go
   manager.Register(namaservice.NewService(...))
   ```
4. Service baru akan otomatis berjalan secara paralel di goroutine-nya sendiri tanpa mengganggu service lain.

---

## 🚀 Menjalankan Aplikasi

### Opsi 1: Menggunakan Docker Compose (Direkomendasikan di VPS)

```bash
# 1. Siapkan .env
cp .env.example .env
# Edit token & konfigurasi di .env

# 2. Build & jalankan di background
docker compose up -d --build

# 3. Cek log
docker compose logs -f
```

### Opsi 2: Menjalankan Binary Native (Lokal)

```bash
# Build binary
make build

# Jalankan
make run
```

---

## 🧭 Triage Task ke Hermes (opsional)

Kalau `HERMES_WEBHOOK_URL` diisi, notifikasi **Task Baru** dan **Task Dialihkan** juga dikirim ke rute webhook Hermes (`collab-triage`) setelah notifikasi Telegram biasa terkirim. Di sisi Hermes, rute itu menjalankan analisis Claude Code (baca saja) dan mengirim hasilnya ke topik grup Telegram.

* Payload: `event_type=collab_task`, `notification_id`, `class`, `task_id`, `project_id`, `task_name`, `url`.
* Tanda tangan: skema generic V2 Hermes, `X-Webhook-Signature-V2` = hex HMAC-SHA256 dari `<timestamp>.<body>` dengan `HERMES_WEBHOOK_SECRET`, plus `X-Webhook-Timestamp`.
* Dikirim di goroutine terpisah; galat jaringan atau 5xx dicoba ulang 3 kali, `X-Request-ID` sama per notifikasi supaya Hermes membuang duplikat.
* Dari container, gateway Hermes di host dijangkau lewat `host.docker.internal` (`extra_hosts: host-gateway` di compose).

---

## 🗄 Penyimpanan Data (SQLite)

Database disimpan di `./data/bot.db` (atau `/app/data/bot.db` di dalam container):
* `service_states`: Menyimpan checkpoint event terakhir per service.
* `notification_logs`: Mencegah duplikasi pesan (*deduplication*).
* `service_runs`: Riwayat eksekusi dan durasi tiap service.
