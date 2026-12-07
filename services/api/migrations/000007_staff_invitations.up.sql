CREATE TABLE staff_invitations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email varchar(320) NOT NULL,
    email_normalized varchar(320) NOT NULL,
    display_name varchar(160) NOT NULL,
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    role_id uuid NOT NULL REFERENCES roles(id) ON DELETE RESTRICT,
    scope_type varchar(30) NOT NULL CHECK (scope_type IN ('all_units', 'selected_units', 'unit')),
    state varchar(30) NOT NULL DEFAULT 'preparing'
        CHECK (state IN ('preparing', 'ready', 'sent', 'claimed', 'accepted', 'failed', 'expired')),
    auth_user_id uuid,
    application_user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    created_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    failure_code varchar(80),
    expires_at timestamptz NOT NULL,
    sent_at timestamptz,
    accepted_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT staff_invitations_email_normalized_check
        CHECK (email_normalized = lower(email_normalized)),
    CONSTRAINT staff_invitations_display_name_check
        CHECK (length(btrim(display_name)) BETWEEN 1 AND 160)
);

CREATE UNIQUE INDEX staff_invitations_active_email_uidx
    ON staff_invitations (email_normalized)
    WHERE state IN ('preparing', 'ready', 'sent', 'claimed');
CREATE UNIQUE INDEX staff_invitations_auth_user_uidx
    ON staff_invitations (auth_user_id)
    WHERE auth_user_id IS NOT NULL;
CREATE INDEX staff_invitations_state_expiry_idx
    ON staff_invitations (state, expires_at);
CREATE INDEX staff_invitations_created_by_created_idx
    ON staff_invitations (created_by, created_at DESC);
CREATE TRIGGER staff_invitations_set_updated_at
BEFORE UPDATE ON staff_invitations
FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE staff_invitation_scopes (
    invitation_id uuid NOT NULL REFERENCES staff_invitations(id) ON DELETE CASCADE,
    education_unit_id uuid NOT NULL REFERENCES education_units(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (invitation_id, education_unit_id)
);

INSERT INTO roles (key, name, description, is_system)
VALUES (
    'authorized_staff',
    'Authorized Staff',
    'Approved staff access to conversation and knowledge workflows',
    false
)
ON CONFLICT (key) DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT roles.id, permissions.id
FROM roles
JOIN permissions ON permissions.key IN (
    'conversations.create',
    'conversations.read',
    'conversations.reply',
    'knowledge.read',
    'education_units.read'
)
WHERE roles.key = 'authorized_staff'
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT roles.id, permissions.id
FROM roles
JOIN permissions ON permissions.key IN (
    'conversations.create',
    'conversations.read',
    'conversations.reply',
    'knowledge.read',
    'knowledge.create',
    'knowledge.review',
    'knowledge.publish',
    'education_units.read',
    'users.read',
    'monitoring.read'
)
WHERE roles.key = 'administrator'
ON CONFLICT DO NOTHING;
