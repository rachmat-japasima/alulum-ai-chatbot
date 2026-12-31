export type ActionPhase = "idle" | "pending" | "success";

export const ACTION_SUCCESS_HOLD_MS = 600;

/** A tick may only appear after the server action confirmed success. */
export function nextActionPhase(
  current: ActionPhase,
  event: "start" | "success" | "failure" | "reset",
): ActionPhase {
  if (event === "start") return "pending";
  if (event === "success") return current === "pending" ? "success" : current;
  if (event === "failure" || event === "reset") return "idle";
  return current;
}
