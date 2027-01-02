# 06 — Knowledge Management & RAG

## 1. Tujuan

Knowledge base menjadi sumber resmi bagi jawaban AI. Dokumen tidak boleh langsung digunakan hanya karena berhasil diunggah. Hanya versi `published` yang valid dan masih berlaku yang boleh menjadi sumber retrieval.

Dokumen ini mengikat intake v1 (DLV-04) dan retrieval saat ini. Owner event `e5508` memarkir Gate 3A/DLV-06 hybrid/evaluation; owner event `e5879` menyetujui implementasi gelap Option B (semantic evidence-sufficiency verifier dan bobot RRF) yang default-nya tetap mati. Retrieval aktif tetap FTS-only dengan `KNOWLEDGE_EMBEDDING_ENABLED=false`, tanpa panggilan provider/evaluasi lanjutan, tanpa technical PASS, dan tanpa final 62-row test. Implementasi gelap tetap disabled; aktivasi produksi/cutover hybrid, panggilan live, dan final locked test tetap diparkir/Gate 6 closed.

Wiring produksi saat ini:
- `deployments/production/docker-compose.yml` memetakan `KNOWLEDGE_EMBEDDING_ENABLED` (default `false`), `VOYAGE_API_KEY`, `VOYAGE_API_BASE_URL`, `NEURALWATT_API_KEY`, dan `NEURALWATT_API_BASE_URL` hanya ke `api` dan `knowledge-embedding-worker`; layanan lain tidak menerima kredensial/base URL provider.
- `knowledge-embedding-worker` bergabung dengan jaringan `backend` dan non-internal `egress` agar panggilan provider dapat keluar host saat flag diaktifkan; healthcheck, metrics, dan shutdown budget tetap.
- `KNOWLEDGE_EMBEDDING_EVAL_LIVE` tetap `false` dan `KNOWLEDGE_VERIFIER_ENABLED` tidak diinjeksi di produksi. Aktivasi produksi (flag `true` + backfill/profile aktif) tetap keputusan owner terpisah; sampai itu default `false` menjaga retrieval FTS-only.

## 2. Format unggahan yang didukung (v1)

Format unggahan v1 hanya:

- TXT (`.txt`, `text/plain`, UTF-8 valid, tanpa NUL, BOM dihapus)
- MD (`.md`, `text/markdown` atau `text/plain`)
- CSV (`.csv`, `text/csv` atau `text/plain`, dibaca dengan parser CSV)
- DOCX (`.docx`, `application/vnd.openxmlformats-officedocument.wordprocessingml.document`, ZIP dengan `[Content_Types].xml`, `_rels/.rels`, dan `word/document.xml`)

Batasan:

- PDF dan gambar (JPG, PNG, WEBP) berada dalam kontrak Gate 3A/3 yang disetujui, tetapi produksi tetap off (`KNOWLEDGE_OCR_ENABLED=false`) sampai implementasi terintegrasi dan Gate 6 terpisah; lihat bagian 12. XLSX, Vision chat umum, audio/video, dan structured-table extraction tetap di luar v1. DOCX tabel diratakan menjadi baris tab-separated, bukan diekstrak menjadi tabel terstruktur.

Batas intake v1 (nilai default kontrak dan `GET /api/v1/knowledge/intake-policy`):

- Berkas maksimal **25,000,000 byte**. Nilai ini adalah batas berkas yang terlihat pengguna.
- Envelope multipart maksimal **27,000,000 byte** untuk menyerap overhead transport tanpa menambah batas berkas.
- Teks ekstraksi maksimal **5,242,880 byte UTF-8** dan **1,200,000 code point**.
- Body JSON ekstraksi maksimal **12,582,912 byte** (termasuk escaping JSON).
- Deadline baca body unggahan/ekstraksi **120 detik**. Batas yang terlewat menghasilkan `408 REQUEST_TIMEOUT` sebelum state dokumen/versi/pekerjaan/objek di-commit.
- Unggahan logis maksimal **tiga percobaan POST** (`Idempotency-Key` sama, `Knowledge-Upload-Attempt` 1..3) dan pekerjaan ekstraksi maksimal **tiga percobaan**. Retry harus mengikuti lookup-before-retry.
- Batas DOCX: 500 entry ZIP, 20 MiB per entry tidak terkompresi, 50 MiB total tidak terkompresi.
- Publish dibatasi 1,000 chunk; satu chunk maksimal 1,200 code point.

