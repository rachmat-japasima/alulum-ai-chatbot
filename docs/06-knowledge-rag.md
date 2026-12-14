# 06 — Knowledge Management & RAG

## 1. Tujuan

Knowledge base menjadi sumber resmi bagi jawaban AI. Dokumen tidak boleh langsung digunakan hanya karena berhasil diunggah. Hanya versi `published` yang valid dan masih berlaku yang boleh menjadi sumber retrieval.

Dokumen ini mengikat intake v1 (DLV-04) dan retrieval saat ini. Gate 3A/DLV-06 (embedding/hybrid retrieval) tetap `BLOCKED` dan tidak mengubah perilaku v1.

## 2. Format unggahan yang didukung (v1)

Format unggahan v1 hanya:

- TXT (`.txt`, `text/plain`, UTF-8 valid, tanpa NUL, BOM dihapus)
- MD (`.md`, `text/markdown` atau `text/plain`)
- CSV (`.csv`, `text/csv` atau `text/plain`, dibaca dengan parser CSV)
- DOCX (`.docx`, `application/vnd.openxmlformats-officedocument.wordprocessingml.document`, ZIP dengan `[Content_Types].xml`, `_rels/.rels`, dan `word/document.xml`)

Batasan:

- PDF ditunda di balik dependency parser yang akan ditinjau terpisah. PDF bukan format unggahan v1.
- Gambar (JPG, PNG, WEBP), XLSX, OCR, Vision, dan structured-table extraction berada di luar v1. DOCX tabel diratakan menjadi baris tab-separated, bukan diekstrak menjadi tabel terstruktur.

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

Driver storage v1 hanya adapter filesystem lokal (`KNOWLEDGE_STORAGE_DRIVER=fs`, root default `/var/lib/alulum/knowledge`). R2 tetap adapter masa depan di balik interface yang sama dan tidak diklaim berjalan di v1. API dan `services/api/cmd/knowledge-worker` berbagi named volume yang dapat ditulis UID/GID `65532:65532`.

PostgreSQL adalah antrean ingestion (`knowledge_ingestion_jobs`); Redis tidak diperlukan untuk ingestion. Worker mengklaim pekerjaan dengan `FOR UPDATE SKIP LOCKED`, lease, `fencing_generation`, dan batas tiga percobaan. Metadata filename, MIME, ukuran, unit, dan identitas versi dimiliki PostgreSQL; metadata storage tidak otoritatif. Objek sumber disimpan dengan key yang berasal dari UUID dokumen/versi, bukan nama berkas pengguna.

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
- Publish eksplisit memerlukan `knowledge.publish`, expected revision, status `approved`, hash extraction tidak berubah, teks non-indent, dan validity window valid. Satu transaksi menggantikan versi published sebelumnya, menyisipkan chunk dengan `embedding` NULL, menandai versi target `published`, dan menulis audit. Partial unique index memastikan paling banyak satu versi published per dokumen. Chunk versi lama tetap disimpan karena evidence percakapan dapat merujuk `chunk_id`.
- Archive memakai permission `knowledge.publish` (tidak ada `knowledge.archive`), mengarsipkan versi aktif/kerja dan membatalkan job aktif, tetapi mempertahankan objek sumber dan seluruh riwayat `rejected`/`superseded`. Source object tidak pernah dihapus oleh archive.

## 5. Ingestion pipeline

1. Admin mengunggah TXT/MD/CSV/DOCX lewat `POST /api/v1/knowledge/documents` atau versi baru lewat `POST /api/v1/knowledge/documents/{id}/versions` dengan `Idempotency-Key` dan `Knowledge-Upload-Attempt`.
2. Go memvalidasi multipart secara streaming, tipe/MIME kanonik, encoding, dan batas ukuran, lalu menulis objek ke storage lokal dan meng-commit dokumen, versi, job, serta snapshot respons idempotensi secara atomik.
3. Worker PostgreSQL mengambil job `extract`, mengekstrak teks:
   - TXT/MD dinormalisasi menjadi teks UTF-8;
   - CSV diparse per record menjadi baris tab-separated;
   - DOCX distream dengan `archive/zip` dan `encoding/xml` (`w:p`, `w:t`, `w:tab`, `w:br`; tabel menjadi baris tab-separated).
