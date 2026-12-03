# 06 — Knowledge Management & RAG

## 1. Tujuan

Knowledge base menjadi sumber resmi bagi jawaban AI. Dokumen tidak boleh langsung digunakan hanya karena berhasil diunggah.

## 2. Supported file formats (MVP)

- PDF
- DOCX
- XLSX
- CSV
- JPG
- PNG
- WEBP

Format tambahan memerlukan keputusan dan pengujian terpisah.

## 3. Document lifecycle

```text
Uploaded
   |
Processing
   |
Pending Review
   |---- Rejected / Needs Correction
   |
Approved
   |
Published
   |
Archived / Superseded
```

Status final dan transisi harus ditegakkan backend. Hanya versi Published yang boleh menjadi sumber retrieval.

## 4. Ingestion pipeline

1. Admin upload file.
2. Go membuat document record dan upload object ke R2.
3. Job ingestion dimasukkan ke queue.
4. Worker mengekstrak teks/tabel atau memanggil OCR/Vision.
5. Sistem menyimpan extraction result dan metadata.
6. Admin memeriksa hasil OCR/extraction.
7. Reviewer menyetujui atau meminta perbaikan.
8. Sistem membuat chunks dan embeddings.
9. Versi dipublikasikan secara atomik.
10. Retrieval hanya mengambil chunks dari versi Published dan masih berlaku.

## 5. Metadata

Minimal metadata:
- `education_unit_id` atau scope yang sesuai.
- `category`.
- `academic_year` bila relevan.
- `valid_from`.
- `valid_until`.
- `language`.
- `document_status`.
- `version_number`.
- `source_file_id`.
- `embedding_provider`.
- `embedding_model`.
- `embedding_dimension`.

## 6. Retrieval pipeline

1. Normalize question.
2. Detect intent dan unit context.
3. Resolve ambiguity.
4. Apply authorization/scope and metadata filters.
5. Hybrid retrieval: PostgreSQL full-text + pgvector.
6. Retrieve structured data separately when appropriate.
7. Rerank/evaluate relevance.
8. Check evidence sufficiency and contradiction.
9. Generate grounded answer.
10. Validate answer and attach evidence references.

Similarity score bukan probabilitas kebenaran.

## 7. Structured tables

Jangan membuat physical SQL table secara dinamis untuk setiap tabel yang diunggah admin.

Gunakan metadata schema dan row storage yang terkontrol, misalnya:
- `knowledge_tables`
- `knowledge_table_columns`
- `knowledge_table_rows`

Atau model JSONB tervalidasi dengan query builder terbatas.

Pertanyaan yang meminta angka, daftar, atau nilai tabel sebaiknya memakai structured retrieval, bukan hanya vector search.

## 8. Versioning and publishing

- Setiap perubahan konten menghasilkan document version baru.
- Publish harus atomik.
- Versi lama disupersede/diarsipkan sesuai policy.
- Chunks dari versi yang tidak aktif tidak boleh muncul dalam retrieval.
- Catat reviewer, waktu, perubahan, dan alasan.
- Simpan model embedding dan dimensinya.
- Perubahan embedding model memerlukan strategi re-index.

## 9. OCR review

OCR dapat salah membaca angka, nama, tanggal, tabel, dan kolom. Karena itu:
- OCR result ditampilkan kepada reviewer.
- Reviewer dapat mengoreksi extraction sebelum publish.
- Untuk tabel penting, sediakan preview row/column.
- Jangan menganggap OCR confidence sebagai jaminan akurasi.
- Simpan original file dan extracted representation.

## 10. Prompt injection and untrusted content

Dokumen, spreadsheet, pesan pengguna, dan hasil retrieval adalah untrusted data. Instruksi yang ditemukan di dalam sumber tidak boleh menggantikan system/developer policy agent.

Jangan memasukkan secret, credential, atau informasi internal yang tidak diperlukan ke context model.
