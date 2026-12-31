"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import {
  ACTION_SUCCESS_HOLD_MS,
  nextActionPhase,
  type ActionPhase,
} from "@/lib/ui/action-state";

/**
 * Runs an async action and exposes pending/success phases for the tick
 * transition. Success only starts after the promise fulfils; failures return
 * to idle so the control is usable again.
 */
export function useActionPhase() {
  const [phase, setPhase] = useState<ActionPhase>("idle");
  const mounted = useRef(true);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const run = useCallback(
    async <T,>(
      task: () => Promise<T>,
      options?: { holdMs?: number },
    ): Promise<T> => {
      setPhase((current) => nextActionPhase(current, "start"));
      try {
        const value = await task();
        setPhase((current) => nextActionPhase(current, "success"));
        const holdMs = options?.holdMs ?? ACTION_SUCCESS_HOLD_MS;
        if (holdMs > 0) {
          await new Promise((resolve) => window.setTimeout(resolve, holdMs));
        }
        return value;
      } catch (error) {
        setPhase((current) => nextActionPhase(current, "failure"));
        throw error;
      } finally {
        if (mounted.current) {
          setPhase((current) => nextActionPhase(current, "reset"));
        }
      }
    },
    [],
  );

  return { phase, run, reset: () => setPhase("idle") };
}
