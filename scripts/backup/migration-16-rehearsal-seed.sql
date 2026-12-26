-- Synthetic data for WS3 migration 000016 rehearsal only.
-- Applied to a disposable PostgreSQL database already migrated to version 15.
-- Never run on production or owner data. No real identities or secrets.
--
-- Bounded production-like row counts (fixed to match rehearse-migration-16.sh):
--   app users 200; auth users 100; education units 8; departments 4; agents 3;
--   contacts 10000; user role assignments 400; conversations 20000;
--   messages 100000 (5 per conversation); agent_runs 20000;
--   webhook_events 20000; whatsapp_inbound_jobs 20000 (queued/leased/succeeded/
--   failed/dead_lettered); message_outbox 40000 (pending/processing/sent/failed/
--   dead_lettered); conversation_events 100000; security_audit_events 100000.

BEGIN;

CREATE SCHEMA auth;

CREATE TABLE auth."user" (
    id uuid PRIMARY KEY,
    name text NOT NULL,
    email text NOT NULL UNIQUE,
    "emailVerified" boolean NOT NULL DEFAULT true,
    "twoFactorEnabled" boolean NOT NULL DEFAULT false,
    "trustedProvisioningOwner" text,
    "createdAt" timestamptz NOT NULL,
    "updatedAt" timestamptz NOT NULL
);

CREATE TABLE auth.session (
    id uuid PRIMARY KEY,
    "userId" uuid NOT NULL REFERENCES auth."user"(id),
    token text NOT NULL,
    "expiresAt" timestamptz NOT NULL,
    "createdAt" timestamptz NOT NULL
);

CREATE TABLE auth.account (
    id uuid PRIMARY KEY,
    "userId" uuid NOT NULL REFERENCES auth."user"(id),
    "providerId" text NOT NULL,
    "accountId" text NOT NULL,
    password text NOT NULL
);

CREATE TABLE auth.jwks (
    id uuid PRIMARY KEY,
    "publicKey" text NOT NULL,
    "privateKey" text NOT NULL,
    "createdAt" timestamptz NOT NULL,
    "expiresAt" timestamptz
);

CREATE TABLE auth."twoFactor" (
    id uuid PRIMARY KEY,
    "userId" uuid NOT NULL REFERENCES auth."user"(id),
    secret text NOT NULL,
    "backupCodes" text NOT NULL
);

CREATE TABLE auth.verification (
    id uuid PRIMARY KEY,
    identifier text NOT NULL,
    value text NOT NULL,
    "expiresAt" timestamptz NOT NULL,
    "createdAt" timestamptz NOT NULL
);

CREATE FUNCTION auth.protect_trusted_provisioning_owner() RETURNS trigger AS $fn$
BEGIN
    IF OLD."trustedProvisioningOwner" IS NOT NULL
       AND OLD."trustedProvisioningOwner" IS DISTINCT FROM NEW."trustedProvisioningOwner" THEN
        RAISE EXCEPTION 'trusted provisioning ownership cannot be reassigned';
    END IF;
    IF OLD."trustedProvisioningOwner" IS NULL
       AND NEW."trustedProvisioningOwner" IS NOT NULL THEN
        RAISE EXCEPTION 'trusted provisioning ownership must be established at identity creation';
    END IF;
    RETURN NEW;
END;
$fn$ LANGUAGE plpgsql;

CREATE TRIGGER auth_user_trusted_owner_immutable
BEFORE UPDATE ON auth."user"
FOR EACH ROW EXECUTE FUNCTION auth.protect_trusted_provisioning_owner();

INSERT INTO auth."user"
    (id, name, email, "emailVerified", "twoFactorEnabled", "trustedProvisioningOwner", "createdAt", "updatedAt")
SELECT md5('ws3-auth-user:' || i)::uuid,
       'Synthetic Auth User ' || i,
       'ws3-auth-' || i || '@example.invalid',
       true,
       (i % 7 = 0),
       CASE WHEN i % 9 = 0 THEN 'synthetic-owner-' || i ELSE NULL END,
       ts, ts
FROM generate_series(1, 100) i
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-01 00:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO auth.session (id, "userId", token, "expiresAt", "createdAt")
SELECT md5('ws3-auth-session:' || i)::uuid,
       md5('ws3-auth-user:' || (((i - 1) % 100) + 1))::uuid,
       'synthetic-session-token-' || i,
       ts + interval '30 days',
       ts
FROM generate_series(1, 150) i
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-01 01:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO auth.account (id, "userId", "providerId", "accountId", password)
SELECT md5('ws3-auth-account:' || i)::uuid,
       md5('ws3-auth-user:' || i)::uuid,
       'credential',
       'synthetic-account-' || i,
       'synthetic-disabled-password-hash-' || i
