import { redirect } from "next/navigation";
import { getApplicationSession } from "@/lib/auth/application-session";

export default async function Home() {
  const session = await getApplicationSession();
  redirect(session ? "/dashboard" : "/login");
}
