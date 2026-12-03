export const PERMISSIONS = [
  "conversations.read",
  "conversations.reply",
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
  permissions: Permission[];
  dev: boolean;
  /** Epoch milliseconds. Expired sessions are rejected. */
  expiresAt: number;
};
