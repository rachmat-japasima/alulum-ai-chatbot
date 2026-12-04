import "server-only";

import { Pool } from "pg";
import { readAppAuthConfig } from "./better-auth";

let serverPool: Pool | null = null;

export function getServerPool(): Pool {
  if (serverPool) return serverPool;
  const config = readAppAuthConfig();
  serverPool = new Pool({
    connectionString: config.databaseURL,
    max: 10,
  });
  return serverPool;
}

export async function closeServerPoolForTests(): Promise<void> {
  if (!serverPool) return;
  const current = serverPool;
  serverPool = null;
  await current.end();
}
