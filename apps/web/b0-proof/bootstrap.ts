import { randomBytes, randomUUID, timingSafeEqual } from "node:crypto";
import type { B0ProofAuth } from "./auth.ts";
import type { Pool } from "pg";

const BOOTSTRAP_LOCK_KEY = 0x50383442;

export class B0BootstrapError extends Error {
  readonly code: string;

  constructor(code: string) {
    super(code);
    this.name = "B0BootstrapError";
    this.code = code;
  }
}

export function bootstrapTokenMatches(actual: string, expected: string): boolean {
  const actualBytes = Buffer.from(actual);
  const expectedBytes = Buffer.from(expected);
  return actualBytes.length === expectedBytes.length && timingSafeEqual(actualBytes, expectedBytes);
}

export type BootstrapInput = {
  auth: B0ProofAuth;
  pool: Pool;
  suppliedToken: string;
  expectedToken: string;
  email: string;
  password: string;
  displayName: string;
};

export async function bootstrapInitialSuperAdmin(input: BootstrapInput): Promise<{
  applicationUserId: string;
  authUserId: string;
}> {
  const client = await input.pool.connect();
  let transactionOpen = false;

  try {
    await client.query("SELECT pg_advisory_lock($1)", [BOOTSTRAP_LOCK_KEY]);
    await client.query("BEGIN");
    transactionOpen = true;

    const completed = await client.query<{ auth_user_id: string }>(
      "SELECT auth_user_id FROM public.b0_bootstrap_state WHERE id = 1",
    );
    if (completed.rowCount) throw new B0BootstrapError("BOOTSTRAP_ALREADY_COMPLETED");

    if (!bootstrapTokenMatches(input.suppliedToken, input.expectedToken)) {
      throw new B0BootstrapError("BOOTSTRAP_FORBIDDEN");
    }

    // Better Auth's admin creation API permits a trusted server process to
    // create an identity without an HTTP request context. This path is never
    // exposed by an application route.
    const created = await input.auth.api.createUser({
      body: {
        email: input.email,
        password: input.password,
        name: input.displayName,
        role: "admin",
        data: { emailVerified: true },
      },
    });

    const applicationUserId = randomUUID();
    await client.query(
      `INSERT INTO public.b0_application_users (id, auth_user_id, status, email)
       VALUES ($1, $2, 'active', $3)`,
      [applicationUserId, created.user.id, input.email.toLowerCase()],
    );
    await client.query(
      "INSERT INTO public.b0_bootstrap_state (id, auth_user_id) VALUES (1, $1)",
      [created.user.id],
    );

    await client.query("COMMIT");
    transactionOpen = false;
    return { applicationUserId, authUserId: created.user.id };
  } catch (error) {
    if (transactionOpen) await client.query("ROLLBACK").catch(() => {});
    if (error instanceof B0BootstrapError) throw error;
    throw new B0BootstrapError("BOOTSTRAP_FAILED");
  } finally {
    await client.query("SELECT pg_advisory_unlock($1)", [BOOTSTRAP_LOCK_KEY]).catch(() => {});
    client.release();
  }
}

export function createB0BootstrapToken(): string {
  return randomBytes(32).toString("base64url");
}
