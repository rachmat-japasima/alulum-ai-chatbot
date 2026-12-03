package access

import (
	"context"

	"github.com/google/uuid"
)

type Repository interface {
	LoadPrincipal(ctx context.Context, userID uuid.UUID) (Principal, error)
}

type Service struct {
	repository Repository
}

func NewService(repository Repository) *Service {
	return &Service{repository: repository}
}

func (s *Service) Principal(ctx context.Context, userID uuid.UUID) (Principal, error) {
	return s.repository.LoadPrincipal(ctx, userID)
}