FROM generate_series(1, 100) i;

INSERT INTO auth.jwks (id, "publicKey", "privateKey", "createdAt", "expiresAt")
SELECT md5('ws3-auth-jwks:' || i)::uuid,
       'synthetic-public-key-' || i,
       'synthetic-private-key-' || i,
       ts,
       ts + interval '90 days'
FROM generate_series(1, 3) i
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-01 02:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO auth."twoFactor" (id, "userId", secret, "backupCodes")
SELECT md5('ws3-auth-2fa:' || i)::uuid,
       md5('ws3-auth-user:' || i)::uuid,
       'synthetic-totp-secret-' || i,
       'synthetic-backup-codes-' || i
FROM generate_series(1, 20) i;

INSERT INTO auth.verification (id, identifier, value, "expiresAt", "createdAt")
SELECT md5('ws3-auth-verification:' || i)::uuid,
       'ws3-verification-' || i,
       'synthetic-verification-value-' || i,
       ts + interval '1 day',
       ts
FROM generate_series(1, 50) i
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-01 03:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO users
    (id, email, display_name, status, created_at, updated_at, organization_id, auth_user_id)
SELECT md5('ws3-user:' || i)::uuid,
       'ws3-user-' || i || '@example.invalid',
       'WS3 Synthetic User ' || i,
       'active',
       ts, ts,
       '10000000-0000-0000-0000-000000000001',
       CASE WHEN i <= 100 THEN md5('ws3-auth-user:' || i)::uuid ELSE NULL END
FROM generate_series(1, 200) i
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-01 04:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO education_units (id, code, name, slug, status, settings, created_at, updated_at, organization_id)
SELECT md5('ws3-unit:' || i)::uuid,
       'WS3-UNIT-' || lpad(i::text, 2, '0'),
       'WS3 Synthetic Unit ' || i,
       'ws3-unit-' || i,
       'active',
       jsonb_build_object('synthetic', true, 'unit', i),
       ts, ts,
       '10000000-0000-0000-0000-000000000001'
FROM generate_series(1, 8) i
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-01 05:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO departments (id, code, name, description, status, created_at, updated_at)
SELECT md5('ws3-dept:' || i)::uuid,
       'WS3-DEPT-' || lpad(i::text, 2, '0'),
       'WS3 Synthetic Department ' || i,
       'Synthetic department for migration rehearsal',
       'active',
       ts, ts
FROM generate_series(1, 4) i
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-01 06:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO agents (id, key, name, status, created_at, updated_at)
SELECT md5('ws3-agent:' || i)::uuid,
       'ws3-agent-' || i,
       'WS3 Synthetic Agent ' || i,
       'active',
       ts, ts
FROM generate_series(1, 3) i
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-01 07:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO contacts (id, channel_id, provider_address, display_name, metadata, created_at, updated_at)
SELECT md5('ws3-contact:' || i)::uuid,
       c.id,
       '62812' || lpad(i::text, 8, '0'),
       'WS3 Synthetic Contact ' || i,
       jsonb_build_object('synthetic', true, 'i', i),
       ts, ts
FROM generate_series(1, 10000) i
JOIN channels c ON c.key = 'whatsapp'
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-01 08:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO user_role_assignments
    (id, user_id, role_id, scope_type, status, created_by, created_at, updated_at, organization_id)
SELECT md5('ws3-assignment:' || i)::uuid,
       md5('ws3-user:' || (((i - 1) % 200) + 1))::uuid,
       r.id,
       CASE i % 4 WHEN 0 THEN 'system' WHEN 1 THEN 'all_units' WHEN 2 THEN 'selected_units' ELSE 'unit' END,
       CASE WHEN i % 10 = 0 THEN 'inactive' ELSE 'active' END,
       md5('ws3-user:1')::uuid,
       ts, ts,
       '10000000-0000-0000-0000-000000000001'
FROM generate_series(1, 400) i
JOIN LATERAL (
    SELECT id
    FROM roles
    WHERE key = CASE i % 3 WHEN 0 THEN 'super_admin' WHEN 1 THEN 'administrator' ELSE 'authorized_staff' END
) r ON true
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-01 09:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO conversations
    (id, channel_id, contact_id, status, education_unit_id, department_id, active_agent_id,
     last_message_at, metadata, created_at, updated_at, owner_user_id, title)
