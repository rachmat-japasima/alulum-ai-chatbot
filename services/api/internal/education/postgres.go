package education

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type PostgresRepository struct {
	db *gorm.DB
}

func NewPostgresRepository(db *gorm.DB) *PostgresRepository {
	return &PostgresRepository{db: db}
}

func (r *PostgresRepository) ListUnits(ctx context.Context, all bool, unitIDs []uuid.UUID, params ListParams) ([]Unit, int64, error) {
	base := func() *gorm.DB {
		query := r.db.WithContext(ctx).Table("education_units").Where("deleted_at IS NULL")
		if !all {
			query = query.Where("id IN ?", unitIDs)
		}
		if params.Status != nil {
			query = query.Where("status = ?", *params.Status)
		}
		return query
	}

	var total int64
	if err := base().Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count education units: %w", err)
	}

	units := make([]Unit, 0)
	if err := base().
		Select("id, code, name, slug, status").
		Order("name, id").
		Limit(params.Limit).
		Offset(params.Offset).
		Scan(&units).Error; err != nil {
		return nil, 0, fmt.Errorf("list education units: %w", err)
	}
	return units, total, nil
}
