package conversations

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
)

type fakeAdminStore struct {
	Store
	listParams   AdminListParams
	listResult   []AdminConversationSummary
	listTotal    int64
	detail       AdminConversationDetail
	messages     []AdminMessage
	messageTotal int64
	handling     ConversationHandling
	unit         ConversationUnitAssignment
	reply        AdminMessage
	err          error
	lastMutation HandlingMutationParams
	lastAssign   AssignUnitParams
	lastReply    StaffReplyParams
}

func (s *fakeAdminStore) ListAdminConversations(_ context.Context, _ access.Principal, params AdminListParams, _, _ int) ([]AdminConversationSummary, int64, error) {
	s.listParams = params
	return s.listResult, s.listTotal, s.err
}

func (s *fakeAdminStore) GetAdminConversation(context.Context, access.Principal, uuid.UUID) (AdminConversationDetail, error) {
	return s.detail, s.err
}

func (s *fakeAdminStore) ListAdminAssignees(context.Context, access.Principal, *uuid.UUID) ([]UserRef, error) {
	return nil, s.err
}

func (s *fakeAdminStore) ListAdminMessages(context.Context, access.Principal, uuid.UUID, int, int) ([]AdminMessage, int64, error) {
	return s.messages, s.messageTotal, s.err
}

func (s *fakeAdminStore) TakeoverConversation(_ context.Context, _ access.Principal, params HandlingMutationParams, _ *audit.Service) (ConversationHandling, error) {
	s.lastMutation = params
	return s.handling, s.err
}

func (s *fakeAdminStore) ReassignConversation(_ context.Context, _ access.Principal, params HandlingMutationParams, _ *audit.Service) (ConversationHandling, error) {
	s.lastMutation = params
	return s.handling, s.err
}

func (s *fakeAdminStore) ReturnConversationToAI(_ context.Context, _ access.Principal, params HandlingMutationParams, _ *audit.Service) (ConversationHandling, error) {
	s.lastMutation = params
	return s.handling, s.err
}

func (s *fakeAdminStore) AssignConversationUnit(_ context.Context, _ access.Principal, params AssignUnitParams, _ *audit.Service) (ConversationUnitAssignment, error) {
	s.lastAssign = params
	return s.unit, s.err
}

func (s *fakeAdminStore) StaffReplyConversation(_ context.Context, _ access.Principal, params StaffReplyParams, _ *audit.Service) (AdminMessage, error) {
	s.lastReply = params
	return s.reply, s.err
}

func adminPrincipal(permissions ...string) access.Principal {
	return access.Principal{
		UserID:         uuid.New(),
		OrganizationID: uuid.New(),
		Assignments: []access.Assignment{{
			RoleKey:     "administrator",
			Scope:       access.Scope{Type: access.ScopeSystem},
			Permissions: permissions,
		}},
	}
}

func TestAdminServiceRequiresPermissionsAndValidates(t *testing.T) {
	ctx := context.Background()
	store := &fakeAdminStore{}
	service := NewService(store, nil, time.Second)
	conversationID := uuid.New()

	if _, _, err := service.ListAdmin(ctx, access.Principal{}, AdminListParams{}, 50, 0); !errors.Is(err, ErrForbidden) {
		t.Fatalf("list without permission = %v, want forbidden", err)
	}
	if _, err := service.GetAdmin(ctx, access.Principal{}, conversationID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("get without permission = %v, want forbidden", err)
	}
	if _, _, err := service.AdminMessages(ctx, access.Principal{}, conversationID, 50, 0); !errors.Is(err, ErrForbidden) {
		t.Fatalf("messages without permission = %v, want forbidden", err)
	}
	if _, err := service.Takeover(ctx, access.Principal{}, conversationID, 1, nil, "key"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("takeover without permission = %v, want forbidden", err)
	}
	if _, err := service.Reassign(ctx, access.Principal{}, conversationID, 1, uuid.New(), "key"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("reassign without permission = %v, want forbidden", err)
	}
	if _, err := service.ReturnToAI(ctx, access.Principal{}, conversationID, 1, "key"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("return without permission = %v, want forbidden", err)
	}
	if _, err := service.AssignUnit(ctx, access.Principal{}, conversationID, 1, uuid.New(), "key"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("assign unit without permission = %v, want forbidden", err)
	}
	if _, err := service.StaffReply(ctx, access.Principal{}, conversationID, "hi", "key"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("reply without permission = %v, want forbidden", err)
	}

	principal := adminPrincipal(PermissionAdminRead, PermissionTakeover, PermissionReassign, PermissionReturnToAI, PermissionAssignUnit, PermissionAdminReply)
	for _, key := range []string{"", "bad key", strings.Repeat("a", 129)} {
		if _, err := service.Takeover(ctx, principal, conversationID, 1, nil, key); !errors.Is(err, ErrInvalidIdempotencyKey) {
			t.Fatalf("takeover key %q = %v, want invalid key", key, err)
		}
		if _, err := service.Reassign(ctx, principal, conversationID, 1, uuid.New(), key); !errors.Is(err, ErrInvalidIdempotencyKey) {
			t.Fatalf("reassign key %q = %v, want invalid key", key, err)
		}
		if _, err := service.ReturnToAI(ctx, principal, conversationID, 1, key); !errors.Is(err, ErrInvalidIdempotencyKey) {
			t.Fatalf("return key %q = %v, want invalid key", key, err)
		}
		if _, err := service.AssignUnit(ctx, principal, conversationID, 1, uuid.New(), key); !errors.Is(err, ErrInvalidIdempotencyKey) {
			t.Fatalf("assign unit key %q = %v, want invalid key", key, err)
		}
		if _, err := service.StaffReply(ctx, principal, conversationID, "hi", key); !errors.Is(err, ErrInvalidIdempotencyKey) {
			t.Fatalf("reply key %q = %v, want invalid key", key, err)
		}
	}
	if _, err := service.Takeover(ctx, principal, conversationID, 0, nil, "key"); !errors.Is(err, ErrValidation) {
		t.Fatalf("takeover revision 0 = %v, want validation", err)
	}
	if _, err := service.Reassign(ctx, principal, conversationID, 1, uuid.Nil, "key"); !errors.Is(err, ErrValidation) {
		t.Fatalf("reassign nil assignee = %v, want validation", err)
	}
	if _, err := service.ReturnToAI(ctx, principal, conversationID, 0, "key"); !errors.Is(err, ErrValidation) {
		t.Fatalf("return revision 0 = %v, want validation", err)
	}
	if _, err := service.AssignUnit(ctx, principal, conversationID, 1, uuid.Nil, "key"); !errors.Is(err, ErrValidation) {
		t.Fatalf("assign unit nil unit = %v, want validation", err)
	}
	if _, err := service.StaffReply(ctx, principal, conversationID, "   ", "key"); !errors.Is(err, ErrValidation) {
		t.Fatalf("blank reply = %v, want validation", err)
	}
	if _, err := service.StaffReply(ctx, principal, conversationID, strings.Repeat("a", 20001), "key"); !errors.Is(err, ErrValidation) {
		t.Fatalf("overlong reply = %v, want validation", err)
	}
}

