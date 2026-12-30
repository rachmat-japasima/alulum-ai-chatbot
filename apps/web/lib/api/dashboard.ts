export type SectionOutcome<T> =
  | { status: "ok"; value: T }
  | { status: "error"; error: unknown };

export type DashboardLoaders = {
  monitoring?: () => Promise<unknown>;
  conversations?: () => Promise<unknown>;
  knowledge?: () => Promise<unknown>;
};

export type DashboardOutcomes = {
  monitoring?: SectionOutcome<unknown>;
  conversations?: SectionOutcome<unknown>;
  knowledge?: SectionOutcome<unknown>;
};

/**
 * Loads the three independent Ringkasan sections concurrently. A rejection in
 * one section never rejects the whole page; callers map per-section errors.
 */
export async function loadDashboardSections(
  loaders: DashboardLoaders,
): Promise<DashboardOutcomes> {
  const keys = ["monitoring", "conversations", "knowledge"] as const;
  const activeKeys = keys.filter((key) => loaders[key] !== undefined);
  const settled = await Promise.allSettled(
    activeKeys.map((key) => (loaders[key] as () => Promise<unknown>)()),
  );
  const outcomes: DashboardOutcomes = {};
  activeKeys.forEach((key, index) => {
    const result = settled[index];
    outcomes[key] =
      result.status === "fulfilled"
        ? { status: "ok", value: result.value }
        : { status: "error", error: result.reason };
  });
  return outcomes;
}
