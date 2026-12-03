# 15 — Dashboard and Frontend Specification

## 1. Frontend principles

- Next.js App Router + TypeScript.
- Vercel AI SDK UI for chat interaction, streaming, and interactive message parts.
- Frontend talks to Go API only.
- Server-side authorization is authoritative; UI visibility is only a usability feature.
- Design responsive layouts for desktop-first administration and mobile access.
- Use accessible forms, keyboard navigation, clear loading/error/empty states.

## 2. Navigation structure

Suggested primary navigation:

1. Overview
2. Conversations
3. Knowledge Base
4. Education Units
5. Contacts & Fallback
6. Users & Access
7. AI & Integrations
8. System Activity

Only show navigation items permitted for the signed-in user.

## 3. Overview

Show:
- WhatsApp connection status.
- API, agent runtime, database, and queue health.
- Recent conversations.
- Message volume and delivery status.
- Knowledge ingestion jobs requiring attention.
- AI usage and estimated cost where provider data is available.
- Recent audit/security events for authorized administrators.

Avoid presenting unverified or estimated figures as exact values.

## 4. Conversations

List view:
- Contact display name/phone with privacy-aware formatting.
- Last message and timestamp.
- Channel.
- Conversation status.
- Detected education unit.
- Assigned department (if used).
- Active agent and execution status.

Detail view:
- Chronological message history.
- Delivery status.
- Source references used for answers.
- Safe agent activity timeline.
- Conversation metadata and clarification state.
- Admin notes or handover state only if included in approved scope.

Do not display private model reasoning.

## 5. Knowledge Base

Document lifecycle UI:
- Upload.
- Processing.
- Pending review.
- Approved/published.
- Failed.
- Archived.

Document detail:
- Original file preview/download based on permission.
- Extracted text and table preview.
- OCR confidence/warnings when provided.
- Unit, category, academic year, valid-from, valid-until metadata.
- Version history.
- Reviewer, approval, and publication timestamps.
- Reprocess and archive actions subject to permission.

Publishing must be an explicit action. OCR output is not automatically trusted.

## 6. Access management

Support:
- Multiple role assignments per user.
- Role permissions.
- Scope assignment: system, all units, selected units, or one unit.
- Active/inactive user status.
- Effective-permission preview.
- Audit history for changes.

Important distinction:
- `all_units` scope grants access across education units only for permissions included in the role.
- It does not automatically grant system settings, provider secrets, user administration, or security administration.

## 7. Education units and departments

Education units and departments are separate concepts.

Examples of education units: RA, SD, SMP, SMA.
Examples of departments: PPDB, Academic, Finance, General Administration.

The UI must not use one field to represent both.

## 8. AI and integrations

Display:
- Active LLM provider/model.
- Fallback provider configuration.
- Connection/health status.
- Usage/cost summary where available.
- WAHA connection state and webhook health.
- R2 storage configuration status without exposing credentials.

Secrets are write-only or masked after saving. Never return raw credentials to the browser.

## 9. Chat UI

- Use Vercel AI SDK UI with Go as the custom backend/stream adapter.
- Render assistant text incrementally.
- Render safe status events such as “Searching approved knowledge”.
- Render source references and structured cards only from validated API payloads.
- Support retry and clear failure states.
- Avoid exposing internal prompts, hidden reasoning, or sensitive tool output.
- Keep conversation IDs and server state authoritative.

## 10. UX states

Every major page should define:
- Loading state.
- Empty state.
- Permission denied state.
- Validation error state.
- Network/server error state.
- Partial data state.
- Success confirmation for mutations.

## 11. Accessibility and localization

- Primary interface language: Indonesian.
- Prepare copy and date/number formatting for localization.
- Use semantic HTML and accessible labels.
- Do not communicate status by color alone.
