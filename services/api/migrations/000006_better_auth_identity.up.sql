CREATE TABLE organizations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    key varchar(100) NOT NULL UNIQUE,
    name varchar(160) NOT NULL,
    status varchar(20) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER organizations_set_updated_at
BEFORE UPDATE ON organizations
FOR EACH ROW EXECUTE FUNCTION set_updated_at();

INSERT INTO organizations (id, key, name)
VALUES ('10000000-0000-0000-0000-000000000001', 'yayasan-al-ulum', 'Yayasan Al-Ulum')
ON CONFLICT (key) DO NOTHING;

ALTER TABLE users
    ADD COLUMN organization_id uuid NOT NULL DEFAULT '10000000-0000-0000-0000-000000000001'
        REFERENCES organizations(id) ON DELETE RESTRICT,
    ADD COLUMN auth_user_id uuid,
    ADD COLUMN auth_onboarding_completed_at timestamptz;

CREATE UNIQUE INDEX users_auth_user_id_uidx
    ON users (auth_user_id)
    WHERE auth_user_id IS NOT NULL;
CREATE INDEX users_organization_status_idx ON users (organization_id, status);
CREATE UNIQUE INDEX users_organization_id_uidx ON users (organization_id, id);

ALTER TABLE education_units
    ADD COLUMN organization_id uuid NOT NULL DEFAULT '10000000-0000-0000-0000-000000000001'
        REFERENCES organizations(id) ON DELETE RESTRICT;
CREATE INDEX education_units_organization_status_idx
    ON education_units (organization_id, status);
CREATE UNIQUE INDEX education_units_organization_id_uidx
    ON education_units (organization_id, id);

ALTER TABLE user_role_assignments
    ADD COLUMN organization_id uuid NOT NULL DEFAULT '10000000-0000-0000-0000-000000000001'
        REFERENCES organizations(id) ON DELETE RESTRICT;
CREATE INDEX user_role_assignments_organization_user_status_idx
    ON user_role_assignments (organization_id, user_id, status);

INSERT INTO roles (key, name, description, is_system)
VALUES
    ('super_admin', 'Super Admin', 'Full application administration', true),
    ('administrator', 'Administrator', 'Staff administration within the approved unit scope', true)
ON CONFLICT (key) DO NOTHING;

INSERT INTO permissions (key, resource, action, description)
VALUES
    ('conversations.create', 'conversations', 'create', 'Create conversations'),
    ('conversations.read', 'conversations', 'read', 'Read conversations'),
    ('conversations.reply', 'conversations', 'reply', 'Reply to conversations'),
    ('knowledge.read', 'knowledge', 'read', 'Read knowledge'),
    ('knowledge.create', 'knowledge', 'create', 'Create knowledge'),
    ('knowledge.review', 'knowledge', 'review', 'Review knowledge'),
    ('knowledge.publish', 'knowledge', 'publish', 'Publish knowledge'),
    ('education_units.read', 'education_units', 'read', 'Read education units'),
    ('users.read', 'users', 'read', 'Read staff users'),
    ('users.manage', 'users', 'manage', 'Manage staff users'),
    ('roles.manage', 'roles', 'manage', 'Manage roles'),
    ('settings.manage', 'settings', 'manage', 'Manage settings'),
    ('audit.read', 'audit', 'read', 'Read audit records'),
    ('monitoring.read', 'monitoring', 'read', 'Read monitoring data')
ON CONFLICT (key) DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT roles.id, permissions.id
FROM roles
CROSS JOIN permissions
WHERE roles.key = 'super_admin'
ON CONFLICT DO NOTHING;
