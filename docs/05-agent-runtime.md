# 05 — Agent Runtime: Google ADK Python

## 1. Purpose

Google ADK Python menjadi dedicated AI execution service. Service ini bertanggung jawab atas agent lifecycle, reasoning, orchestration, tool calling, dan future multi-agent coordination.

## 2. MVP strategy

MVP hanya mengimplementasikan satu `CustomerServiceAgent`.

Arsitektur harus menyediakan:
- Agent interface/registry.
- Agent configuration.
- Tool registry.
- Execution ID.
- Conversation ID mapping.
- Provider abstraction.
- Event contract.
- Timeout/cancellation.
- Execution logging.

Jangan mengimplementasikan banyak specialist agents hanya karena struktur sudah disiapkan.

## 3. Future agent examples

- Customer Service Agent.
- Admission Agent.
- Academic Agent.
- Finance Agent.
- General Information Agent.

Agent boundaries sebaiknya berdasarkan capability/workflow, bukan harus satu agent per education unit atau per department.

## 4. Responsibility boundary

ADK boleh:
- Memahami intent.
- Memilih agent/tool yang tersedia.
- Meminta data melalui tools.
- Menyusun jawaban berdasarkan evidence.
- Mengelola state eksekusi agent.

ADK tidak boleh:
- Memiliki akses database produksi tanpa batas.
- Mengubah transaksi bisnis secara langsung.
- Mengabaikan permission/scope Go.
- Mengirim pesan WhatsApp langsung dengan melewati Go.
- Menjadi source of truth untuk user, conversation, atau message.
- Mengakses secret aplikasi yang tidak diperlukan.

## 5. Tool design

Tools harus memiliki input/output schema yang ketat dan tujuan yang spesifik.

Contoh tools:
- `search_knowledge`
- `get_education_unit_info`
- `get_unit_fallback_contact`
- `get_admission_information`
- `get_academic_calendar`

Tool yang mengubah data bisnis harus:
- Memanggil Go API.
- Memiliki permission khusus.
- Memvalidasi scope.
- Memiliki idempotency key bila operasi dapat diulang.
- Menghasilkan audit log.
- Menggunakan human approval bila risikonya membutuhkan.

## 6. Execution contract

Request minimal:
- `request_id`
- `conversation_id`
- `channel`
- `user_message`
- `locale`
- `context`
- `allowed_scope`
- `trace_id`

Jangan mempercayai `allowed_scope` yang dikirim browser. Go harus menghitung dan memberikan scope yang telah divalidasi.

Response/event minimal:
- `run_id`
- `event_type`
- `agent_id`
- `status`
- `content` atau structured payload
- `tool_name` bila relevan
- `citations`/evidence references
- `error_code` bila gagal
- timestamp

## 7. Session and memory

- Conversation history aplikasi disimpan oleh Go/PostgreSQL.
- ADK session ID dipetakan ke conversation ID.
- Session ADK dapat menyimpan state eksekusi yang dibutuhkan agent.
- Long-term memory harus memiliki policy, consent, scope, retention, dan audit.
- Jangan menyimpan informasi sensitif hanya karena model menganggapnya berguna.
- Redis bukan satu-satunya penyimpanan conversation/session yang penting.

## 8. Streaming

ADK event diterjemahkan oleh Go ke event contract frontend. Browser tidak terhubung langsung ke ADK.

Event yang dapat ditampilkan:
- run started
- agent status
- tool started/completed
- safe progress update
- message delta
- message completed
- error/fallback

Jangan menampilkan private chain-of-thought. Tampilkan status dan ringkasan aktivitas yang aman.

## 9. Provider compatibility validation

Sebelum production, prototype DeepSeek dengan ADK harus menguji:
- Basic text generation.
- Tool/function calling.
- Streaming.
- Structured output.
- Error handling.
- Timeout.
- Provider fallback.
- Multi-turn session.
- Token usage reporting.

Jangan mengasumsikan semua fitur model provider kompatibel hanya karena API menyerupai OpenAI API.
