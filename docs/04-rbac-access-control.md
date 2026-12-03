# 04 — RBAC & Scope-Based Access Control

## 1. Tujuan

Menyediakan akses fleksibel. Admin dapat mengakses satu unit, beberapa unit, atau seluruh unit tanpa harus membuat role terpisah untuk setiap kombinasi.

## 2. Model authorization

Authorization terdiri dari tiga dimensi:

- **Role:** kumpulan tanggung jawab/permission.
- **Permission:** tindakan yang boleh dilakukan.
- **Scope:** resource atau unit tempat permission berlaku.

Role tidak boleh menyiratkan scope tertentu secara otomatis.

## 3. Contoh roles

Role berikut adalah contoh awal, bukan daftar final:

| Role | Contoh kemampuan |
|---|---|
| Super Admin | System-wide administration |
| Platform Admin | Mengelola user/configuration sesuai permission |
| Unit Admin | Mengelola operasi unit dalam scope |
| Knowledge Editor | Membuat dan mengubah draft knowledge |
| Knowledge Reviewer | Review/approve/publish knowledge |
| Conversation Viewer | Melihat conversation dalam scope |
| Auditor | Membaca audit/report sesuai scope |

Satu user dapat memiliki beberapa role assignments.

## 4. Scope types

- `system`: resource sistem tertentu.
- `all_units`: semua education units.
- `selected_units`: kumpulan unit yang dipilih.
- `unit`: satu education unit tertentu.

Untuk `selected_units`, gunakan tabel relasi, bukan string CSV.

## 5. Suggested data model

```text
users
roles
permissions
role_permissions
user_role_assignments
user_role_assignment_scopes
education_units
departments
```

Contoh kolom:
- `user_role_assignments`: id, user_id, role_id, scope_type, status, created_by, created_at.
- `user_role_assignment_scopes`: assignment_id, education_unit_id.
- `role_permissions`: role_id, permission_id.

## 6. Permission naming

Gunakan permission berbasis resource dan action, misalnya:
- `users.read`
- `users.manage`
- `roles.manage`
- `knowledge.read`
- `knowledge.create`
- `knowledge.review`
- `knowledge.publish`
- `conversations.read`
- `conversations.reply`
- `settings.manage`
- `audit.read`

## 7. Important rules

- Admin dengan `all_units` tidak otomatis memiliki `settings.manage` atau `users.manage`.
- Super Admin adalah kombinasi permission sistem yang eksplisit, bukan sekadar user dengan akses semua unit.
- Backend wajib mengecek permission dan scope untuk setiap request.
- UI hanya menyembunyikan tindakan yang tidak diizinkan; UI bukan security boundary.
- Agent tools harus menerapkan authorization di Go.
- Perubahan role, permission, dan scope harus diaudit.
- Hindari privilege escalation melalui update request yang mengirim `scope_id` sendiri.

## 8. Authorization algorithm

1. Authenticate user.
2. Load active role assignments.
3. Resolve permissions.
4. Resolve applicable scopes.
5. Check requested action.
6. Check resource belongs to permitted scope.
7. Deny by default.
8. Write audit event for sensitive changes.

## 9. Open decisions

- Matriks permission final.
- Apakah role custom dapat dibuat oleh Super Admin.
- Apakah akses lintas unit dapat dibatasi per kategori knowledge.
- Apakah reviewer dapat menyetujui dokumen yang dibuat sendiri.
- Kebijakan delegasi akses sementara.
