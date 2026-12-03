package education

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
)

const PermissionRead = "education_units.read"

var ErrForbidden = errors.New("permission denied")

type Unit struct {
	ID     uuid.UUID `json:"id"`
	Code   string    `json:"code"`
	Name   string    `json:"name"`
	Slug   string    `json:"slug"`
	Status string    `json:"status"`
}

type ListParams struct {
	Status *string
	Limit  int
	Offset int
}

type Repository interface {
	ListUnits(ctx context.Context, all bool, unitIDs []uuid.UUID, params ListParams) ([]Unit, int64, error)
}

type Service struct {
	repository Repository
}

func NewService(repository Repository) *Service {
	return &Service{repository: repository}
}

func (s *Service) ListUnits(ctx context.Context, principal access.Principal, params ListParams) ([]Unit, int64, error) {
	all, unitIDs := principal.AuthorizedUnits(PermissionRead)
	if !all && len(unitIDs) == 0 {
		return nil, 0, ErrForbidden
	}
	return s.repository.ListUnits(ctx, all, unitIDs, params)
}
