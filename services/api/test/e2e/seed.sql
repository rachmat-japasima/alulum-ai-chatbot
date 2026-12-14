-- Fixtures for the isolated full-stack E2E database. Apply after migration 12.
BEGIN;

INSERT INTO users (id, email, display_name) VALUES
  ('10000000-0000-4000-8000-000000000001', 'user-a@example.test', 'User A'),
  ('10000000-0000-4000-8000-000000000002', 'user-b@example.test', 'User B')
ON CONFLICT DO NOTHING;

INSERT INTO education_units (id, code, name, slug) VALUES
  ('11000000-0000-4000-8000-000000000001', 'UNIT-A', 'Unit A', 'unit-a'),
  ('11000000-0000-4000-8000-000000000002', 'UNIT-B', 'Unit B', 'unit-b')
ON CONFLICT DO NOTHING;

INSERT INTO channels (id, key, type, provider) VALUES
  ('7d10f15a-8147-48ca-8965-623148df5e4c', 'e2e-web', 'web', 'e2e')
ON CONFLICT DO NOTHING;

INSERT INTO permissions (id, key, resource, action) VALUES
  ('12000000-0000-4000-8000-000000000001', 'education_units.read', 'education_units', 'read'),
  ('12000000-0000-4000-8000-000000000002', 'conversations.create', 'conversations', 'create'),
  ('12000000-0000-4000-8000-000000000003', 'conversations.read', 'conversations', 'read'),
  ('12000000-0000-4000-8000-000000000004', 'conversations.reply', 'conversations', 'reply'),
  ('12000000-0000-4000-8000-000000000005', 'knowledge.read', 'knowledge', 'read')
ON CONFLICT DO NOTHING;

INSERT INTO roles (id, key, name) VALUES
  ('13000000-0000-4000-8000-000000000001', 'e2e-unit-a', 'E2E Unit A'),
  ('13000000-0000-4000-8000-000000000002', 'e2e-unit-b', 'E2E Unit B')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT roles.id, permissions.id
FROM roles
CROSS JOIN permissions
WHERE roles.id IN (
    '13000000-0000-4000-8000-000000000001',
    '13000000-0000-4000-8000-000000000002'
  )
  AND permissions.key IN (
    'education_units.read',
    'conversations.create',
    'conversations.read',
    'conversations.reply',
    'knowledge.read'
  )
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
  ('dd000000-0000-4000-8000-000000000002', 'Pending PPDB SD Unit A',
   '11000000-0000-4000-8000-000000000001', 'admissions', 'published',
   '10000000-0000-4000-8000-000000000001'),
  ('dd000000-0000-4000-8000-000000000003', 'Expired PPDB SD Unit A',
   '11000000-0000-4000-8000-000000000001', 'admissions', 'published',
   '10000000-0000-4000-8000-000000000001'),
  ('dd000000-0000-4000-8000-000000000004', 'Cross Unit PPDB SD',
   '11000000-0000-4000-8000-000000000002', 'admissions', 'published',
   '10000000-0000-4000-8000-000000000002')
ON CONFLICT (id) DO UPDATE SET
  title = EXCLUDED.title,
  education_unit_id = EXCLUDED.education_unit_id,
  category = EXCLUDED.category,
  status = EXCLUDED.status,
  created_by = EXCLUDED.created_by;

INSERT INTO knowledge_document_versions
  (id, document_id, version_number, status, source_object_key,
   original_filename, mime_type, created_by, published_at, approved_at,
   extracted_at, extraction, failure_code, valid_from, valid_until)
