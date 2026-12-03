# ADR-006 — Flexible RBAC dan Scope

- Status: Accepted
- Date: 2026-12-03

## Context

Admin dapat membutuhkan akses ke satu, beberapa, atau seluruh education units. Akses seluruh unit tidak selalu berarti akses konfigurasi sistem.

## Decision

Pisahkan role, permission, dan scope. User dapat memiliki multiple role assignments dengan scope masing-masing.

## Consequences

- Scope types: system, all_units, selected_units, unit.
- Selected units disimpan melalui relational table.
- Backend melakukan enforcement.
- All-units access tidak otomatis memberikan system administration permissions.
- Perubahan assignment diaudit.
