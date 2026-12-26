# Perancangan — Radar Kandidat Bagger

Tanggal: 21 Desember 2026 · Diperbarui 26 Desember 2026 · Status: kode selesai dan lolos dry-run nyata; migrasi `0003_screener.sql` belum dijalankan di Neon

## 1. Tujuan

Tiap minggu, mengirim ke Telegram maksimal 5 saham US yang lolos saringan pertumbuhan, lengkap dengan angka, alasan, dan risikonya. Ini **kandidat riset**, bukan sinyal beli.

Alur pemakaian:

1. Pesan masuk Telegram.
2. Kamu tertarik pada satu ticker.
3. Buka web, tambahkan ke `watching` atau `holding`.
4. Berita, alert, dan scorecard berjalan lewat fitur yang sudah ada.

**Di luar lingkup:** prediksi harga, sinyal beli/jual, kripto, opsi, ETF, saham IHSG, halaman web baru.

**Perubahan PRD:** PRD hanya membahas saham di watchlist. Fitur ini menambah pencarian di luar watchlist, dan tetap tanpa sinyal beli/jual.

## 2. Alur saringan

```
SEC XBRL frames (ribuan emiten)
   │  Tahap 1: fundamental kasar
   ▼
± 130 emiten
   │  Tahap 2: market cap, valuasi, harga (Finnhub)
   ▼
± 30–60 emiten (perkiraan)
   │  Tahap 3: skor, insider buying (EDGAR Form 4)
   ▼
20 disimpan, 5 teratas dirangkum Gemini → Telegram
```

### Tahap 1 — sudah diuji

Uji coba pada data SEC, 21 Desember 2026, kuartal Q3 2026 dibanding Q3 2025:

| Saringan | Tersisa |
|---|---|
| Ada pendapatan di kedua kuartal, tercatat di Nasdaq/NYSE | 3.102 |
| Pendapatan kuartal ≥ $25 juta | 2.174 |
| Pertumbuhan YoY 20%–300% | 564 |
| Margin operasi membaik | 336 |
| Margin operasi > −20% | 317 |
| Dilusi ≤ 5% (atau tidak ada data) | 211 |
| Pertumbuhan makin cepat dibanding kuartal sebelumnya | 131 |

Akun pendapatan yang dipakai, berurutan: `RevenueFromContractWithCustomerExcludingAssessedTax`, `Revenues`, `RevenueFromContractWithCustomerIncludingAssessedTax`.

Yang terlihat dari hasil uji:

- **Masih ada perusahaan besar** (DELL, PLTR, APH). Disaring di tahap 2 lewat market cap.
- **Ada bisnis siklikal** (pelayaran, energi). Lonjakannya bisa karena harga komoditas, jadi diberi tanda risiko.
- **Ada lonjakan dari basis kecil**, terutama biotek. Diberi tanda risiko.
- **AAPL dan WFC tidak muncul di data kuartal ini.** Lihat bagian 3.

### Tahap 2 — sudah diuji (dry-run 26 Desember 2026)

| Saringan | Ambang usulan |
|---|---|
| Market cap | $300 juta – $10 miliar |
| Likuiditas | rata-rata nilai transaksi ≥ $2 juta per hari |
| Valuasi | P/S ≤ 15 |
| Harga | ≥ $5 |

Sumber: Finnhub `stock/profile2`, `stock/metric`, dan `quote`. Field industri, market cap, P/S, return 52 minggu (dalam persen), dan volume terbukti terisi di paket gratis. Emiten yang volumenya tidak dilaporkan tetap lolos (dicatat sebagai tidak diketahui). Sekitar 3 panggilan × 131 emiten ≈ 400 panggilan, sekitar 7 menit pada batas 60 per menit. Ketersediaan tiap field di paket gratis harus dicek dengan API key sebelum mulai.

### Tahap 3 — skor (0–100)

| Komponen | Poin | Nilai penuh bila |
|---|---|---|
| Pertumbuhan pendapatan YoY | 30 | ≥ 60% (20% = 10 poin, linear) |
| Percepatan pertumbuhan | 10 | naik ≥ 10 poin persentase |
| Perbaikan margin operasi | 20 | naik ≥ 10 poin persentase |
| Dilusi | 10 | ≤ 1% per tahun |
| Neraca | 10 | kas > utang |
| Insider buying 90 hari (kode `P`) | 10 | ≥ 2 orang membeli |
| Valuasi terhadap pertumbuhan | 10 | P/S rendah relatif terhadap pertumbuhan |