VALUES
  -- Existing PDFs remain legacy read fixtures and do not establish PDF upload support.
  ('de000000-0000-4000-8000-000000000001',
   'dd000000-0000-4000-8000-000000000001', 1, 'published',
   'knowledge/e2e-valid.pdf', 'e2e-valid.pdf', 'application/pdf',
   '10000000-0000-4000-8000-000000000001', now() - interval '2 days',
   now() - interval '2 days', now() - interval '2 days',
   'Syarat PPDB SD adalah akta kelahiran dan kartu keluarga. Dokumen harus dipublikasikan dan masih berlaku.',
   NULL,
   CURRENT_DATE - 1, CURRENT_DATE + 30),
  ('de000000-0000-4000-8000-000000000002',
   'dd000000-0000-4000-8000-000000000002', 1, 'published',
   'knowledge/e2e-pending-v1.pdf', 'e2e-pending-v1.pdf', 'application/pdf',
   '10000000-0000-4000-8000-000000000001', now() - interval '3 days',
   now() - interval '3 days', now() - interval '3 days',
   'Pending PPDB v1 tetap tersedia selama v2 menunggu review.',
   NULL,
   NULL, NULL),
  ('de000000-0000-4000-8000-000000000003',
   'dd000000-0000-4000-8000-000000000003', 1, 'published',
   'knowledge/e2e-expired.pdf', 'e2e-expired.pdf', 'application/pdf',
   '10000000-0000-4000-8000-000000000001', now() - interval '4 days',
   now() - interval '4 days', now() - interval '4 days',
   'PPDB expired tidak boleh muncul.',
   NULL,
   CURRENT_DATE - 10, CURRENT_DATE - 1),
  ('de000000-0000-4000-8000-000000000004',
   'dd000000-0000-4000-8000-000000000004', 1, 'published',
   'knowledge/e2e-cross.pdf', 'e2e-cross.pdf', 'application/pdf',
   '10000000-0000-4000-8000-000000000002', now() - interval '5 days',
   now() - interval '5 days', now() - interval '5 days',
   'PPDB cross unit tidak boleh muncul.',
   NULL,
   NULL, NULL),
  ('de000000-0000-4000-8000-000000000005',
   'dd000000-0000-4000-8000-000000000002', 2, 'pending_review',
   'knowledge/e2e-pending-v2.txt', 'e2e-pending-v2.txt', 'text/plain',
   '10000000-0000-4000-8000-000000000002', NULL, NULL,
   now() - interval '1 hour', 'Pending PPDB v2 menunggu review.',
   NULL, NULL, NULL),
  ('de000000-0000-4000-8000-000000000006',
   'dd000000-0000-4000-8000-000000000003', 2, 'failed',
   'knowledge/e2e-failed-v2.txt', 'e2e-failed-v2.txt', 'text/plain',
   '10000000-0000-4000-8000-000000000002', NULL, NULL, NULL, NULL,
   'EXTRACTION_EMPTY', NULL, NULL)
ON CONFLICT (id) DO UPDATE SET
  document_id = EXCLUDED.document_id,
  version_number = EXCLUDED.version_number,
  status = EXCLUDED.status,
  created_by = EXCLUDED.created_by,
  published_at = EXCLUDED.published_at,
  approved_at = EXCLUDED.approved_at,
  extracted_at = EXCLUDED.extracted_at,
  failure_code = EXCLUDED.failure_code,
  valid_from = EXCLUDED.valid_from,
  valid_until = EXCLUDED.valid_until;

INSERT INTO knowledge_chunks (id, version_id, sequence, content) VALUES
  ('cc000000-0000-4000-8000-000000000001',
   'de000000-0000-4000-8000-000000000001', 0,
   'Syarat PPDB SD adalah akta kelahiran dan kartu keluarga. Dokumen harus dipublikasikan dan masih berlaku.'),
  ('cc000000-0000-4000-8000-000000000002',
   'de000000-0000-4000-8000-000000000002', 0,
   'Pending PPDB v1 tetap tersedia selama v2 menunggu review.'),
  ('cc000000-0000-4000-8000-000000000003',
   'de000000-0000-4000-8000-000000000003', 0,
   'PPDB expired tidak boleh muncul.'),
  ('cc000000-0000-4000-8000-000000000004',
   'de000000-0000-4000-8000-000000000004', 0,
   'PPDB cross unit tidak boleh muncul.')
ON CONFLICT (id) DO NOTHING;

COMMIT;
