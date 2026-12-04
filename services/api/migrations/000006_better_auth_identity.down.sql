DELETE FROM role_permissions
WHERE role_id IN (SELECT id FROM roles WHERE key = 'super_admin');

DELETE FROM permissions WHERE key IN (
    'conversations.create',
    'conversations.read',
    'conversations.reply',
    'knowledge.read',
    'knowledge.create',
    'knowledge.review',
    'knowledge.publish',
    'education_units.read',
    'users.read',
    'users.manage',
    'roles.manage',
    'settings.manage',
    'audit.read',
    'monitoring.read'
);
DELETE FROM roles WHERE key IN ('super_admin', 'administrator');

DROP INDEX IF EXISTS user_role_assignments_organization_user_status_idx;
ALTER TABLE user_role_assignments DROP COLUMN IF EXISTS organization_id;

DROP INDEX IF EXISTS education_units_organization_id_uidx;
DROP INDEX IF EXISTS education_units_organization_status_idx;
ALTER TABLE education_units DROP COLUMN IF EXISTS organization_id;

DROP INDEX IF EXISTS users_organization_id_uidx;
DROP INDEX IF EXISTS users_organization_status_idx;
DROP INDEX IF EXISTS users_auth_user_id_uidx;
ALTER TABLE users
    DROP COLUMN IF EXISTS auth_onboarding_completed_at,
    DROP COLUMN IF EXISTS auth_user_id,
    DROP COLUMN IF EXISTS organization_id;

DROP TABLE IF EXISTS organizations;