Data yang tidak tersedia bernilai 0 dan disebut di pesan. Semua ambang dan bobot adalah usulan awal yang belum di-backtest, disimpan di satu file Go agar mudah diubah.

Hasil dry-run pertama (periode Q3 2026): 3.020 → 148 (tahap 1, watchlist dikecualikan) → 68 (tahap 2) → 20 disimpan. Lima teratas: HLIT, ONTO, NXST, GRNT, INSW. Dua dari lima bersektor energi (siklikal), jadi tanda risiko itu penting. Daftar ini belum diverifikasi terhadap 10-Q.

**Tanda risiko** (ditampilkan, tidak mengurangi skor): masih rugi operasi, sektor siklikal atau biotek, basis pendapatan kecil, harga sudah naik > 100% dalam setahun.

Piotroski yang ada di `scorecard` tidak dipakai di versi 1, karena dihitung dari data tahunan FMP.

## 3. Keterbatasan data

| Keterbatasan | Dampak | Penanganan |
|---|---|---|
| Q4 sering hanya ada di 10-K sebagai angka setahun | Emiten yang Q3 kalendernya adalah Q4 fiskal (contoh: AAPL) terlewat | Versi 2: hitung Q4 = setahun − (Q1+Q2+Q3) |
| Bank dan asuransi memakai akun berbeda | Tidak ikut tersaring (WFC juga tidak muncul) | Versi 1 mengecualikan sektor keuangan secara terbuka |
| Emiten asing (20-F) umumnya tidak melapor kuartalan | Terlewat | Diterima |
| Pertumbuhan dari akuisisi tidak dibedakan dari pertumbuhan organik | Angka bisa terlihat lebih bagus dari kondisi bisnisnya | Dicek manual di 10-Q (bagian yang diminta di penjelasan) |
| Pembelian insider hanya dilihat dari 15 Form 4 terbaru | Untuk perusahaan besar jendelanya bisa < 90 hari (AAPL: ±72 hari) | Pesan menulis "tidak ada pembelian di Form 4 terbaru", bukan "90 hari" |
| Laporan terbit beberapa minggu setelah kuartal tutup | Data tertinggal | Tampilkan periode data di pesan |

**Pemilihan kuartal:** pakai kuartal kalender terbaru yang sudah memuat minimal 2.500 emiten. Untuk Q4 kalender yang jarang dilaporkan tersendiri, versi 1 tetap memakai Q3 sampai penghitungan Q4 tersedia.

## 4. Pesan Telegram

Jadwal: **Sabtu 08.00 WIB**, setelah pasar US tutup. Satu pesan, maksimal 5 ticker, di bawah 4.000 karakter.

Contoh format (angka fiktif):

```
🚀 Radar Kandidat — data Q3 2026

1. ABCD — Contoh Corp            Skor 78/100
Market cap $1,2 M (miliar) · P/S 4,1
Pendapatan +64% YoY (kuartal lalu +48%)
Margin operasi -6% → +9%
Insider: 2 orang membeli dalam 90 hari
💡 Penjelasan 1–2 kalimat dari Gemini
⚠️ Basis pendapatan kecil
🔗 Detail di web · Filing SEC

2. ...

Kandidat riset, bukan saran beli. Cek laporannya sebelum memutuskan.
```

Aturan:

- Ticker yang sudah dikirim tidak diulang selama 8 minggu, kecuali skornya naik ≥ 10.
- Ticker yang sudah ada di watchlist dilewati.
- Kalau tidak ada yang layak (skor < 50), kirim pesan singkat "tidak ada kandidat minggu ini".
- Gemini hanya menulis penjelasan dari angka yang sudah dihitung. Satu panggilan untuk 5 ticker. Penjelasan yang memuat angka di luar input dibuang. Kalau Gemini gagal, pesan tetap terkirim tanpa penjelasan.

## 5. Rapor (supaya terukur)

Saat saham pertama kali masuk daftar, simpan harganya dan harga IWM (ETF small-cap) pada hari yang sama. Tiap awal bulan kirim ringkasan:

```
📒 Rapor radar (umur ≥ 3 bulan, 24 saham)
Median imbal hasil: +x%   ·  IWM: +y%
Mengalahkan IWM: n dari 24
Terbaik: ... · Terburuk: ...
```

- Semua kandidat ikut dihitung, termasuk yang turun atau berhenti diperdagangkan.
- 20 besar disimpan, sehingga 5 teratas bisa dibandingkan dengan peringkat 6–20. Kalau tidak lebih baik, bobot skornya belum berguna.
- Harga perlu dikoreksi bila ada stock split; versi 1 menandai perubahan ekstrem untuk dicek manual.
- Penilaian baru bermakna setelah sekitar 6–12 bulan.