func TestAdminServiceDefaultsTakeoverAssigneeAndFingerprintsRequest(t *testing.T) {
	ctx := context.Background()
	store := &fakeAdminStore{}
	service := NewService(store, nil, time.Second)
	principal := adminPrincipal(PermissionTakeover, PermissionReassign, PermissionAdminReply)
	conversationID := uuid.New()

	if _, err := service.Takeover(ctx, principal, conversationID, 1, nil, "key-1"); err != nil {
		t.Fatal(err)
	}
	if store.lastMutation.AssigneeUserID == nil || *store.lastMutation.AssigneeUserID != principal.UserID {
		t.Fatalf("takeover default assignee = %v, want caller %s", store.lastMutation.AssigneeUserID, principal.UserID)
	}
	fingerprint := store.lastMutation.RequestFingerprint
	if _, err := service.Takeover(ctx, principal, conversationID, 1, nil, "key-1"); err != nil {
		t.Fatal(err)
	}
	if store.lastMutation.RequestFingerprint != fingerprint {
		t.Fatal("same takeover request must produce the same fingerprint")
	}
	if _, err := service.Takeover(ctx, principal, conversationID, 2, nil, "key-1"); err != nil {
		t.Fatal(err)
	}
	if store.lastMutation.RequestFingerprint == fingerprint {
		t.Fatal("different expected revision must change the fingerprint")
	}
	for _, candidate := range []string{"key-1", "key.2", "key_3", "A-b_9.z"} {
		if !validAdminIdempotencyKey(candidate) {
			t.Fatalf("key %q should be valid", candidate)
		}
	}
	if validAdminIdempotencyKey("bad:key") || validAdminIdempotencyKey("") {
		t.Fatal("invalid admin keys accepted")
	}

	if _, err := service.StaffReply(ctx, principal, conversationID, "  Halo  ", "reply-1"); err != nil {
		t.Fatal(err)
	}
	if store.lastReply.Message != "Halo" {
		t.Fatalf("staff reply was not trimmed: %q", store.lastReply.Message)
	}
}

func TestAdminServiceAuthorizesUnitFiltersAndAssignUnitScope(t *testing.T) {
	ctx := context.Background()
	unitA, unitB := uuid.New(), uuid.New()
	principal := access.Principal{UserID: uuid.New(), Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeSelectedUnits, EducationUnitIDs: []uuid.UUID{unitA}},
		Permissions: []string{PermissionAdminRead, PermissionAssignUnit},
	}}}
	store := &fakeAdminStore{}
	service := NewService(store, nil, time.Second)

	if _, _, err := service.ListAdmin(ctx, principal, AdminListParams{Unit: &unitB}, 50, 0); !errors.Is(err, ErrForbidden) {
		t.Fatalf("out-of-scope unit filter = %v, want forbidden", err)
	}
	if _, err := service.AssignUnit(ctx, principal, uuid.New(), 1, unitA, "key"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unit-scoped assign unit = %v, want forbidden", err)
	}
	if _, _, err := service.ListAdmin(ctx, principal, AdminListParams{Unit: &unitA}, 50, 0); err != nil {
		t.Fatalf("in-scope unit filter failed: %v", err)
	}
	if store.listParams.Unit == nil || *store.listParams.Unit != unitA {
		t.Fatalf("list filter not passed through: %+v", store.listParams)
	}
}