4. Worker menulis extraction, metadata bertipe (`extractor`, `extractor_version`, `content_sha256`, counts, warnings), status `pending_review`, dan audit. Worker tidak pernah menulis embedding.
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

Hash extraction (`content_sha256`) dihitung dari teks extraction saat ini, null sebelum extraction pertama dan setelah reprocess membersihkan extraction. Metadata embedding hanya berada di ruang lingkup Gate 3A (lihat bagian 9) dan bukan bagian perilaku v1 saat ini.

## 7. Retrieval pipeline saat ini

1. Normalize pertanyaan dan kirim hanya `request_id`, `query` terpilih, dan `limit` melalui kontrak `POST /internal/v1/knowledge/search`.
2. Go me-resolve request ke `agent_runs` yang terotorisasi dan memverifikasi konversi/unit.
3. Go menerapkan scope authorization unit dan filter metadata.
4. Retrieval memakai **PostgreSQL full-text search (FTS) saja** (`knowledge_chunks.search_vector`), bukan vector retrieval.
5. Hasil wajib memenuhi: `knowledge_documents.status=published` dan `archived_at IS NULL`, `knowledge_document_versions.status=published` dengan `published_at` terisi, validity window aktif, chunk tidak kosong, dan unit terotorisasi.
6. Maksimal 5 hasil, masing-masing metadata sumber stabil (`chunk_id`, `document_id`, `title`, `education_unit_id`) dan konten untrusted maksimal 1,200 karakter.
7. `score` adalah sinyal ranking, bukan probabilitas kebenaran.

Chunk dari versi `processing`, `pending_review`, `approved`, `failed`, `rejected`, `superseded`, dan `archived` dikecualikan. Tidak ada embedding, dimensi, vector index, reranker, atau hybrid retrieval yang dijalankan di v1.

## 8. Structured tables (di luar v1)

Jangan membuat physical SQL table secara dinamis untuk setiap tabel yang diunggah admin. Tabel relasional `knowledge_tables`, `knowledge_table_columns`, dan `knowledge_table_rows` ada di skema awal, tetapi structured-table extraction dan structured retrieval bukan perilaku v1 dan tidak diuji sebagai alur intake v1. Tabel di dalam DOCX diratakan menjadi teks tab-separated.

## 9. Gate 3A dan embedding (BELUM DIIMPLEMENTASIKAN)

DLV-06/Gate 3A tetap `BLOCKED`:

- Tidak ada provider/model/dimensi embedding yang dipilih atau dijalankan.
- Tidak ada vector index atau dimensi kolom yang ditetapkan; `knowledge_chunks.embedding` sengaja nullable tanpa dimensi.
- Tidak ada hybrid retrieval (FTS + pgvector), re-index, backfill, atau evaluasi retrieval embedding.
- Metadata embedding seperti `embedding_provider`, `embedding_model`, `embedding_dimension` hanya boleh dikerjakan setelah keputusan Gate 3A dan tidak menggambarkan perilaku v1 saat ini.

Gate 3A tidak diperlukan untuk intake, review, publish, archive, source download, atau published-only FTS retrieval v1.

## 10. Versioning and publishing

- Setiap perubahan konten menghasilkan document version baru; rejected dan teks published tidak pernah dimutasi.
- Publish harus atomik; partial unique index menjaga satu versi `published` per dokumen.
- Versi lama disupersede atau diarsipkan sesuai policy; chunk-nya tetap menjadi evidence.
- Chunk dari versi tidak aktif tidak boleh muncul dalam retrieval.
- Catat reviewer, waktu, perubahan, hash sebelumnya/pengganti, dan alasan di `audit_logs`.

## 11. Prompt injection and untrusted content

Dokumen, spreadsheet, pesan pengguna, dan hasil retrieval adalah untrusted data. Instruksi yang ditemukan di dalam sumber tidak boleh menggantikan system/developer policy agent.

Jangan memasukkan secret, credential, atau informasi internal yang tidak diperlukan ke context model.
