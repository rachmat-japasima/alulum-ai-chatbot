export const FOCUSABLE_SELECTOR =
  'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])';

/**
 * Keeps keyboard focus inside a modal drawer. Returns the next focus index, or
 * null when focus should stay put.
 */
export function nextDrawerFocus(
  count: number,
  activeIndex: number,
  shiftKey: boolean,
): number | null {
  if (count === 0) return null;
  if (shiftKey) {
    if (activeIndex <= 0) return count - 1;
    return null;
  }
  if (activeIndex === -1 || activeIndex >= count - 1) return 0;
  return null;
}

export function focusableInDrawer(
  root: Pick<HTMLElement, "querySelectorAll">,
): HTMLElement[] {
  return Array.from(
    root.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR),
  ).filter((element) => !element.hasAttribute("disabled") && element.tabIndex >= 0);
}
