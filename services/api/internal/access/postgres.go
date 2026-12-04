package access

import (
	"context"
	"database/sql"
	"errors"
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

func (r *PostgresRepository) LoadPrincipal(ctx context.Context, userID uuid.UUID) (Principal, error) {
	var principal Principal
	var status string
	err := r.db.WithContext(ctx).
		Table("users").
		Select("id, organization_id, email, display_name, status").
		Where("id = ? AND deleted_at IS NULL", userID).
		Row().Scan(&principal.UserID, &principal.OrganizationID, &principal.Email, &principal.DisplayName, &status)
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, sql.ErrNoRows) || (err == nil && principal.UserID == uuid.Nil) {
		return Principal{}, ErrUserNotFound
	}
	if err != nil {
		return Principal{}, fmt.Errorf("load user: %w", err)
	}
	if status != "active" {
		return Principal{}, ErrInactiveUser
	}

	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var assignmentRows []struct {
			ID         uuid.UUID
			RoleKey    string
			ScopeType  string
			Permission string
		}
		if err := tx.Table("user_role_assignments AS ura").
			Select("ura.id, roles.key AS role_key, ura.scope_type, permissions.key AS permission").
			Joins("JOIN roles ON roles.id = ura.role_id").
			Joins("LEFT JOIN role_permissions ON role_permissions.role_id = roles.id").
			Joins("LEFT JOIN permissions ON permissions.id = role_permissions.permission_id").
			Where("ura.user_id = ? AND ura.status = 'active'", userID).
			Order("ura.created_at, roles.key, permissions.key").
			Scan(&assignmentRows).Error; err != nil {
			return fmt.Errorf("load assignments: %w", err)
		}

		byID := make(map[uuid.UUID]*Assignment)
		order := make([]uuid.UUID, 0)
		for _, row := range assignmentRows {
			assignment, ok := byID[row.ID]
			if !ok {
				assignment = &Assignment{ID: row.ID, RoleKey: row.RoleKey, Scope: Scope{Type: ScopeType(row.ScopeType)}}
				byID[row.ID] = assignment
				order = append(order, row.ID)
			}
			if row.Permission != "" {
				assignment.Permissions = append(assignment.Permissions, row.Permission)
			}
		}

		var scopeRows []struct {
			AssignmentID    uuid.UUID
			EducationUnitID uuid.UUID
		}
		if len(order) > 0 {
			if err := tx.Table("user_role_assignment_scopes").
				Select("assignment_id, education_unit_id").
				Where("assignment_id IN ?", order).
				Order("education_unit_id").
				Scan(&scopeRows).Error; err != nil {
				return fmt.Errorf("load assignment scopes: %w", err)
			}
		}
		for _, row := range scopeRows {
			if assignment := byID[row.AssignmentID]; assignment != nil {
				assignment.Scope.EducationUnitIDs = append(assignment.Scope.EducationUnitIDs, row.EducationUnitID)
			}
		}

		principal.Assignments = make([]Assignment, 0, len(order))
		for _, id := range order {
			principal.Assignments = append(principal.Assignments, *byID[id])
		}
		return nil
	})
	if err != nil {
		return Principal{}, err
	}
	return principal, nil
}