SELECT md5('ws3-conv:' || i)::uuid,
       c.id,
       CASE WHEN i % 2 = 1 THEN md5('ws3-contact:' || (((i - 1) / 2) + 1))::uuid ELSE NULL END,
       CASE WHEN i % 20 = 0 THEN 'archived' WHEN i % 10 = 0 THEN 'closed' ELSE 'active' END,
       CASE WHEN i % 5 = 0 THEN NULL ELSE md5('ws3-unit:' || (((i - 1) % 8) + 1))::uuid END,
       CASE WHEN i % 7 = 0 THEN NULL ELSE md5('ws3-dept:' || (((i - 1) % 4) + 1))::uuid END,
       CASE WHEN i % 3 = 0 THEN NULL ELSE md5('ws3-agent:' || (((i - 1) % 3) + 1))::uuid END,
       ts,
       jsonb_build_object('synthetic', true, 'seq', i),
       ts, ts,
       CASE WHEN i % 2 = 1 THEN NULL ELSE md5('ws3-user:' || (((i - 1) % 200) + 1))::uuid END,
       'WS3 Synthetic Conversation ' || i
FROM generate_series(1, 20000) i
JOIN channels c ON c.key = CASE WHEN i % 2 = 1 THEN 'whatsapp' ELSE 'web' END
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-02 00:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO messages
    (id, conversation_id, channel_id, direction, sender_type, content_type, content,
     provider_message_id, status, metadata, created_at, updated_at)
SELECT md5('ws3-msg:' || c || ':' || m)::uuid,
       conv.id,
       conv.channel_id,
       CASE m WHEN 1 THEN 'inbound' WHEN 2 THEN 'outbound' WHEN 3 THEN 'outbound' WHEN 4 THEN 'inbound' ELSE 'internal' END,
       CASE m WHEN 1 THEN 'contact' WHEN 2 THEN 'agent' WHEN 3 THEN 'admin' WHEN 4 THEN 'contact' ELSE 'system' END,
       'text',
       'WS3 synthetic message c=' || c || ' m=' || m,
       NULL,
       CASE m WHEN 1 THEN 'received' WHEN 2 THEN 'queued' WHEN 3 THEN 'sent' WHEN 4 THEN 'delivered' ELSE 'completed' END,
       jsonb_build_object('synthetic', true, 'c', c, 'm', m),
       ts, ts
FROM generate_series(1, 20000) c
CROSS JOIN generate_series(1, 5) m
JOIN conversations conv ON conv.id = md5('ws3-conv:' || c)::uuid
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-02 01:00:00+00' + ((c * 10 + m) || ' seconds')::interval AS ts
) t;

INSERT INTO agent_runs
    (id, external_run_id, conversation_id, agent_key, status, request_id, trace_id, metadata,
     started_at, completed_at, created_at, updated_at, failure_code, tool_policy,
     dispatch_state, recovery_state, recovery_attempts)
SELECT md5('ws3-run:' || c)::uuid,
       'ws3-ext-run-' || c,
       md5('ws3-conv:' || c)::uuid,
       'synthetic-agent',
       CASE c % 6 WHEN 0 THEN 'queued' WHEN 1 THEN 'running' WHEN 2 THEN 'completed'
                  WHEN 3 THEN 'failed' WHEN 4 THEN 'cancelled' ELSE 'timed_out' END,
       'ws3-req-' || c,
       md5('ws3-trace:' || c),
       jsonb_build_object('synthetic', true, 'c', c),
       CASE WHEN c % 6 IN (1, 2, 3, 5) THEN ts ELSE NULL END,
       CASE WHEN c % 6 IN (2, 3, 5) THEN ts ELSE NULL END,
       ts, ts,
       CASE WHEN c % 6 = 3 THEN 'SYNTHETIC_FAILURE' ELSE NULL END,
       '{}'::jsonb,
       CASE WHEN c % 6 = 0 THEN 'prepared' WHEN c % 6 = 1 THEN 'dispatched' ELSE 'closed' END,
       CASE WHEN c % 6 IN (0, 1) THEN 'manual' ELSE 'normal' END,
       CASE WHEN c % 6 = 1 THEN 1 ELSE 0 END
FROM generate_series(1, 20000) c
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-03 00:00:00+00' + (c || ' seconds')::interval AS ts
) t;

INSERT INTO webhook_events
    (id, provider, provider_event_id, signature_valid, payload, status, received_at, processed_at)
SELECT md5('ws3-webhook:' || i)::uuid,
       'waha',
       'ws3-webhook-event-' || i,
       true,
       jsonb_build_object('synthetic', true, 'i', i),
       'processed',
       ts, ts
FROM generate_series(1, 20000) i
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-04 00:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO whatsapp_inbound_jobs
    (id, webhook_event_id, message_id, conversation_id, agent_run_id, status, attempts,
     max_attempts, available_at, lease_owner, lease_expires_at, fencing_generation,
     last_error_code, created_at, updated_at)
