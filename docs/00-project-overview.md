# 00 — Project Overview

## 1. Visi

Al-Ulum AI-Powered Education Service Platform adalah platform layanan pendidikan yang menggabungkan kanal komunikasi, knowledge management, administrasi layanan, dan AI assistant. Modul pertama adalah WhatsApp AI Customer Service.

Platform dirancang agar dapat berkembang ke dashboard operasional dan modul pendidikan lain tanpa mengikat business backend pada framework AI tertentu.

## 2. Tujuan

- Menyediakan jawaban konsisten berdasarkan informasi resmi Al-Ulum.
- Mengurangi beban pertanyaan berulang pada admin.
- Memudahkan pengelolaan dokumen dan knowledge base.
- Menyediakan fallback ke kontak unit yang relevan ketika informasi tidak tersedia atau pertanyaan tidak dapat dijawab.
- Menyediakan fondasi untuk specialist agents dan workflow di masa depan.
- Menyediakan backend operasional yang dapat melayani fitur non-AI.

## 3. Prinsip arsitektur

1. **Platform, bukan chatbot saja.** WhatsApp AI adalah modul pertama.
2. **Go owns business logic.** Otorisasi, transaksi, aturan, dan data aplikasi dikelola Go.
3. **ADK owns agent execution.** Python menjalankan reasoning, agent orchestration, dan tool lifecycle.
4. **Frontend is replaceable.** Next.js menggunakan API yang tidak bergantung pada implementasi internal Go atau ADK.
5. **Channel-independent.** WhatsApp adalah adapter channel, bukan pusat business logic.
6. **Provider-independent.** LLM dan OCR/Vision diakses melalui provider abstraction.
7. **Knowledge governance.** Dokumen harus melalui review dan publish sebelum dapat menjadi sumber jawaban.
8. **Least privilege.** Admin dan agent hanya mendapat akses sesuai permission dan scope.
9. **Modular monolith first.** Tidak memecah semua domain menjadi microservices pada MVP.
10. **Multi-agent-ready, not multi-agent-overbuilt.** Siapkan interface dan boundary, implementasikan satu agent terlebih dahulu.

## 4. Istilah

| Istilah | Definisi |
|---|---|
| Education unit | Unit pendidikan/organisasi yang memiliki data dan knowledge sendiri |
| Department | Fungsi/departemen seperti PPDB, akademik, keuangan, administrasi |
| Scope | Batas data yang dapat diakses user atau agent |
| Agent | Komponen AI dengan tujuan dan instruksi tertentu |
| Agent runtime | Service yang menjalankan agent |
| Tool | Kapabilitas terkontrol yang dapat dipanggil agent |
| Knowledge document | Dokumen sumber yang dikelola dan dipublikasikan |
| Published version | Versi dokumen yang disetujui dan dapat dipakai retrieval |
| Conversation | Percakapan pada suatu channel |
| Human takeover | Pengalihan penanganan ke admin manusia dan return-to-AI; termasuk scope MVP sesuai keputusan owner D-03. Unified multi-channel inbox tetap di luar scope |

## 5. Unit dan departemen

Education units dan departments harus menjadi entitas berbeda.

Contoh education units dapat mencakup TK/RA, SD, SMP, SMA, yayasan, atau unit lain sesuai struktur organisasi resmi. Daftar final harus dikonfirmasi oleh owner dan dapat dikelola melalui dashboard.

Contoh departments: PPDB/SPMB, akademik, keuangan, tata usaha, fasilitas, SDM, dan layanan umum.

Satu department dapat melayani beberapa education units. Satu education unit dapat memiliki beberapa department.

## 6. Batasan awal

- Satu nomor WhatsApp untuk tahap awal.
- WAHA digunakan terlebih dahulu; integrasi WhatsApp Business Cloud API disiapkan melalui adapter.
- Satu Customer Service Agent untuk MVP.
- Multi-agent specialist, unified multi-channel inbox, dan pembayaran bukan bagian implementasi MVP kecuali ada perubahan scope tertulis. Human takeover dan return-to-AI termasuk scope MVP sesuai keputusan owner D-03.
- Admin dashboard dan knowledge management termasuk ruang lingkup MVP sesuai PRD.
