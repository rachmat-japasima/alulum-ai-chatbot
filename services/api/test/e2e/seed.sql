-- Fixtures for the isolated full-stack E2E database. Apply after migration 4.
BEGIN;

INSERT INTO users (id, email, display_name) VALUES
  ('10000000-0000-4000-8000-000000000001', 'user-a@example.test', 'User A'),
  ('10000000-0000-4000-8000-000000000002', 'user-b@example.test', 'User B')
ON CONFLICT (id) DO NOTHING;

INSERT INTO education_units (id, code, name, slug) VALUES
  ('11000000-0000-4000-8000-000000000001', 'UNIT-A', 'Unit A', 'unit-a'),
  ('11000000-0000-4000-8000-000000000002', 'UNIT-B', 'Unit B', 'unit-b')
ON CONFLICT (id) DO NOTHING;

INSERT INTO channels (id, key, type, provider) VALUES
  ('7d10f15a-8147-48ca-8965-623148df5e4c', 'e2e-web', 'web', 'e2e')
ON CONFLICT (id) DO NOTHING;

INSERT INTO permissions (id, key, resource, action) VALUES
  ('12000000-0000-4000-8000-000000000001', 'education_units.read', 'education_units', 'read'),
  ('12000000-0000-4000-8000-000000000002', 'conversations.create', 'conversations', 'create'),
  ('12000000-0000-4000-8000-000000000003', 'conversations.read', 'conversations', 'read'),
  ('12000000-0000-4000-8000-000000000004', 'conversations.reply', 'conversations', 'reply'),
  ('12000000-0000-4000-8000-000000000005', 'knowledge.read', 'knowledge', 'read')
ON CONFLICT (id) DO NOTHING;

INSERT INTO roles (id, key, name) VALUES
  ('13000000-0000-4000-8000-000000000001', 'e2e-unit-a', 'E2E Unit A'),
  ('13000000-0000-4000-8000-000000000002', 'e2e-unit-b', 'E2E Unit B')
ON CONFLICT (id) DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT roles.id, permissions.id
FROM roles
CROSS JOIN permissions
WHERE roles.id IN (
    '13000000-0000-4000-8000-000000000001',
    '13000000-0000-4000-8000-000000000002'
  )
  AND permissions.id BETWEEN
    '12000000-0000-4000-8000-000000000001' AND
    '12000000-0000-4000-8000-000000000005'
ON CONFLICT DO NOTHING;

INSERT INTO user_role_assignments
  (id, user_id, role_id, scope_type, status)
VALUES
  ('14000000-0000-4000-8000-000000000001',
   '10000000-0000-4000-8000-000000000001',
   '13000000-0000-4000-8000-000000000001', 'unit', 'active'),
  ('14000000-0000-4000-8000-000000000002',
   '10000000-0000-4000-8000-000000000002',
   '13000000-0000-4000-8000-000000000002', 'unit', 'active')
ON CONFLICT (id) DO NOTHING;

INSERT INTO user_role_assignment_scopes (assignment_id, education_unit_id) VALUES
  ('14000000-0000-4000-8000-000000000001', '11000000-0000-4000-8000-000000000001'),
  ('14000000-0000-4000-8000-000000000002', '11000000-0000-4000-8000-000000000002')
ON CONFLICT DO NOTHING;

INSERT INTO conversations
  (id, channel_id, owner_user_id, education_unit_id, title, status)
SELECT fixtures.id, channels.id, fixtures.owner_user_id,
       fixtures.education_unit_id, fixtures.title, 'active'
