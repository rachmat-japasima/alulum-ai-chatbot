DROP TABLE IF EXISTS staff_invitation_scopes;
DROP TABLE IF EXISTS staff_invitations;

DELETE FROM role_permissions
WHERE role_id = (SELECT id FROM roles WHERE key = 'authorized_staff');
DELETE FROM roles WHERE key = 'authorized_staff';

DELETE FROM role_permissions
WHERE role_id = (SELECT id FROM roles WHERE key = 'administrator')
  AND permission_id IN (
      SELECT id FROM permissions
      WHERE key IN (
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
  );
