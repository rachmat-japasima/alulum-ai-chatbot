package deadletter

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	QueueInbound = "inbound"
	QueueOutbox  = "outbox"
	QueueAll     = "all"

	StatusDeadLettered = "dead_lettered"

	OutboxErrorAmbiguous      = "DELIVERY_AMBIGUOUS"
	OutboxErrorRetryable      = "DELIVERY_RETRYABLE"
	OutboxErrorRetryExhausted = "DELIVERY_RETRY_EXHAUSTED"

	AuditAction = "whatsapp.dead_letter.requeue"

	PolicyAllowed = "ALLOWED"
)

var codePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,79}$`)

// RequeuePolicy is the classifier an operator sees before requeueing a row.
// It is intentionally explicit so the CLI never guesses on a dead-letter row.
type RequeuePolicy struct {
	Allowed bool   `json:"allowed"`
	Code    string `json:"code"`
	Reason  string `json:"reason"`
}

func inboundPolicy(status, handlingMode string) RequeuePolicy {
	switch status {
	case StatusDeadLettered:
		if handlingMode != "ai" {
			return RequeuePolicy{
				Allowed: false,
				Code:    "INBOUND_HUMAN_MODE_REQUIRES_OWNER_RESOLUTION",
				Reason:  "conversation handling_mode is " + handlingMode + "; requeued inbound jobs in non-ai mode are immediately skipped as HUMAN_MODE and become migration-000016 rollback blockers; use an owner-approved forward-fix plan",
			}
		}
		return RequeuePolicy{
			Allowed: true,
			Code:    PolicyAllowed,
			Reason:  "dead-lettered inbound job in ai handling mode may be explicitly requeued; attempts reset, prior lease fenced, message returned to queued",
		}
	case "skipped":
		return RequeuePolicy{
			Allowed: false,
			Code:    "SKIPPED_REQUIRES_OWNER_RESOLUTION",
			Reason:  "skipped rows are retained migration-000016 rollback blockers; this tool refuses to requeue them; use an owner-approved forward-fix plan",
		}
	case "cancelled":
		return RequeuePolicy{
			Allowed: false,
			Code:    "CANCELLED_REQUIRES_OWNER_RESOLUTION",
			Reason:  "cancelled rows record human-takeover fencing and are retained migration-000016 rollback blockers; use an owner-approved forward-fix plan",
		}
	default:
		return RequeuePolicy{
			Allowed: false,
			Code:    "NOT_DEAD_LETTERED",
			Reason:  "only dead_lettered rows may be requeued; current status is " + status,
		}
	}
}

func outboxPolicy(status string, lastErrorCode, senderType, handlingMode string, conversationRevision int64, runRevision *int64) RequeuePolicy {
	if status == "cancelled" {
		return RequeuePolicy{
			Allowed: false,
			Code:    "CANCELLED_REQUIRES_OWNER_RESOLUTION",
			Reason:  "cancelled outbox rows are retained migration-000016 rollback blockers; use an owner-approved forward-fix plan",
		}
	}
	if status != StatusDeadLettered {
		return RequeuePolicy{
			Allowed: false,
			Code:    "NOT_DEAD_LETTERED",
			Reason:  "only dead_lettered rows may be requeued; current status is " + status,
		}
	}
	switch lastErrorCode {
	case OutboxErrorAmbiguous:
		return RequeuePolicy{
			Allowed: false,
			Code:    "AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL",
			Reason:  "delivery outcome is ambiguous; automatic and single-operator resend are refused to avoid duplicate WhatsApp sends; requires owner/operator dual control and manual provider verification",
		}
	case OutboxErrorRetryable, OutboxErrorRetryExhausted:
		if senderType == "agent" && (handlingMode != "ai" || runRevision == nil || *runRevision != conversationRevision) {
			return RequeuePolicy{
				Allowed: false,
				Code:    "OUTBOX_AGENT_FENCED_REQUIRES_OWNER_RESOLUTION",
				Reason:  "agent-sender outbox row is not requeue-safe (handling_mode=" + handlingMode + ", conversation handling_revision=" + strconv.FormatInt(conversationRevision, 10) + ", linked agent_run handling_revision is missing or stale); requeued rows could be cancelled by dispatcher fencing and become migration-000016 rollback blockers; use an owner-approved forward-fix plan",
			}
		}
		return RequeuePolicy{
			Allowed: true,
			Code:    PolicyAllowed,
			Reason:  "retryable outbox failure exhausted retries without ambiguous delivery and dispatcher fencing will not cancel it; explicit requeue returns the row to pending with attempts reset",
		}
	default:
		return RequeuePolicy{
			Allowed: false,
			Code:    "UNCLASSIFIED_OUTBOX_ERROR",
			Reason:  "outbox dead-letter error code is missing or not classified as safe to retry; fail closed and require owner review",
		}
	}
}

// normalizeCode exposes only stable uppercase error/skip codes. Anything else
// is collapsed so free-form legacy text can never leak through operator JSON.
func normalizeCode(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}
	if !codePattern.MatchString(trimmed) {
		unknown := "UNCLASSIFIED"
		return &unknown
	}
	return &trimmed
}

func validateActor(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", newValidationError("actor is required (--actor)")
	}
	if utf8.RuneCountInString(value) > 200 {
		return "", newValidationError("actor must be at most 200 characters")
	}
	if hasControl(value) {
		return "", newValidationError("actor must not contain control characters")
	}
	return value, nil
}

func validateReason(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", newValidationError("reason is required (--reason)")
	}
	if utf8.RuneCountInString(value) > 2000 {
		return "", newValidationError("reason must be at most 2000 characters")
	}
	if hasControl(value) {
		return "", newValidationError("reason must not contain control characters")
	}
	return value, nil
}

func hasControl(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func validInboundStatus(status string) bool {
	switch status {
	case "queued", "leased", "succeeded", "failed", StatusDeadLettered, "skipped", "cancelled":
		return true
	default:
		return false
	}
}

func validOutboxStatus(status string) bool {
	switch status {
	case "pending", "processing", "sent", "failed", StatusDeadLettered, "cancelled":
		return true
	default:
		return false
	}
}