SELECT md5('ws3-inbound-job:' || i)::uuid,
       md5('ws3-webhook:' || i)::uuid,
       md5('ws3-msg:' || map.c || ':' || map.m)::uuid,
       md5('ws3-conv:' || map.c)::uuid,
       CASE WHEN i % 5 = 2 THEN md5('ws3-run:' || map.c)::uuid ELSE NULL END,
       CASE i % 5 WHEN 0 THEN 'queued' WHEN 1 THEN 'leased' WHEN 2 THEN 'succeeded'
                  WHEN 3 THEN 'failed' ELSE 'dead_lettered' END,
       CASE i % 5 WHEN 0 THEN 0 WHEN 1 THEN 1 WHEN 2 THEN 1 WHEN 3 THEN 5 ELSE 5 END,
       5,
       ts,
       CASE WHEN i % 5 = 1 THEN 'ws3-worker-1' ELSE NULL END,
       CASE WHEN i % 5 = 1 THEN ts + interval '30 seconds' ELSE NULL END,
       1 + (i % 3),
       CASE WHEN i % 5 IN (3, 4) THEN 'SYNTHETIC_JOB_ERROR' ELSE NULL END,
       ts, ts
FROM generate_series(1, 20000) i
CROSS JOIN LATERAL (
    SELECT (2 * (((i - 1) / 2) + 1) - 1) AS c,
           CASE WHEN i % 2 = 1 THEN 1 ELSE 4 END AS m
) map
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-05 00:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO message_outbox
    (id, message_id, idempotency_key, payload, status, attempts, available_at, last_error,
     created_at, updated_at, lease_owner, lease_expires_at, fencing_generation)
SELECT md5('ws3-outbox:' || i)::uuid,
       md5('ws3-msg:' || map.c || ':' || map.m)::uuid,
       'ws3-outbox-key-' || i,
       jsonb_build_object('synthetic', true, 'i', i),
       CASE i % 5 WHEN 0 THEN 'pending' WHEN 1 THEN 'processing' WHEN 2 THEN 'sent'
                  WHEN 3 THEN 'failed' ELSE 'dead_lettered' END,
       CASE i % 5 WHEN 0 THEN 0 WHEN 1 THEN 1 WHEN 2 THEN 1 WHEN 3 THEN 3 ELSE 5 END,
       ts,
       CASE WHEN i % 5 IN (3, 4) THEN 'SYNTHETIC_OUTBOX_ERROR' ELSE NULL END,
       ts, ts,
       CASE WHEN i % 5 = 1 THEN 'ws3-worker-1' ELSE NULL END,
       CASE WHEN i % 5 = 1 THEN ts + interval '30 seconds' ELSE NULL END,
       1 + (i % 3)
FROM generate_series(1, 40000) i
CROSS JOIN LATERAL (
    SELECT (((i - 1) / 2) + 1) AS c,
           CASE WHEN i % 2 = 1 THEN 2 ELSE 3 END AS m
) map
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-06 00:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO conversation_events (id, conversation_id, event_type, payload, created_at)
SELECT md5('ws3-conv-event:' || i)::uuid,
       md5('ws3-conv:' || (((i - 1) % 20000) + 1))::uuid,
       CASE i % 4 WHEN 0 THEN 'synthetic.conversation.created'
                  WHEN 1 THEN 'synthetic.conversation.updated'
                  WHEN 2 THEN 'synthetic.message.sent'
                  ELSE 'synthetic.assignment.changed' END,
       jsonb_build_object('synthetic', true, 'i', i),
       ts
FROM generate_series(1, 100000) i
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-07 00:00:00+00' + (i || ' seconds')::interval AS ts
) t;

INSERT INTO security_audit_events
    (event_type, outcome, actor_user_id, organization_id, subject_hash, ip_hash,
     request_id, trace_id, metadata, created_at)
SELECT CASE i % 3 WHEN 0 THEN 'ws3.synthetic.sign_in'
                  WHEN 1 THEN 'ws3.synthetic.admin'
                  ELSE 'ws3.synthetic.audit' END,
       CASE i % 4 WHEN 0 THEN 'success' WHEN 1 THEN 'failure' WHEN 2 THEN 'denied'
                  ELSE 'indeterminate' END,
       CASE WHEN i % 5 = 0 THEN NULL ELSE md5('ws3-user:' || (((i - 1) % 200) + 1))::uuid END,
       '10000000-0000-0000-0000-000000000001',
       md5('ws3-subject:' || i),
       md5('ws3-ip:' || i),
       'ws3-req-' || i,
       md5('ws3-audit-trace:' || i),
       jsonb_build_object('synthetic', true, 'i', i),
       ts
FROM generate_series(1, 100000) i
CROSS JOIN LATERAL (
    SELECT timestamptz '2026-01-08 00:00:00+00' + (i || ' seconds')::interval AS ts
) t;

COMMIT;
ANALYZE;
