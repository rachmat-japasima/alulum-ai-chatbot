package deadletter

import "testing"

func stringPtr(value string) *string { return &value }

func int64Ptr(value int64) *int64 { return &value }

func TestInboundPolicy(t *testing.T) {
	allowed := inboundPolicy(StatusDeadLettered, "ai")
	if !allowed.Allowed || allowed.Code != PolicyAllowed {
		t.Fatalf("dead_lettered policy = %+v", allowed)
	}
	human := inboundPolicy(StatusDeadLettered, "human")
	if human.Allowed || human.Code != "INBOUND_HUMAN_MODE_REQUIRES_OWNER_RESOLUTION" || human.Reason == "" {
		t.Fatalf("human mode inbound policy = %+v", human)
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
		policy := inboundPolicy(status, "ai")
		if policy.Allowed || policy.Code != code || policy.Reason == "" {
			t.Fatalf("inbound policy(%q) = %+v", status, policy)
		}
	}
}

func TestOutboxPolicy(t *testing.T) {
	for _, code := range []string{OutboxErrorRetryable, OutboxErrorRetryExhausted} {
		for _, sender := range []string{"agent", "admin", "contact", "system"} {
			policy := outboxPolicy(StatusDeadLettered, code, sender, "ai", 1, int64Ptr(1))
			if !policy.Allowed || policy.Code != PolicyAllowed {
				t.Fatalf("outbox policy(%s, %s) = %+v", code, sender, policy)
			}
		}
		for name, policy := range map[string]RequeuePolicy{
			"human":        outboxPolicy(StatusDeadLettered, code, "agent", "human", 1, int64Ptr(1)),
			"missing":      outboxPolicy(StatusDeadLettered, code, "agent", "ai", 1, nil),
			"stale":        outboxPolicy(StatusDeadLettered, code, "agent", "ai", 2, int64Ptr(1)),
			"human-no-run": outboxPolicy(StatusDeadLettered, code, "agent", "human", 1, nil),
		} {
			if policy.Allowed || policy.Code != "OUTBOX_AGENT_FENCED_REQUIRES_OWNER_RESOLUTION" || policy.Reason == "" {
				t.Fatalf("%s fenced outbox policy(%s) = %+v", name, code, policy)
			}
		}
		nonAgent := outboxPolicy(StatusDeadLettered, code, "admin", "human", 2, nil)
		if !nonAgent.Allowed || nonAgent.Code != PolicyAllowed {
			t.Fatalf("non-agent outbox policy = %+v", nonAgent)
		}
	}
	ambiguous := outboxPolicy(StatusDeadLettered, OutboxErrorAmbiguous, "agent", "ai", 1, int64Ptr(1))
	if ambiguous.Allowed || ambiguous.Code != "AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL" {
		t.Fatalf("ambiguous policy = %+v", ambiguous)
	}
	unknown := outboxPolicy(StatusDeadLettered, "UNCLASSIFIED", "agent", "ai", 1, int64Ptr(1))
	if unknown.Allowed || unknown.Code != "UNCLASSIFIED_OUTBOX_ERROR" {
		t.Fatalf("unknown policy = %+v", unknown)
	}
	cancelled := outboxPolicy("cancelled", "", "agent", "ai", 1, int64Ptr(1))
	if cancelled.Allowed || cancelled.Code != "CANCELLED_REQUIRES_OWNER_RESOLUTION" {
		t.Fatalf("cancelled policy = %+v", cancelled)
	}
	failed := outboxPolicy("failed", "", "agent", "ai", 1, int64Ptr(1))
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
