package adminusers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"gorm.io/gorm"
)

var (
	ErrForbidden                = errors.New("admin access administration is forbidden")
	ErrUserNotFound             = errors.New("user not found")
	ErrAssignmentNotFound       = errors.New("assignment not found")
	ErrInvalidRole              = errors.New("invalid role")
	ErrInvalidScope             = errors.New("invalid scope")
	ErrInvalidEducationUnit     = errors.New("invalid education unit")
	ErrEducationUnitUnavailable = errors.New("education unit unavailable")
	ErrAssignmentExists         = errors.New("assignment already exists")
	ErrSelfAssignmentForbidden  = errors.New("self assignment modification is forbidden")
	ErrLastSuperAdmin           = errors.New("the last active super admin cannot be changed")
	ErrIdempotencyKeyReused     = errors.New("idempotency key was reused with a different request")
	ErrInvalidIdempotencyKey    = errors.New("invalid idempotency key")
	ErrValidation               = errors.New("validation failed")
	ErrAuditUnavailable         = errors.New("security audit is unavailable")
	ErrUnavailable              = errors.New("staff administration is unavailable")
)

type AccessRevisionConflictError struct {
	Expected int64
	Current  int64
}

func (e *AccessRevisionConflictError) Error() string { return "access revision conflict" }

var ErrAccessRevisionConflict = errors.New("access revision conflict")

func (e *AccessRevisionConflictError) Unwrap() error { return ErrAccessRevisionConflict }

var idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

type Assignment struct {
	ID               uuid.UUID   `json:"id"`
	RoleKey          string      `json:"role_key"`
	ScopeType        string      `json:"scope_type"`
	EducationUnitIDs []uuid.UUID `json:"education_unit_ids"`
	Status           string      `json:"status"`
	Revision         int64       `json:"revision"`
	CreatedAt        time.Time   `json:"created_at"`
	UpdatedAt        time.Time   `json:"updated_at"`
}

type UserSummary struct {
	ID          uuid.UUID    `json:"id"`
	Email       string       `json:"email"`
	DisplayName string       `json:"display_name"`
	Status      string       `json:"status"`
	AuthUserID  *uuid.UUID   `json:"auth_user_id"`
	CreatedAt   time.Time    `json:"created_at"`
	UpdatedAt   time.Time    `json:"updated_at"`
	Assignments []Assignment `json:"assignments"`
}

type UserDetail struct {
	UserSummary
	EffectivePermissions []string `json:"effective_permissions"`
}

type CatalogPermission struct {
	Key         string `json:"key"`
	Resource    string `json:"resource"`
	Action      string `json:"action"`
	Description string `json:"description"`
}

type CatalogRole struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	IsSystem    bool     `json:"is_system"`
	Permissions []string `json:"permissions"`
}

type AccessCatalog struct {
	Roles       []CatalogRole       `json:"roles"`
	Permissions []CatalogPermission `json:"permissions"`
}

type UserFilter struct {
	Status string
	Role   string
	Unit   *uuid.UUID
}

type CreateAssignmentRequest struct {
	RoleKey          string
	ScopeType        string
	EducationUnitIDs []uuid.UUID
}

type UpdateAssignmentRequest struct {
	ExpectedRevision int64
	ScopeType        *string
	EducationUnitIDs *[]uuid.UUID
	Status           *string
}

type Service struct {
	db    *gorm.DB
	audit *audit.Service
}

func NewService(db *gorm.DB, auditRecorder *audit.Service) *Service {
	return &Service{db: db, audit: auditRecorder}
}

func canReadUsers(principal access.Principal) bool {
	return principal.HasSystemRole("super_admin") && principal.AllowsSystem("users.read")
}

func canManageAssignments(principal access.Principal) bool {
	return principal.HasSystemRole("super_admin") && principal.AllowsSystem("users.manage") && principal.AllowsSystem("roles.manage")
}