FROM (
  VALUES
    ('aa000000-0000-4000-8000-000000000001'::uuid,
     '10000000-0000-4000-8000-000000000001'::uuid,
     '11000000-0000-4000-8000-000000000001'::uuid, 'E2E valid unit A'),
    ('aa000000-0000-4000-8000-000000000002'::uuid,
     '10000000-0000-4000-8000-000000000001'::uuid,
     '11000000-0000-4000-8000-000000000002'::uuid, 'E2E cross unit'),
    ('bb000000-0000-4000-8000-000000000001'::uuid,
     '10000000-0000-4000-8000-000000000002'::uuid,
     '11000000-0000-4000-8000-000000000002'::uuid, 'E2E cross user')
) AS fixtures(id, owner_user_id, education_unit_id, title)
CROSS JOIN channels
WHERE channels.key = 'e2e-web'
ON CONFLICT (id) DO NOTHING;

INSERT INTO knowledge_documents
  (id, title, education_unit_id, category, status, created_by)
VALUES
  ('dd000000-0000-4000-8000-000000000001', 'Syarat PPDB SD Unit A',
   '11000000-0000-4000-8000-000000000001', 'admissions', 'published',
   '10000000-0000-4000-8000-000000000001'),
  ('dd000000-0000-4000-8000-000000000002', 'Draft PPDB SD Unit A',
   '11000000-0000-4000-8000-000000000001', 'admissions', 'draft',
   '10000000-0000-4000-8000-000000000001'),
  ('dd000000-0000-4000-8000-000000000003', 'Expired PPDB SD Unit A',
   '11000000-0000-4000-8000-000000000001', 'admissions', 'published',
   '10000000-0000-4000-8000-000000000001'),
  ('dd000000-0000-4000-8000-000000000004', 'Cross Unit PPDB SD',
   '11000000-0000-4000-8000-000000000002', 'admissions', 'published',
   '10000000-0000-4000-8000-000000000002')
ON CONFLICT (id) DO NOTHING;

INSERT INTO knowledge_document_versions
  (id, document_id, version_number, status, source_object_key,
   original_filename, mime_type, published_at, valid_from, valid_until)
VALUES
  ('de000000-0000-4000-8000-000000000001',
   'dd000000-0000-4000-8000-000000000001', 1, 'published',
   'knowledge/e2e-valid.pdf', 'e2e-valid.pdf', 'application/pdf', now(),
   CURRENT_DATE - 1, CURRENT_DATE + 30),
  ('de000000-0000-4000-8000-000000000002',
   'dd000000-0000-4000-8000-000000000002', 1, 'published',
   'knowledge/e2e-draft.pdf', 'e2e-draft.pdf', 'application/pdf', now(),
   NULL, NULL),
  ('de000000-0000-4000-8000-000000000003',
   'dd000000-0000-4000-8000-000000000003', 1, 'published',
   'knowledge/e2e-expired.pdf', 'e2e-expired.pdf', 'application/pdf', now(),
   CURRENT_DATE - 10, CURRENT_DATE - 1),
  ('de000000-0000-4000-8000-000000000004',
   'dd000000-0000-4000-8000-000000000004', 1, 'published',
   'knowledge/e2e-cross.pdf', 'e2e-cross.pdf', 'application/pdf', now(),
   NULL, NULL)
ON CONFLICT (id) DO NOTHING;

INSERT INTO knowledge_chunks (id, version_id, sequence, content) VALUES
  ('cc000000-0000-4000-8000-000000000001',
   'de000000-0000-4000-8000-000000000001', 0,
   'Syarat PPDB SD adalah akta kelahiran dan kartu keluarga. Dokumen harus dipublikasikan dan masih berlaku.'),
  ('cc000000-0000-4000-8000-000000000002',
   'de000000-0000-4000-8000-000000000002', 0,
   'Draft PPDB tidak boleh muncul.'),
  ('cc000000-0000-4000-8000-000000000003',
   'de000000-0000-4000-8000-000000000003', 0,
   'PPDB expired tidak boleh muncul.'),
  ('cc000000-0000-4000-8000-000000000004',
   'de000000-0000-4000-8000-000000000004', 0,
   'PPDB cross unit tidak boleh muncul.')
ON CONFLICT (id) DO NOTHING;

COMMIT;
