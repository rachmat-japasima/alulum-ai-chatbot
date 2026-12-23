export const PERMISSIONS = [
  "conversations.read",
  "conversations.create",
  "conversations.reply",
  "conversations.admin_read",
  "conversations.takeover",
  "conversations.reassign",
  "conversations.return_to_ai",
  "conversations.admin_reply",
  "conversations.assign_unit",
  "education_units.read",
  "knowledge.read",
  "knowledge.create",
  "knowledge.review",
  "knowledge.publish",
  "users.read",
  "users.manage",
  "roles.manage",
  "settings.manage",
  "audit.read",
  "monitoring.read",
] as const;

export type Permission = (typeof PERMISSIONS)[number];

export type Session = {
  user: { id: string; name: string; email: string };
  roles: Array<{
    role_key: string;
    scope_type: string;
    education_unit_ids?: string[];
    permissions: Permission[];
  }>;
  permissions: Permission[];
  dev: boolean;
  /** Epoch milliseconds. Expired sessions are rejected. */
  expiresAt: number;
};