func (s *Service) ListUsers(ctx context.Context, principal access.Principal, filter UserFilter, limit, offset int) ([]UserSummary, int64, error) {
	if !canReadUsers(principal) {
		return nil, 0, ErrForbidden
	}
	if filter.Status != "" && filter.Status != "active" && filter.Status != "inactive" {
		return nil, 0, fmt.Errorf("%w: status must be active or inactive", ErrValidation)
	}
	if filter.Role != "" {
		var exists bool
		if err := s.db.WithContext(ctx).Raw("SELECT EXISTS (SELECT 1 FROM roles WHERE key = ?)", filter.Role).Scan(&exists).Error; err != nil {
			return nil, 0, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		if !exists {
			return nil, 0, ErrInvalidRole
		}
	}
	base := func() *gorm.DB {
		query := s.db.Table("users AS u").
			Where("u.organization_id = ? AND u.deleted_at IS NULL", principal.OrganizationID)
		if filter.Status != "" {
			query = query.Where("u.status = ?", filter.Status)
		}
		if filter.Role != "" {
			query = query.Where(`EXISTS (
				SELECT 1 FROM user_role_assignments AS ura
				JOIN roles AS r ON r.id = ura.role_id
				WHERE ura.user_id = u.id AND ura.organization_id = u.organization_id
				  AND ura.status = 'active' AND r.key = ?)`, filter.Role)
		}
		if filter.Unit != nil {
			query = query.Where(`EXISTS (
				SELECT 1 FROM user_role_assignments AS ura
				WHERE ura.user_id = u.id AND ura.organization_id = u.organization_id
				  AND ura.status = 'active'
				  AND (ura.scope_type IN ('system', 'all_units')
				       OR EXISTS (SELECT 1 FROM user_role_assignment_scopes AS s
				                  WHERE s.assignment_id = ura.id AND s.education_unit_id = ?)))`, *filter.Unit)
		}
		return query
	}
	var total int64
	if err := base().WithContext(ctx).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var rows []struct {
		ID          uuid.UUID
		Email       string
		DisplayName string
		Status      string
		AuthUserID  *uuid.UUID
		CreatedAt   time.Time
		UpdatedAt   time.Time
	}
	if err := base().WithContext(ctx).
		Select("u.id, u.email, u.display_name, u.status, u.auth_user_id, u.created_at, u.updated_at").
		Order("u.created_at ASC, u.id ASC").
		Limit(limit).Offset(offset).Scan(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	items := make([]UserSummary, 0, len(rows))
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	assignmentsByUser, err := s.assignmentsForUsers(ctx, principal.OrganizationID, ids)
	if err != nil {
		return nil, 0, err
	}
	for _, row := range rows {
		assignments := assignmentsByUser[row.ID]
		if assignments == nil {
			assignments = []Assignment{}
		}
		items = append(items, UserSummary{
			ID: row.ID, Email: row.Email, DisplayName: row.DisplayName, Status: row.Status,
			AuthUserID: row.AuthUserID, CreatedAt: row.CreatedAt.UTC(), UpdatedAt: row.UpdatedAt.UTC(),
			Assignments: assignments,
		})
	}
	return items, total, nil
}

func (s *Service) assignmentsForUsers(ctx context.Context, orgID uuid.UUID, userIDs []uuid.UUID) (map[uuid.UUID][]Assignment, error) {
	result := make(map[uuid.UUID][]Assignment, len(userIDs))
	if len(userIDs) == 0 {
		return result, nil
	}
	var rows []struct {
		ID              uuid.UUID
		UserID          uuid.UUID
		RoleKey         string
		ScopeType       string
		Status          string
		Revision        int64
		CreatedAt       time.Time
		UpdatedAt       time.Time
		EducationUnitID *uuid.UUID
	}
	if err := s.db.WithContext(ctx).Raw(`
		SELECT ura.id, ura.user_id, r.key AS role_key, ura.scope_type, ura.status,
			ura.revision, ura.created_at, ura.updated_at, s.education_unit_id
		FROM user_role_assignments AS ura
		JOIN roles AS r ON r.id = ura.role_id
		LEFT JOIN user_role_assignment_scopes AS s ON s.assignment_id = ura.id
		WHERE ura.organization_id = ? AND ura.user_id IN ?
		ORDER BY ura.created_at ASC, ura.id ASC, s.education_unit_id ASC`,
		orgID, userIDs).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	byID := make(map[uuid.UUID]*Assignment)
	order := make(map[uuid.UUID][]uuid.UUID)
	for _, row := range rows {
		assignment, ok := byID[row.ID]
		if !ok {
			byID[row.ID] = &Assignment{
				ID: row.ID, RoleKey: row.RoleKey, ScopeType: row.ScopeType,
				EducationUnitIDs: []uuid.UUID{}, Status: row.Status, Revision: row.Revision,
				CreatedAt: row.CreatedAt.UTC(), UpdatedAt: row.UpdatedAt.UTC(),
			}
			assignment = byID[row.ID]
			order[row.UserID] = append(order[row.UserID], row.ID)
		}
		if row.EducationUnitID != nil {
			assignment.EducationUnitIDs = append(assignment.EducationUnitIDs, *row.EducationUnitID)
		}
	}
	for userID, assignmentIDs := range order {
		assignments := make([]Assignment, 0, len(assignmentIDs))
		for _, assignmentID := range assignmentIDs {
			assignments = append(assignments, *byID[assignmentID])
		}
		result[userID] = assignments
	}
	return result, nil
}

func (s *Service) GetUser(ctx context.Context, principal access.Principal, userID uuid.UUID) (UserDetail, error) {
	if !canReadUsers(principal) {
		return UserDetail{}, ErrForbidden
	}
	var row struct {
		ID          uuid.UUID
		Email       string
		DisplayName string
		Status      string
		AuthUserID  *uuid.UUID
		CreatedAt   time.Time
		UpdatedAt   time.Time
	}
	err := s.db.WithContext(ctx).Raw(`
		SELECT id, email, display_name, status, auth_user_id, created_at, updated_at
		FROM users
		WHERE id = ? AND organization_id = ? AND deleted_at IS NULL`,
		userID, principal.OrganizationID).Scan(&row).Error
	if err != nil {
		return UserDetail{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if row.ID == uuid.Nil {
		return UserDetail{}, ErrUserNotFound
	}
	byUser, err := s.assignmentsForUsers(ctx, principal.OrganizationID, []uuid.UUID{userID})
	if err != nil {
		return UserDetail{}, err
	}
	assignments := byUser[userID]
	if assignments == nil {
		assignments = []Assignment{}
	}
	permissions := make(map[string]struct{})
	for _, assignment := range assignments {
		if assignment.Status != "active" {
			continue
		}
		var keys []string
		if err := s.db.WithContext(ctx).Raw(`
			SELECT p.key FROM user_role_assignments AS ura
			JOIN roles AS r ON r.id = ura.role_id
			JOIN role_permissions AS rp ON rp.role_id = r.id
			JOIN permissions AS p ON p.id = rp.permission_id
			WHERE ura.id = ?`, assignment.ID).Scan(&keys).Error; err != nil {
			return UserDetail{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		for _, key := range keys {
			permissions[key] = struct{}{}
		}
	}
	effective := make([]string, 0, len(permissions))
	for key := range permissions {
		effective = append(effective, key)
	}
	sort.Strings(effective)
	return UserDetail{
		UserSummary: UserSummary{
			ID: row.ID, Email: row.Email, DisplayName: row.DisplayName, Status: row.Status,
			AuthUserID: row.AuthUserID, CreatedAt: row.CreatedAt.UTC(), UpdatedAt: row.UpdatedAt.UTC(),
			Assignments: assignments,
		},
		EffectivePermissions: effective,
	}, nil
}

func (s *Service) Catalog(ctx context.Context, principal access.Principal) (AccessCatalog, error) {
	if !canReadUsers(principal) {
		return AccessCatalog{}, ErrForbidden
	}
	var permissionRows []struct {
		Key         string
		Resource    string
		Action      string
		Description string
	}
	if err := s.db.WithContext(ctx).Raw(`
		SELECT key, resource, action, description FROM permissions ORDER BY key ASC`).
		Scan(&permissionRows).Error; err != nil {
		return AccessCatalog{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var roleRows []struct {
		ID          uuid.UUID
		Key         string
		Name        string
		Description string
		IsSystem    bool
	}
	if err := s.db.WithContext(ctx).Raw(`
		SELECT id, key, name, description, is_system FROM roles ORDER BY key ASC`).
		Scan(&roleRows).Error; err != nil {
		return AccessCatalog{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var links []struct {
		RoleID        uuid.UUID
		PermissionKey string
	}
	if err := s.db.WithContext(ctx).Raw(`
		SELECT rp.role_id, p.key AS permission_key
		FROM role_permissions AS rp
		JOIN permissions AS p ON p.id = rp.permission_id
		ORDER BY p.key ASC`).Scan(&links).Error; err != nil {
		return AccessCatalog{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	byRole := make(map[uuid.UUID][]string)
	for _, link := range links {
		byRole[link.RoleID] = append(byRole[link.RoleID], link.PermissionKey)
	}
	catalog := AccessCatalog{
		Roles:       make([]CatalogRole, 0, len(roleRows)),
		Permissions: make([]CatalogPermission, 0, len(permissionRows)),
	}
	for _, row := range roleRows {
		perms := byRole[row.ID]
		if perms == nil {
			perms = []string{}
		}
		catalog.Roles = append(catalog.Roles, CatalogRole{
			Key: row.Key, Name: row.Name, Description: row.Description,
			IsSystem: row.IsSystem, Permissions: perms,
		})
	}
	for _, row := range permissionRows {
		catalog.Permissions = append(catalog.Permissions, CatalogPermission{
			Key: row.Key, Resource: row.Resource, Action: row.Action, Description: row.Description,
		})
	}
	return catalog, nil
}

func validateIdempotencyKey(key string) error {
	if !idempotencyKeyPattern.MatchString(key) {
		return ErrInvalidIdempotencyKey
	}
	return nil
}

func fingerprint(value any) string {
	encoded, _ := json.Marshal(value)
	digest := sha256.Sum256(encoded)
	return fmt.Sprintf("%x", digest)
}

func canonicalUnits(units []uuid.UUID) []string {
	values := make([]string, 0, len(units))
	for _, unit := range units {
		values = append(values, unit.String())
	}
	sort.Strings(values)
	return values
}

func lockOrganization(tx *gorm.DB, orgID uuid.UUID) error {
	return tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", orgID.String()).Error
}

type idempotencyRecord struct {
	Fingerprint    string
	ResponseStatus int
	ResponseBody   []byte
}

func loadIdempotency(tx *gorm.DB, actor uuid.UUID, operation, scopeKey, key string) (*idempotencyRecord, error) {
	var row struct {
		RequestFingerprint string
		ResponseStatus     int
		ResponseBody       []byte
	}
	if err := tx.Raw(`
		SELECT request_fingerprint, response_status, response_body
		FROM admin_idempotency_records
		WHERE actor_user_id = ? AND operation = ? AND scope_key = ? AND idempotency_key = ?`,
		actor, operation, scopeKey, key).Scan(&row).Error; err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if row.RequestFingerprint == "" {
		return nil, nil
	}
	return &idempotencyRecord{
		Fingerprint: row.RequestFingerprint, ResponseStatus: row.ResponseStatus,
		ResponseBody: row.ResponseBody,
	}, nil
}

func storeIdempotency(tx *gorm.DB, actor uuid.UUID, operation, scopeKey, key, fp string, status int, body []byte) error {
	if err := tx.Exec(`
		INSERT INTO admin_idempotency_records
			(actor_user_id, operation, scope_key, idempotency_key, request_fingerprint, response_status, response_body)
		VALUES (?, ?, ?, ?, ?, ?, ?::jsonb)`,
		actor, operation, scopeKey, key, fp, status, string(body)).Error; err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}

func revalidateAdmin(tx *gorm.DB, principal access.Principal, permission string) error {
	var authorized bool
	if err := tx.Raw(`
		SELECT EXISTS (
			SELECT 1 FROM users
			JOIN user_role_assignments AS ura ON ura.user_id = users.id
			JOIN roles ON roles.id = ura.role_id
			JOIN role_permissions AS rp ON rp.role_id = roles.id
			JOIN permissions ON permissions.id = rp.permission_id
			WHERE users.id = ? AND users.organization_id = ?
			  AND users.status = 'active' AND users.deleted_at IS NULL
			  AND ura.status = 'active' AND ura.scope_type = 'system'
			  AND roles.key = 'super_admin' AND permissions.key = ?
		)`, principal.UserID, principal.OrganizationID, permission).Row().Scan(&authorized); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if !authorized {
		return ErrForbidden
	}
	return nil
}

type roleInfo struct {
	ID          uuid.UUID
	Key         string
	Permissions []string
}

func loadRole(tx *gorm.DB, key string) (roleInfo, error) {
	var row struct {
		ID  uuid.UUID
		Key string
	}
	if err := tx.Raw("SELECT id, key FROM roles WHERE key = ?", key).Scan(&row).Error; err != nil {
		return roleInfo{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if row.ID == uuid.Nil {
		return roleInfo{}, ErrInvalidRole
	}
	var permissions []string
	if err := tx.Raw(`
		SELECT p.key FROM role_permissions AS rp
		JOIN permissions AS p ON p.id = rp.permission_id
		WHERE rp.role_id = ? ORDER BY p.key ASC`, row.ID).Scan(&permissions).Error; err != nil {
		return roleInfo{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return roleInfo{ID: row.ID, Key: row.Key, Permissions: permissions}, nil
}

func validateScopeForRole(roleKey, scopeType string, units []uuid.UUID) (string, error) {
	switch scopeType {
	case "system", "all_units", "selected_units", "unit":
	default:
		return "", ErrInvalidScope
	}
	if roleKey == "super_admin" {
		if scopeType != "system" || len(units) > 0 {
			return "", ErrInvalidScope
		}
		return scopeType, nil
	}
	if scopeType == "system" {
		return "", ErrInvalidScope
	}
	switch scopeType {
	case "all_units":
		if len(units) > 0 {
			return "", ErrInvalidScope
		}
	case "unit":
		if len(units) != 1 {
			return "", ErrInvalidScope
		}
	case "selected_units":
		if len(units) == 0 {
			return "", ErrInvalidScope
		}
	}
	seen := make(map[uuid.UUID]struct{}, len(units))
	for _, unit := range units {
		if unit == uuid.Nil {
			return "", ErrInvalidEducationUnit
		}
		if _, exists := seen[unit]; exists {
			return "", ErrInvalidEducationUnit
		}
		seen[unit] = struct{}{}
	}
	return scopeType, nil
}

func validateUnitsExist(tx *gorm.DB, orgID uuid.UUID, units []uuid.UUID) error {
	if len(units) == 0 {
		return nil
	}
	var count int64
	if err := tx.Raw(`
		SELECT count(*) FROM education_units
		WHERE id IN ? AND organization_id = ? AND status = 'active' AND deleted_at IS NULL`,
		units, orgID).Scan(&count).Error; err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if int(count) != len(units) {
		return ErrEducationUnitUnavailable
	}
	return nil
}

func checkPrivilegeEscalation(tx *gorm.DB, principal access.Principal, role roleInfo, scopeType string, units []uuid.UUID) error {
	callerPermissions := make(map[string]struct{})
	for _, permission := range principal.PermissionSet() {
		callerPermissions[permission] = struct{}{}
	}
	for _, permission := range role.Permissions {
		if _, ok := callerPermissions[permission]; !ok {
			return ErrForbidden
		}
	}
	if role.Key == "super_admin" && !principal.HasSystemRole("super_admin") {
		return ErrForbidden
	}
	all, allowedUnits := principal.AuthorizedUnits("roles.manage")
	if !all {
		if scopeType == "system" {
			return ErrForbidden
		}
		allowed := make(map[uuid.UUID]struct{}, len(allowedUnits))
		for _, unit := range allowedUnits {
			allowed[unit] = struct{}{}
		}
		for _, unit := range units {
			if _, ok := allowed[unit]; !ok {
				return ErrForbidden
			}
		}
	}
	return nil
}

func (s *Service) CreateAssignment(ctx context.Context, principal access.Principal, targetUserID uuid.UUID, req CreateAssignmentRequest, key string) (Assignment, bool, error) {
	if !canManageAssignments(principal) {
		return Assignment{}, false, ErrForbidden
	}
	if err := validateIdempotencyKey(key); err != nil {
		return Assignment{}, false, err
	}
	if targetUserID == principal.UserID {
		return Assignment{}, false, ErrSelfAssignmentForbidden
	}
	units := append([]uuid.UUID(nil), req.EducationUnitIDs...)
	scopeType, err := validateScopeForRole(req.RoleKey, req.ScopeType, units)
	if err != nil {
		return Assignment{}, false, err
	}
	fp := fingerprint(struct {
		Operation string   `json:"operation"`
		Target    string   `json:"target_user_id"`
		RoleKey   string   `json:"role_key"`
		ScopeType string   `json:"scope_type"`
		Units     []string `json:"education_unit_ids"`
	}{"user.assignment.create", targetUserID.String(), req.RoleKey, scopeType, canonicalUnits(units)})
	scopeKey := "user:" + targetUserID.String()
	var result Assignment
	replayed := false
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockOrganization(tx, principal.OrganizationID); err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		record, err := loadIdempotency(tx, principal.UserID, "user.assignment.create", scopeKey, key)
		if err != nil {
			return err
		}
		if record != nil {
			if record.Fingerprint != fp {
				return ErrIdempotencyKeyReused
			}
			if err := json.Unmarshal(record.ResponseBody, &result); err != nil {
				return fmt.Errorf("%w: invalid idempotency snapshot", ErrUnavailable)
			}
			result.EducationUnitIDs = canonicalUUIDs(result.EducationUnitIDs)
			result.CreatedAt = result.CreatedAt.UTC()
			result.UpdatedAt = result.UpdatedAt.UTC()
			replayed = true
			return nil
		}
		if err := revalidateAdmin(tx, principal, "users.manage"); err != nil {
			return err
		}
		if err := revalidateAdmin(tx, principal, "roles.manage"); err != nil {
			return err
		}
		var target struct {
			ID uuid.UUID
		}
		if err := tx.Raw(`
			SELECT id FROM users
			WHERE id = ? AND organization_id = ? AND deleted_at IS NULL
			FOR UPDATE`, targetUserID, principal.OrganizationID).Scan(&target).Error; err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		if target.ID == uuid.Nil {
			return ErrUserNotFound
		}
		role, err := loadRole(tx, req.RoleKey)
		if err != nil {
			return err
		}
		if err := checkPrivilegeEscalation(tx, principal, role, scopeType, units); err != nil {
			return err
		}
		if err := validateUnitsExist(tx, principal.OrganizationID, units); err != nil {
			return err
		}
		var existingRows []struct {
			AssignmentID    uuid.UUID
			EducationUnitID *uuid.UUID
		}
		if err := tx.Raw(`
			SELECT ura.id AS assignment_id, s.education_unit_id
			FROM user_role_assignments AS ura
			LEFT JOIN user_role_assignment_scopes AS s ON s.assignment_id = ura.id
			WHERE ura.user_id = ? AND ura.organization_id = ? AND ura.role_id = ?
			  AND ura.scope_type = ? AND ura.status = 'active'`,
			targetUserID, principal.OrganizationID, role.ID, scopeType).Scan(&existingRows).Error; err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		existingSets := make(map[uuid.UUID]map[uuid.UUID]struct{})
		for _, row := range existingRows {
			set := existingSets[row.AssignmentID]
			if set == nil {
				set = make(map[uuid.UUID]struct{})
				existingSets[row.AssignmentID] = set
			}
			if row.EducationUnitID != nil {
				set[*row.EducationUnitID] = struct{}{}
			}
		}
		wanted := make(map[uuid.UUID]struct{}, len(units))
		for _, unit := range units {
			wanted[unit] = struct{}{}
		}
		for _, set := range existingSets {
			if len(set) != len(wanted) {
				continue
			}
			match := true
			for unit := range wanted {
				if _, ok := set[unit]; !ok {
					match = false
					break
				}
			}
			if match {
				return ErrAssignmentExists
			}
		}
		assignmentID := uuid.New()
		var createdAt, updatedAt time.Time
		if err := tx.Raw(`
			INSERT INTO user_role_assignments
				(id, user_id, role_id, organization_id, scope_type, status, revision, created_by)
			VALUES (?, ?, ?, ?, ?, 'active', 1, ?)
			RETURNING created_at, updated_at`,
			assignmentID, targetUserID, role.ID, principal.OrganizationID, scopeType, principal.UserID).
			Row().Scan(&createdAt, &updatedAt); err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		for _, unit := range units {
			if err := tx.Exec(`
				INSERT INTO user_role_assignment_scopes (assignment_id, education_unit_id)
				VALUES (?, ?)`, assignmentID, unit).Error; err != nil {
				return fmt.Errorf("%w: %v", ErrUnavailable, err)
			}
		}
		result = Assignment{
			ID: assignmentID, RoleKey: role.Key, ScopeType: scopeType,
			EducationUnitIDs: canonicalUUIDs(units), Status: "active", Revision: 1,
			CreatedAt: createdAt.UTC(), UpdatedAt: updatedAt.UTC(),
		}
		if err := s.auditRecord(tx, principal, "user.assignment.created", assignmentID, nil, map[string]any{
			"assignment_id": assignmentID.String(), "target_user_id": targetUserID.String(),
			"role_key": role.Key, "scope_type": scopeType, "status": "active",
			"education_unit_ids": canonicalUnits(units), "revision": 1,
		}); err != nil {
			return err
		}
		body, err := json.Marshal(result)
		if err != nil {
			return err
		}
		return storeIdempotency(tx, principal.UserID, "user.assignment.create", scopeKey, key, fp, 201, body)
	})
	if err != nil {
		return Assignment{}, false, err
	}
	return result, replayed, nil
}

func canonicalUUIDs(units []uuid.UUID) []uuid.UUID {
	sorted := make([]uuid.UUID, len(units))
	copy(sorted, units)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].String() < sorted[j].String() })
	return sorted
}

func (s *Service) UpdateAssignment(ctx context.Context, principal access.Principal, targetUserID, assignmentID uuid.UUID, req UpdateAssignmentRequest, key string) (Assignment, bool, error) {
	if !canManageAssignments(principal) {
		return Assignment{}, false, ErrForbidden
	}
	if err := validateIdempotencyKey(key); err != nil {
		return Assignment{}, false, err
	}
	if targetUserID == principal.UserID {
		return Assignment{}, false, ErrSelfAssignmentForbidden
	}
	if req.ExpectedRevision < 1 {
		return Assignment{}, false, fmt.Errorf("%w: expected_revision must be at least 1", ErrValidation)
	}
	if req.ScopeType == nil && req.EducationUnitIDs == nil && req.Status == nil {
		return Assignment{}, false, fmt.Errorf("%w: at least one of scope_type, education_unit_ids, status is required", ErrValidation)
	}
	if req.Status != nil && *req.Status != "active" && *req.Status != "inactive" {
		return Assignment{}, false, fmt.Errorf("%w: status must be active or inactive", ErrValidation)
	}
	var requestedUnits []uuid.UUID
	hasUnits := req.EducationUnitIDs != nil
	if hasUnits {
		requestedUnits = append([]uuid.UUID(nil), (*req.EducationUnitIDs)...)
	}
	fpStruct := struct {
		Operation        string    `json:"operation"`
		Target           string    `json:"target_user_id"`
		Assignment       string    `json:"assignment_id"`
		ExpectedRevision int64     `json:"expected_revision"`
		ScopeType        *string   `json:"scope_type"`
		Units            *[]string `json:"education_unit_ids"`
		Status           *string   `json:"status"`
	}{"user.assignment.update", targetUserID.String(), assignmentID.String(), req.ExpectedRevision, req.ScopeType, nil, req.Status}
	if hasUnits {
		canonical := canonicalUnits(requestedUnits)
		fpStruct.Units = &canonical
	}
	fp := fingerprint(fpStruct)
	scopeKey := "assignment:" + assignmentID.String()
	var result Assignment
	replayed := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockOrganization(tx, principal.OrganizationID); err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		record, err := loadIdempotency(tx, principal.UserID, "user.assignment.update", scopeKey, key)
		if err != nil {
			return err
		}
		if record != nil {
			if record.Fingerprint != fp {
				return ErrIdempotencyKeyReused
			}
			if err := json.Unmarshal(record.ResponseBody, &result); err != nil {
				return fmt.Errorf("%w: invalid idempotency snapshot", ErrUnavailable)
			}
			result.EducationUnitIDs = canonicalUUIDs(result.EducationUnitIDs)
			result.CreatedAt = result.CreatedAt.UTC()
			result.UpdatedAt = result.UpdatedAt.UTC()
			replayed = true
			return nil
		}
		if err := revalidateAdmin(tx, principal, "users.manage"); err != nil {
			return err
		}
		if err := revalidateAdmin(tx, principal, "roles.manage"); err != nil {
			return err
		}
		var target struct {
			ID uuid.UUID
		}
		if err := tx.Raw(`
			SELECT id FROM users
			WHERE id = ? AND organization_id = ? AND deleted_at IS NULL
			FOR UPDATE`, targetUserID, principal.OrganizationID).Scan(&target).Error; err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		if target.ID == uuid.Nil {
			return ErrUserNotFound
		}
		var existing struct {
			ID             uuid.UUID
			RoleKey        string
			ScopeType      string
			Status         string
			Revision       int64
			CreatedAt      time.Time
			UpdatedAt      time.Time
			EducationUnits []uuid.UUID
		}
		if err := tx.Raw(`
			SELECT ura.id, r.key AS role_key, ura.scope_type, ura.status, ura.revision,
				ura.created_at, ura.updated_at
			FROM user_role_assignments AS ura
			JOIN roles AS r ON r.id = ura.role_id
			WHERE ura.id = ? AND ura.user_id = ? AND ura.organization_id = ?
			FOR UPDATE OF ura`, assignmentID, targetUserID, principal.OrganizationID).
			Scan(&existing).Error; err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		if existing.ID == uuid.Nil {
			return ErrAssignmentNotFound
		}
		if err := tx.Raw(`
			SELECT education_unit_id FROM user_role_assignment_scopes
			WHERE assignment_id = ? ORDER BY education_unit_id ASC`, assignmentID).
			Scan(&existing.EducationUnits).Error; err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		if req.ExpectedRevision != existing.Revision {
			return &AccessRevisionConflictError{Expected: req.ExpectedRevision, Current: existing.Revision}
		}
		role, err := loadRole(tx, existing.RoleKey)
		if err != nil {
			return err
		}
		newScopeType := existing.ScopeType
		newUnits := existing.EducationUnits
		if req.ScopeType != nil {
			newScopeType = *req.ScopeType
			if req.ScopeType != nil && *req.ScopeType != existing.ScopeType {
				if hasUnits {
					newUnits = requestedUnits
				} else if newScopeType == "all_units" || newScopeType == "system" {
					newUnits = nil
				} else {
					return ErrInvalidScope
				}
			} else if hasUnits {
				newUnits = requestedUnits
			} else if newScopeType == "all_units" || newScopeType == "system" {
				newUnits = nil
			}
		} else if hasUnits {
			newUnits = requestedUnits
		}
		if _, err := validateScopeForRole(role.Key, newScopeType, newUnits); err != nil {
			return err
		}
		if err := validateUnitsExist(tx, principal.OrganizationID, newUnits); err != nil {
			return err
		}
		if err := checkPrivilegeEscalation(tx, principal, role, newScopeType, newUnits); err != nil {
			return err
		}
		newStatus := existing.Status
		if req.Status != nil {
			newStatus = *req.Status
		}
		isActiveSuperAdmin := role.Key == "super_admin" && existing.ScopeType == "system" &&
			existing.Status == "active" && target.ID == targetUserID
		removingSuperAdmin := isActiveSuperAdmin && (newStatus != "active" || newScopeType != "system")
		if removingSuperAdmin {
			var count int64
			if err := tx.Raw(`
				SELECT count(DISTINCT users.id)
				FROM users
				JOIN user_role_assignments AS ura ON ura.user_id = users.id
				JOIN roles ON roles.id = ura.role_id
				WHERE users.organization_id = ? AND users.status = 'active' AND users.deleted_at IS NULL
				  AND ura.status = 'active' AND ura.scope_type = 'system' AND roles.key = 'super_admin'
				  AND users.id <> ?`, principal.OrganizationID, targetUserID).Row().Scan(&count); err != nil {
				return fmt.Errorf("%w: %v", ErrUnavailable, err)
			}
			if count == 0 {
				return ErrLastSuperAdmin
			}
		}
		newRevision := existing.Revision + 1
		var updatedAt time.Time
		if err := tx.Raw(`
			UPDATE user_role_assignments
			SET scope_type = ?, status = ?, revision = ?, updated_at = now()
			WHERE id = ? RETURNING updated_at`,
			newScopeType, newStatus, newRevision, assignmentID).Scan(&updatedAt).Error; err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		if err := tx.Exec("DELETE FROM user_role_assignment_scopes WHERE assignment_id = ?", assignmentID).Error; err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		for _, unit := range newUnits {
			if err := tx.Exec(`
				INSERT INTO user_role_assignment_scopes (assignment_id, education_unit_id)
				VALUES (?, ?)`, assignmentID, unit).Error; err != nil {
				return fmt.Errorf("%w: %v", ErrUnavailable, err)
			}
		}
		eventType := "user.assignment.updated"
		if existing.Status == "active" && newStatus == "inactive" {
			eventType = "user.assignment.deactivated"
		} else if existing.Status == "inactive" && newStatus == "active" {
			eventType = "user.assignment.reactivated"
		}
		if err := s.auditRecord(tx, principal, eventType, assignmentID, nil, map[string]any{
			"assignment_id": assignmentID.String(), "target_user_id": targetUserID.String(),
			"role_key":            role.Key,
			"previous_scope_type": existing.ScopeType, "new_scope_type": newScopeType,
			"previous_education_unit_ids": canonicalUnits(existing.EducationUnits),
			"new_education_unit_ids":      canonicalUnits(newUnits),
			"previous_status":             existing.Status, "new_status": newStatus,
			"previous_revision": existing.Revision, "new_revision": newRevision,
		}); err != nil {
			return err
		}
		result = Assignment{
			ID: assignmentID, RoleKey: role.Key, ScopeType: newScopeType,
			EducationUnitIDs: canonicalUUIDs(newUnits), Status: newStatus, Revision: newRevision,
			CreatedAt: existing.CreatedAt.UTC(), UpdatedAt: updatedAt.UTC(),
		}
		body, err := json.Marshal(result)
		if err != nil {
			return err
		}
		return storeIdempotency(tx, principal.UserID, "user.assignment.update", scopeKey, key, fp, 200, body)
	})
	if err != nil {
		return Assignment{}, false, err
	}
	return result, replayed, nil
}

func (s *Service) auditRecord(tx *gorm.DB, principal access.Principal, eventType string, assignmentID uuid.UUID, unitID *uuid.UUID, metadata map[string]any) error {
	if s.audit == nil || s.audit.DB() == nil {
		return ErrAuditUnavailable
	}
	actor := principal.UserID
	org := principal.OrganizationID
	err := s.audit.RecordTx(tx, audit.Event{
		Type: eventType, Outcome: "success", ActorUserID: &actor, OrganizationID: &org,
		EducationUnitID: unitID, ResourceType: "user_assignment", ResourceID: assignmentID.String(),
		Metadata: metadata,
	})
	if err != nil {
		return ErrAuditUnavailable
	}
	return nil
}
