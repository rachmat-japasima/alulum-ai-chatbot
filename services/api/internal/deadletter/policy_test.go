package deadletter

import "testing"

func stringPtr(value string) *string { return &value }

func TestInboundPolicy(t *testing.T) {
	allowed := inboundPolicy(StatusDeadLettered)
	if !allowed.Allowed || allowed.Code != PolicyAllowed {
		t.Fatalf("dead_lettered policy = %+v", allowed)
	}
	cases := map[string]string{
		"skipped":   "SKIPPED_REQUIRES_OWNER_RESOLUTION",
		"cancelled": "CANCELLED_REQUIRES_OWNER_RESOLUTION",
		"failed":    "NOT_DEAD_LETTERED",
		"queued":    "NOT_DEAD_LETTERED",
		"leased":    "NOT_DEAD_LETTERED",
		"succeeded": "NOT_DEAD_LETTERED",
	}
	for status, code := range cases {
		policy := inboundPolicy(status)
		if policy.Allowed || policy.Code != code || policy.Reason == "" {
			t.Fatalf("inbound policy(%q) = %+v", status, policy)
		}
	}
}

func TestOutboxPolicy(t *testing.T) {
	for _, code := range []string{OutboxErrorRetryable, OutboxErrorRetryExhausted} {
		policy := outboxPolicy(StatusDeadLettered, code)
		if !policy.Allowed || policy.Code != PolicyAllowed {
			t.Fatalf("outbox policy(%s) = %+v", code, policy)
		}
	}
	ambiguous := outboxPolicy(StatusDeadLettered, OutboxErrorAmbiguous)
	if ambiguous.Allowed || ambiguous.Code != "AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL" {
		t.Fatalf("ambiguous policy = %+v", ambiguous)
	}
	unknown := outboxPolicy(StatusDeadLettered, "UNCLASSIFIED")
	if unknown.Allowed || unknown.Code != "UNCLASSIFIED_OUTBOX_ERROR" {
		t.Fatalf("unknown policy = %+v", unknown)
	}
	cancelled := outboxPolicy("cancelled", "")
	if cancelled.Allowed || cancelled.Code != "CANCELLED_REQUIRES_OWNER_RESOLUTION" {
		t.Fatalf("cancelled policy = %+v", cancelled)
	}
	failed := outboxPolicy("failed", "")
	if failed.Allowed || failed.Code != "NOT_DEAD_LETTERED" {
		t.Fatalf("failed policy = %+v", failed)
	}
}

func TestNormalizeCode(t *testing.T) {
	if got := normalizeCode(nil); got != nil {
		t.Fatalf("nil code = %v", *got)
	}
	if got := normalizeCode(stringPtr("  DELIVERY_AMBIGUOUS ")); got == nil || *got != "DELIVERY_AMBIGUOUS" {
		t.Fatalf("valid code = %v", got)
	}
	if got := normalizeCode(stringPtr("secret message content")); got == nil || *got != "UNCLASSIFIED" {
		t.Fatalf("unsafe code = %v", got)
	}
}

func TestValidation(t *testing.T) {
	if _, err := validateActor(" "); err == nil {
		t.Fatal("blank actor accepted")
	}
	if _, err := validateReason("line\nbreak"); err == nil {
		t.Fatal("control char reason accepted")
	}
	if actor, err := validateActor(" operator-1 "); err != nil || actor != "operator-1" {
		t.Fatalf("actor = %q err=%v", actor, err)
	}
	if reason, err := validateReason(" confirmed safe retry "); err != nil || reason != "confirmed safe retry" {
		t.Fatalf("reason = %q err=%v", reason, err)
	}
}
