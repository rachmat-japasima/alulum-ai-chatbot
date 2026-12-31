export const MFA_REQUIRED_ROLE_KEYS = ["super_admin", "administrator"] as const;

export function rolesRequireMfa(
  roles: ReadonlyArray<{ role_key: string }>,
): boolean {
  return roles.some((role) =>
    (MFA_REQUIRED_ROLE_KEYS as readonly string[]).includes(role.role_key),
  );
}

/** Optional staff may skip onboarding MFA and disable MFA from profile. */
export function canManageOptionalMfa(
  roles: ReadonlyArray<{ role_key: string }>,
): boolean {
  return !rolesRequireMfa(roles);
}