## 6. Perubahan kode

| Bagian | Perubahan |
|---|---|
| `api/internal/edgar/frames.go` (baru) | Ambil frames dan daftar ticker |
| `api/internal/screener/` (baru) | Saringan, skor, format pesan, beserta unit test |
| `api/internal/news/finnhub.go` | Tambah `GetProfile`, `GetBasicFinancials` |
| `api/internal/llm/gemini.go` | Tambah `ExplainCandidates` |
| `api/internal/store/screener.go` (baru) | Simpan dan baca kandidat |
| `api/migrations/0003_screener.sql` (baru) | Dua tabel di bawah |
| `api/cmd/worker/main.go` | Job `screener` dan `screener-report` |
| `.github/workflows/screener.yml` (baru) | Jadwal mingguan dan bulanan |

```sql
CREATE TABLE screener_runs (
  id           BIGSERIAL PRIMARY KEY,
  data_period  TEXT NOT NULL,            -- 'CY2026Q3'
  funnel       JSONB NOT NULL,           -- jumlah tersisa per saringan
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE screener_picks (
  run_id      BIGINT NOT NULL REFERENCES screener_runs(id) ON DELETE CASCADE,
  ticker      TEXT NOT NULL,
  rank        SMALLINT NOT NULL,
  score       SMALLINT NOT NULL,
  metrics     JSONB NOT NULL,
  risks       JSONB NOT NULL DEFAULT '[]',
  price       NUMERIC(14,4) NOT NULL,
  iwm_price   NUMERIC(14,4) NOT NULL,
  sent_at     TIMESTAMPTZ,
  PRIMARY KEY (run_id, ticker)
);
```

Jadwal: `0 1 * * 6` (screener) dan `30 1 1 * *` (rapor). Dipisah dari `daily.yml` agar tidak saling memicu. Secret yang dipakai: `DATABASE_URL`, `TELEGRAM_BOT_TOKEN`, `FINNHUB_API_KEY`, `GEMINI_API_KEY`, `LLM_MODEL`, `SEC_USER_AGENT`.

Biaya: tetap Rp0 sejauh kuota gratis yang berlaku sekarang mencukupi.

## 7. Tahapan

| Tahap | Isi | Selesai bila |
|---|---|---|
| 1 | Tahap 1–3 saringan, hasil hanya di log | 10 hasil teratas dicek manual terhadap 10-Q, angkanya cocok |
| 2 | Telegram, database, jadwal | Dua pesan mingguan terkirim tanpa duplikat |
| 3 | Rapor bulanan | Rapor pertama terkirim |
| Nanti | Turunan Q4, model khusus bank, tombol ➕ Watching di Telegram, halaman `/screener` | — |

Tombol **➕ Watching** akan memotong langkah "buka web lalu ketik ticker". Ini memerlukan penanganan *callback* di webhook Telegram, jadi ditaruh setelah versi dasar terbukti berguna.

## 8. Yang perlu dicek sebelum implementasi

- ~~Field Finnhub di paket gratis~~ — terverifikasi lewat dry-run.
- ~~Halaman `/watchlist/[ticker]` untuk ticker di luar watchlist~~ — halaman memakai ticker dari URL, jadi bisa dibuka (tautan "Detail di web" hanya muncul bila variabel repo `WEB_BASE_URL` diisi).
- ~~`daily.yml` jalan dua kali tiap Senin~~ — diperbaiki dengan `if` pada job `news-notify`.
- **Bug lama yang ditemukan saat dry-run:** pembacaan Form 4 di klien EDGAR selalu mengembalikan nol transaksi karena SEC memberi path `xslF345X06/form4.xml` (halaman HTML), bukan XML-nya. Sudah diperbaiki (`rawDocName`) dan kini gagal dengan error, bukan diam-diam kosong. Kartu "Transaksi Insider" di halaman saham ikut terdampak.
- ~~`jobs.yml` (tiap 30 menit, memanggil job yang belum ada) tumpang tindih dengan `daily.yml`~~ — `jobs.yml` dipangkas menjadi `news,analyze,notify` tiap jam pada jam pasar US (Senin–Jumat, 13–21 UTC, ±200 run per bulan).

## 9. Cara menjalankan

```
cd api
go run ./cmd/worker -jobs=screener -dry-run   # cetak saja (±11 menit karena batas Finnhub)
go run ./cmd/worker -jobs=screener            # simpan + kirim Telegram (butuh migrasi 0003)
go run ./cmd/worker -jobs=screener-report     # rapor bulanan
```
