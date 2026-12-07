import type * as React from "react";
import { AppShell } from "@/components/app-shell";
import { requireApplicationSession } from "@/lib/auth/application-session";

export const dynamic = "force-dynamic";

export default async function DashboardLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  const session = await requireApplicationSession();
  return <AppShell session={session}>{children}</AppShell>;
}