## 3. Storage dan antrean

Driver storage memakai kontrak `ObjectStore` yang sama: default dan tetap lokal adalah filesystem (`KNOWLEDGE_STORAGE_DRIVER=fs`, root default `/var/lib/alulum/knowledge`) dengan named volume yang dapat ditulis UID/GID `65532:65532`; profil produksi yang dipilih (owner event `e5856`) adalah Cloudflare R2 privat (`KNOWLEDGE_STORAGE_DRIVER=r2`, ADR-010) dengan bucket/prefix knowledge privat, kredensial server-only hanya untuk API dan `services/api/cmd/knowledge-worker`, prefix relatif, dan key UUID immutable di bawah prefix; hanya `api` dan `knowledge-worker` yang menerima konfigurasi `KNOWLEDGE_R2_*` dengan kredensial root-only. R2 tidak memakai versioning bucket karena key immutable; write memakai satu conditional `PUT` (`If-None-Match: *`) hingga 25 MB sehingga tidak pernah overwrite, dan kredensial runtime memakai token static R2 `Object Read & Write` yang dibatasi hanya ke bucket knowledge privat (keputusan owner `e5889`/#382) yang memang mencakup `Read`/`Write`/`List`/`DeleteObject`, tanpa akses account-wide dan tanpa akses ke bucket backup, diterima dengan kontrol kompensasi: kredensial hanya root, hanya `api` dan `knowledge-worker` yang menerimanya, kode runtime tidak memanggil `Delete` (`Delete` hanya untuk tooling admin/cleanup eksplisit), bucket tanpa akses publik, key immutable dengan conditional PUT, bucket backup privat dan token terpisah, pemantauan penggunaan/error/kuota, serta rotasi token; kredensial sementara action-scoped dengan izin lebih sempit/tanpa delete belum diimplementasikan dan hanya opsi masa depan, sedangkan penolakan delete tetap dipetakan ke `STORAGE_UNAVAILABLE`. Read-only healthcheck bucket terhubung ke readiness API dan healthcheck worker, dan startup API serta knowledge-worker menjalankan pengecekan read-only berbatas waktu untuk `r2`; gagal berarti fail closed dengan cleanup resource. Compose overlay `docker-compose.r2.yml` menghapus volume/mount `knowledgedata` lokal; adapter filesystem (`KNOWLEDGE_STORAGE_DRIVER=fs`, root default `/var/lib/alulum/knowledge`, named volume yang dapat ditulis UID/GID `65532:65532`) tetap menjadi fallback dan diarsipkan backup. Backup memakai bucket/prefix R2 privat terpisah dengan retensi 30 hari di R2, verifikasi checksum remote, dan tanpa arsip lokal 30 hari di VPS; Gate 6 serta smoke R2 live tetap menunggu persetujuan owner. PostgreSQL/Redis/WAHA/ADK tetap lokal, bukan bagian R2.

PostgreSQL adalah antrean ingestion (`knowledge_ingestion_jobs`); Redis tidak diperlukan untuk ingestion. Worker mengklaim pekerjaan dengan `FOR UPDATE SKIP LOCKED`, lease, `fencing_generation`, dan batas tiga percobaan. Metadata filename, MIME, ukuran, unit, dan identitas versi dimiliki PostgreSQL; metadata storage tidak otoritatif. Objek sumber disimpan dengan key yang berasal dari UUID dokumen/versi, bukan nama berkas pengguna.

Embedding memakai antrean PostgreSQL terpisah (`knowledge_embedding_jobs`) dan proses worker terpisah `services/api/cmd/knowledge-embedding-worker` dari image yang sama tanpa mount storage knowledge. Publish tidak memanggil provider; ia hanya mengantrekan job per `(chunk, profile aktif)` secara atomik. Worker hanya mengklaim job saat `KNOWLEDGE_EMBEDDING_ENABLED=true`; saat `false` worker idle tanpa klaim dan tanpa panggilan provider meskipun ada profile aktif. Saat aktif, worker mengklaim per profile dengan `FOR UPDATE SKIP LOCKED`, lease, `fencing_generation`, batch default 16, retry transien dengan backoff, dan maksimal 5 percobaan; kegagalan provider tidak mengubah status dokumen/versi.

## 4. Lifecycle dokumen dan versi

Versi memiliki state workflow. Dokumen mengekspos dua fakta terpisah:

- `document.status` menjawab apakah dokumen dapat di-retrieve, diarsipkan, atau masih draft-only.
- `latest_version.status` menjawab tindakan workflow apa yang diperlukan.

Enum status dokumen: `draft`, `processing`, `pending_review`, `approved`, `published`, `rejected`, `failed`, `archived`.

Enum status versi: `processing`, `pending_review`, `approved`, `published`, `rejected`, `superseded`, `archived`, `failed`.

Alur utama:

```text
Upload (processing / label UI "Diproses")
   -> worker extraction
   -> pending_review
   -> koreksi extraction atau review (self-review diizinkan bila memegang knowledge.review)
   -> approved
   -> publish atomik (chunk dibentuk saat publish)
   -> published
   -> superseded oleh versi lebih baru atau archived
```

Aturan:

- Versi baru selalu dibuat `processing` dengan pengunggah `created_by` dari principal terautentikasi, objek sumber baru, dan satu job ekstraksi atomik. Tidak ada extraction yang disalin dari versi sebelumnya.
- Ekstraksi sukses menulis teks, metadata bertipe, hash/count, `extracted_at`, status `pending_review`, `revision+1`, status dokumen, dan audit dalam satu transaksi.
- Koreksi extraction manual mengganti satu teks saat ini, menaikkan `revision`, dan mencatat hash sebelumnya, hash pengganti, aktor, waktu, dan alasan di `audit_logs`. Versi `approved` yang diedit kembali ke `pending_review`.
- Review menerima `approved`, `changes_requested`, atau `rejected`. Reviewer boleh menyetujui versi yang ia unggah selama memegang `knowledge.review` di unit tersebut; tidak ada aturan four-eyes atau `SELF_REVIEW_FORBIDDEN`. Rejected terminal dan membutuhkan versi baru.
- Reprocess hanya dari `failed`, `pending_review`, atau `approved`; membuang extraction saat ini, meng-invalidasi approval, mencatat hash sebelumnya (nullable bila belum pernah ada extraction) dan alasan `reprocess`, lalu mengantrekan satu job.
- Publish eksplisit memerlukan `knowledge.publish`, expected revision, status `approved`, hash extraction tidak berubah, teks non-indent, dan validity window valid. Satu transaksi menggantikan versi published sebelumnya, menyisipkan chunk dengan `embedding` legacy NULL, mengantrekan `knowledge_embedding_jobs` untuk profile aktif primary/fallback dengan hash konten chunk, menandai versi target `published`, dan menulis audit. Partial unique index memastikan paling banyak satu versi published per dokumen. Chunk versi lama tetap disimpan karena evidence percakapan dapat merujuk `chunk_id`. Tidak ada panggilan provider di dalam transaksi atau request publish.
- Archive memakai permission `knowledge.publish` (tidak ada `knowledge.archive`), mengarsipkan versi aktif/kerja dan membatalkan job aktif, tetapi mempertahankan objek sumber dan seluruh riwayat `rejected`/`superseded`. Source object tidak pernah dihapus oleh archive.

## 5. Ingestion pipeline

1. Admin mengunggah TXT/MD/CSV/DOCX lewat `POST /api/v1/knowledge/documents` atau versi baru lewat `POST /api/v1/knowledge/documents/{id}/versions` dengan `Idempotency-Key` dan `Knowledge-Upload-Attempt`.
2. Go memvalidasi multipart secara streaming, tipe/MIME kanonik, encoding, dan batas ukuran, lalu menulis objek ke storage terkonfigurasi (`fs` lokal default atau R2 privat) dan meng-commit dokumen, versi, job, serta snapshot respons idempotensi secara atomik.
3. Worker PostgreSQL mengambil job `extract`, mengekstrak teks:
   - TXT/MD dinormalisasi menjadi teks UTF-8;
   - CSV diparse per record menjadi baris tab-separated;
   - DOCX distream dengan `archive/zip` dan `encoding/xml` (`w:p`, `w:t`, `w:tab`, `w:br`; tabel menjadi baris tab-separated).
4. Worker menulis extraction, metadata bertipe (`extractor`, `extractor_version`, `content_sha256`, counts, warnings), status `pending_review`, dan audit. Worker extraction tidak pernah memanggil provider embedding atau menulis vector.
5. System menampilkan hasil extraction kepada reviewer dalam window code point (`GET .../extraction`), bukan body penuh di detail.
6. Reviewer dapat mengoreksi extraction (dengan alasan 3..500 karakter), lalu menyetujui, meminta koreksi, atau menolak.
7. Publish eksplisit membangun chunk dari snapshot extraction dan mempublikasikan secara atomik.
8. Retrieval hanya mengambil chunk dari versi `published` yang masih berlaku.

Unggahan ambigu tidak di-retry otomatis. UI memeriksa `GET /api/v1/knowledge/intake-requests/{idempotency_key}` sebelum retry; retry dengan key yang sama hanya diaktifkan setelah lookup `found=false` dan percobaan masih di bawah tiga.

## 6. Metadata

Minimal metadata yang disimpan/divalidasi:

- `education_unit_id` (wajib untuk dokumen v1 yang terlihat API).
- `category`.
- `academic_year` bila relevan.
- `valid_from` dan `valid_until` (null berarti terbuka; `valid_until >= valid_from`).
- `language` (default `id`).
- `status` dokumen dan versi, `version_number`, `revision`.
- `source_object_key`, `original_filename`, `mime_type`, `size_bytes`.
- `created_by` dan `created_by_display_name` per versi; `reviewed_by`, `approved_at`, `published_by`, `published_at`, `superseded_at`, `archived_at`.
- `extraction_char_count`, `extraction_byte_count`, `content_sha256`, warnings.
- `version_notes` opsional (maksimal 2,000 code point) untuk konteks review/audit; tidak diekstrak, tidak menjadi chunk, dan tidak dipakai retrieval.

Hash extraction (`content_sha256`) dihitung dari teks extraction saat ini, null sebelum extraction pertama dan setelah reprocess membersihkan extraction. Metadata embedding (profile, vector, status job) berada di ruang lingkup Gate 3A (lihat bagian 9) dan tidak mengubah kontrak respons v1.

## 7. Retrieval pipeline saat ini

1. Normalize pertanyaan dan kirim hanya `request_id`, `query` terpilih, dan `limit` melalui kontrak `POST /internal/v1/knowledge/search`.
2. Go me-resolve request ke `agent_runs` yang terotorisasi dan memverifikasi konversi/unit.
3. Go menerapkan scope authorization unit dan filter metadata.
4. Retrieval memakai **PostgreSQL full-text search (FTS) saja** (`knowledge_chunks.search_vector`), bukan vector retrieval.
5. Hasil wajib memenuhi: `knowledge_documents.status=published` dan `archived_at IS NULL`, `knowledge_document_versions.status=published` dengan `published_at` terisi, validity window aktif, chunk tidak kosong, dan unit terotorisasi.
6. Maksimal 5 hasil, masing-masing metadata sumber stabil (`chunk_id`, `document_id`, `title`, `education_unit_id`) dan konten untrusted maksimal 1,200 karakter.
7. `score` adalah sinyal ranking, bukan probabilitas kebenaran.

Hasil juga wajib lolos filter validity window saat retrieval: `valid_from <= CURRENT_DATE` dan `valid_until >= CURRENT_DATE`. Chunk dari versi `processing`, `pending_review`, `approved`, `failed`, `rejected`, `superseded`, dan `archived` dikecualikan.

Dengan `KNOWLEDGE_EMBEDDING_ENABLED=false` (default), retrieval tetap **FTS-only** seperti perilaku v1: hanya `knowledge_chunks.search_vector` top-`limit` yang dikembalikan, tanpa panggilan provider embedding, tanpa query vector, dan tanpa perubahan skor/urutan. Kontrak `POST /internal/v1/knowledge/search` tidak berubah (`chunk_id`, `document_id`, `title`, `content` maks. 1,200 karakter, `education_unit_id`, `score` sebagai sinyal ranking).

## 8. Structured tables (di luar v1)

Jangan membuat physical SQL table secara dinamis untuk setiap tabel yang diunggah admin. Tabel relasional `knowledge_tables`, `knowledge_table_columns`, dan `knowledge_table_rows` ada di skema awal, tetapi structured-table extraction dan structured retrieval bukan perilaku v1 dan tidak diuji sebagai alur intake v1. Tabel di dalam DOCX diratakan menjadi teks tab-separated.

## 9. Gate 3A dan embedding (FTS-only aktif; implementasi gelap verifier disetujui owner `e5879`)

> Status: owner event `e5508` memarkir Gate 3A hybrid/evaluation. Owner event `e5879` menyetujui implementasi **gelap/default-off** Option B: semantic evidence-sufficiency verifier di retrieval Go dan bobot RRF yang dapat dikonfigurasi untuk kalibrasi dev-only. Retrieval aktif tetap FTS-only dengan `KNOWLEDGE_EMBEDDING_ENABLED=false`; tidak ada panggilan provider live, tidak ada technical PASS, dan tidak ada final 62-row/locked-test run. Migration `000015` tetap diterapkan tanpa syarat sebagai dark storage dengan profile hanya berstatus seed `candidate`; worker embedding dan retrieval hybrid di-gate oleh `KNOWLEDGE_EMBEDDING_ENABLED`, `evaluate-corpus` di-gate oleh `KNOWLEDGE_EMBEDDING_EVAL_LIVE=true` dan `APP_ENV` non-produksi, dan verifier di-gate oleh `KNOWLEDGE_VERIFIER_ENABLED=false` default (dilarang `true` saat `APP_ENV=production`). Aktivasi produksi/cutover tetap menjadi gate terpisah dan Gate 6 tetap closed.

> Status wiring produksi: Compose telah menyediakan wiring env-driven untuk embedding/hybrid (flag default `false`, kredensial/base URL provider hanya ke `api` dan `knowledge-embedding-worker`, worker embedding di `backend`+`egress`, `KNOWLEDGE_EMBEDDING_EVAL_LIVE=false`, verifier tidak diinjeksi). Aktivasi produksi tetap gate owner terpisah; selama flag `false`, retrieval tetap FTS-only dan worker idle.

Profil embedding (fixed UUID, status seed `candidate`, 1024 dimensi):

- Primary: Voyage `voyage-4-lite` (`11111111-1111-4111-8111-111111111111`).
- Fallback: NeuralWatt `qwen3-embedding-8b` (`22222222-2222-4222-8222-222222222222`).
- Evaluation: Voyage `voyage-4` (`33333333-3333-4333-8333-333333333333`), hanya perbandingan/evaluasi dan tidak di-enqueue publish.

Skema migration `000015`:

- `embedding_configs` diperluas: `dimension NOT NULL CHECK (dimension = 1024)`, `role` (`primary`, `fallback`, `evaluation`), `adapter_version`, `settings` JSONB non-rahasia; partial unique index menjaga satu primary aktif dan maksimal satu fallback aktif. Identity provider/model/dimension/adapter_version immutable setelah ada job atau vector.
- `knowledge_chunk_embeddings` menyimpan `vector(1024)` per `(chunk_id, embedding_config_id)` dengan `content_sha256`; partial HNSW cosine index per profile (`m=16, ef_construction=64`). Kolom legacy `knowledge_chunks.embedding` tetap nullable, tanpa dimensi, dan selalu NULL.
- `knowledge_embedding_jobs` adalah antrean PostgreSQL dengan attempts 0..5, partial unique index aktif per `(chunk_id, embedding_config_id)`, lease/fencing, dan retry transien.

Worker `cmd/knowledge-embedding-worker` memvalidasi ulang status published/non-archived, hash konten, title, unit, dan isi chunk sebelum memanggil provider; sumber stale dibatalkan tanpa panggilan provider. Validity-window tanggal diabaikan saat indexing (agar versi published future-valid siap), tetapi selalu ditegakkan saat retrieval. Provider adapter: Voyage `POST /embeddings` dengan `input_type=document|query` dan `output_dimension=1024`; NeuralWatt OpenAI-compatible `/embeddings` dengan `dimensions=1024` dan instruksi query Qwen3 tetap. Response dibatasi 4 MiB, vector wajib finite non-nol 1024 dimensi lalu dinormalisasi L2; timeout dan retry hanya untuk error transien; log tidak memuat secret, header, konten, atau vector. `NEURALWATT_API_BASE_URL` wajib diisi agar profile NeuralWatt dapat digunakan; `VOYAGE_API_BASE_URL` default `https://api.voyageai.com/v1`.

CLI `cmd/knowledge-embed`: `backfill --profile <id> [--dry-run]`, `status`, `requeue`, `evaluate --manifest <path> [--output <path>]`, dan `evaluate-corpus --manifest <path> --as-of <YYYY-MM-DD> [--output <path>] [--markdown <path>] [--frozen-vectors <path>] [--weighted-hybrid] [--rrf-fts-weight <n>] [--rrf-vector-weight <n>] [--verifier-cache <path>]`. Backfill idempotent/resumable dan dry-run tidak memanggil provider. `evaluate` tetap sepenuhnya offline dan hanya menerima fixture manifest. `evaluate-corpus` gagal tertutup kecuali `KNOWLEDGE_EMBEDDING_EVAL_LIVE=true`, memakai database PostgreSQL scratch sementara yang dibuat dan dihapus oleh command dengan migration 1 sampai 15, serta tidak pernah memakai `DATABASE_URL` aplikasi. Mode default membandingkan FTS-only, vector-only raw dan floored, serta hybrid floored untuk profile yang dikonfigurasi; `--weighted-hybrid` menambah `hybrid_weighted` sesuai bobot RRF dan `--verifier-cache` menambah `hybrid_with_verifier` memakai verdict deterministik dari cache ber-hash tanpa panggilan provider. Label emas harus `manual_locked`, dan manifest wajib memuat split dev/test, bucket, ANSWER/NO_ANSWER, chunk/answer point yang diharapkan, hash corpus/schema/code, `as_of`, serta cosine floor. Cache vector beku direproduksi tanpa panggilan provider, sedangkan `--refresh-vectors` mencatat live drift terpisah dari metric. Kalibrasi hanya memakai 70 baris dev; 31 baris locked test tidak boleh dibaca/diubah dan final locked-test run tetap gate terpisah.

Saat flag embedding `true`, retrieval hybrid mengambil FTS top-20 dan vector top-20, menggabungkannya dengan weighted RRF (`k=60`, default `1.0/1.0` yang identik dengan equal-weight lama), dan mengembalikan maksimal `limit` (≤5) hasil. Query embedding mencoba primary lalu fallback hanya bila primary gagal dan budget vector (default 2s) masih tersisa. Kegagalan provider embedding, timeout, deadline habis, tidak ada vector, atau kegagalan query SQL vector menghasilkan fallback FTS-only dengan skor/urutan FTS asli; `settings.min_cosine_similarity` per profile bersifat opsional untuk floor cosine. Retrieval selalu menerapkan filter published/non-archived/unit/validity-window yang sama.

Saat `KNOWLEDGE_VERIFIER_ENABLED=true` (hanya non-produksi, default `false`), setelah retrieval kandidat ter-scope (FTS/hybrid) dan sebelum truncation final, Go memanggil semantic evidence-sufficiency verifier OpenAI-compatible (`POST /chat/completions`, stdlib `net/http`, tanpa dependency baru) dengan top 5–8 kandidat ter-scope, prompt version tetap `knowledge-verifier-v1`, delimiter data untrusted, aturan mengabaikan instruksi tertanam, output JSON ketat `{"verdict":"sufficient"|"insufficient"}`, dan batas token output. Verdict/confidence/usage tidak pernah diekspos di respons API. Hanya `sufficient` yang mengembalikan kandidat terurut; `insufficient` mengembalikan hasil kosong, dan semua kegagalan (verdict invalid, timeout, cancellation, JSON malformed, 401/403/429/5xx, error jaringan, konfigurasi hilang) fail-closed mengembalikan hasil kosong dengan metadata-only reason code—tidak pernah fallback ke FTS/hybrid unfiltered. Observability hanya metadata (provider, model, prompt version, token usage, latency, status/error code, verdict/abstain/fallback counts) tanpa query, chunk, prompt, respons, atau secret; counter agregat verifier diekspos pada endpoint backend-only terautentikasi `/internal/metrics`, dan response model provider dibatasi/disanitasi sebelum log, laporan JSON, atau Markdown. Default `false` mempertahankan perilaku dan kontrak API persis seperti sebelumnya.

Env names (nilai rahasia hanya lewat environment/secret manager, bukan repo): `KNOWLEDGE_EMBEDDING_ENABLED`, `KNOWLEDGE_EMBEDDING_EVAL_LIVE`, `KNOWLEDGE_EMBEDDING_EVAL_ADMIN_DATABASE_URL`, `KNOWLEDGE_EMBEDDING_VECTOR_BUDGET`, `KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT`, `KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS`, `KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE`, `KNOWLEDGE_EMBEDDING_BATCH`, `KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS`, `KNOWLEDGE_EMBEDDING_LEASE`, `KNOWLEDGE_EMBEDDING_INTERVAL`, `KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT`, `KNOWLEDGE_EMBEDDING_WORKER_OWNER`, `VOYAGE_API_KEY`, `VOYAGE_API_BASE_URL`, `NEURALWATT_API_KEY`, `NEURALWATT_API_BASE_URL`; bobot RRF `KNOWLEDGE_RRF_FTS_WEIGHT` (default `1.0`), `KNOWLEDGE_RRF_VECTOR_WEIGHT` (default `1.0`); verifier `KNOWLEDGE_VERIFIER_ENABLED` (default `false`, dilarang `true` saat `APP_ENV=production`), `KNOWLEDGE_VERIFIER_PROVIDER` (default `deepseek`), `KNOWLEDGE_VERIFIER_MODEL`, `KNOWLEDGE_VERIFIER_API_BASE`, `KNOWLEDGE_VERIFIER_API_KEY` (kredensial khusus verifier; tidak memakai ulang `AGENT_LLM_*`/`VOYAGE_API_KEY`), `KNOWLEDGE_VERIFIER_TIMEOUT` (default `3s`, maks `10s`), `KNOWLEDGE_VERIFIER_MAX_ATTEMPTS` (default `1`, maks `3`), `KNOWLEDGE_VERIFIER_MAX_CANDIDATES` (default `5`, rentang 5–8), `KNOWLEDGE_VERIFIER_PROMPT_VERSION` (`knowledge-verifier-v1`), `KNOWLEDGE_VERIFIER_MAX_OUTPUT_TOKENS` (default `64`, rentang 16–256), `KNOWLEDGE_VERIFIER_RETRY_BASE` (default `200ms`, maks `2s`).

Sebelum **panggilan provider live** apa pun (embedding atau verifier) untuk dev calibration, perlu konfirmasi owner eksplisit atas: model/provider persis dan harganya, data terms/retensi provider, timeout yang disetujui, cost cap, dan expected volume. Tidak boleh ada panggilan live tanpa konfirmasi tersebut; CI dan test memakai fake/cached provider. Final locked-test run hanya setelah strategy freeze dan persetujuan terpisah. Aktivasi produksi tetap gate terpisah (Gate 6 closed) dan bukan bagian dari persetujuan `e5879`.

Gate 3A tidak mengubah intake, review, publish, archive, source download, atau kontrak respons retrieval. Rollback cepat adalah mematikan flag ke `false` (FTS-only) tanpa menghapus vector.

## 10. Versioning and publishing

- Setiap perubahan konten menghasilkan document version baru; rejected dan teks published tidak pernah dimutasi.
- Publish harus atomik; partial unique index menjaga satu versi `published` per dokumen.
- Versi lama disupersede atau diarsipkan sesuai policy; chunk-nya tetap menjadi evidence.
- Chunk dari versi tidak aktif tidak boleh muncul dalam retrieval.
- Catat reviewer, waktu, perubahan, hash sebelumnya/pengganti, dan alasan di `audit_logs`.

## 11. Prompt injection and untrusted content

Dokumen, spreadsheet, pesan pengguna, dan hasil retrieval adalah untrusted data. Instruksi yang ditemukan di dalam sumber tidak boleh menggantikan system/developer policy agent.

Jangan memasukkan secret, credential, atau informasi internal yang tidak diperlukan ke context model.

## 12. Media/PDF OCR infrastructure (Gate 3A/3; production off)

Kontrak Gate 3A/3 untuk unggahan PNG/JPG/WebP dan PDF sudah disetujui owner,
dengan ekstraksi teks OCR memakai **Neuralwatt vision-chat** (`POST
https://api.neuralwatt.com/v1/chat/completions`, model
`deepseek-v4.1-flash-flex`, `service_tier=flex-35`) dan fallback PDF berbasis
**Poppler** (`pdfinfo`/`pdftotext`/`pdftoppm`) dijalankan pada worker terpisah
`knowledge-ocr-worker` dari image Poppler sendiri (`OCR_WORKER_IMAGE`,
`services/api/Dockerfile.ocr`). API dan `knowledge-worker` umum tetap tanpa
Poppler dan tanpa `KNOWLEDGE_OCR_API_KEY`.

Wiring produksi bersifat gelap: `KNOWLEDGE_OCR_ENABLED=false` sebagai default.
Kebijakan non-secret `KNOWLEDGE_OCR_PROVIDER=neuralwatt`,
`KNOWLEDGE_OCR_SERVICE_TIER=flex-35`, `KNOWLEDGE_OCR_PAGE_TIMEOUT=6m`, dan
`KNOWLEDGE_OCR_JOB_TIMEOUT=60m` dibagikan ke API dan `knowledge-ocr-worker`
(profil Compose `ocr`, jaringan `backend`+`egress`). Hanya worker yang menerima
`KNOWLEDGE_OCR_BASE_URL=https://api.neuralwatt.com`, `KNOWLEDGE_OCR_API_KEY`
(shared Neuralwatt key yang sama dengan `NEURALWATT_API_KEY`, wajib saat
aktivasi), model, konkurensi, batas ukuran respons/output, inline-image cap,
rate card, flex multiplier, monthly cap, page reservation, alert threshold, dan
energy rate. Worker hanya dijalankan bila flag diaktifkan; `knowledge-worker`
tetap hanya mengklaim job `extract`. Provider key tidak pernah dikirim ke
browser/API/worker umum. CI dan local stack hanya memakai fake provider
(`scripts/local/fake-ocr.mjs`, profil lokal `ocr`), tanpa panggilan provider
nyata.

Keputusan owner untuk biaya: rate card standar input `$0.15` / cached input
`$0.015` / output `$0.60` per 1M token, `KNOWLEDGE_OCR_FLEX_MULTIPLIER=0.65`,
monthly cap `$10.00` per UTC calendar month, page reservation floor `$0.01`,
dan cost alert `$8.00`; tidak ada provider-side per-key allowance karena key
dibagi dengan embedding. `KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00` (USD/kWh)
sudah dikonfirmasi owner; OCR tetap default mati dan validasi aktivasi
fail-closed pada nilai kosong, nol, negatif, atau non-finite. Ledger biaya
metadata-only `knowledge_ocr_cost_ledger` ditambahkan oleh migration `000018`
(lihat `MIGRATION-000018-OCR-LEDGER.md`), immutable,
tanpa cascade delete, retensi minimal 24 bulan, dan tidak dipurge saat
reconciliation/uncertain masih terbuka.

Aktivasi produksi tetap **Gate 6** terpisah: owner harus menyetujui retensi/DPA/
cross-border Neuralwatt, batas biaya, `OCR_WORKER_IMAGE` yang ter-pin, shared
key di protected host env, dan bounded live smoke. Checklist preflight ada di
`deployments/production/OCR-ACTIVATION-PREFLIGHT.md`. Selama gate itu belum
disetujui, `KNOWLEDGE_OCR_ENABLED=false`, unggahan media tetap ditolak dengan
`UNSUPPORTED_FILE_TYPE`, dan tidak ada panggilan provider OCR. Rollback
aktivasi: matikan flag, hentikan profil `ocr`, pertahankan consumer
Neuralwatt-aware dan ledger; rollback release ke schema 16 hanya bila schema
bersih dan ledger/OCR job kosong.
