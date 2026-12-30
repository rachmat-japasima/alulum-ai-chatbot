import assert from "node:assert/strict";
import { test } from "node:test";
import { focusableInDrawer, nextDrawerFocus } from "./nav-focus.ts";

test("drawer Tab trap wraps forward and backward and leaves middle links alone", () => {
  assert.equal(nextDrawerFocus(3, 0, false), null);
  assert.equal(nextDrawerFocus(3, 1, false), null);
  assert.equal(nextDrawerFocus(3, 2, false), 0);
  assert.equal(nextDrawerFocus(3, 2, true), null);
  assert.equal(nextDrawerFocus(3, 1, true), null);
  assert.equal(nextDrawerFocus(3, 0, true), 2);
});

test("drawer Tab trap recovers when focus is outside or drawer is empty", () => {
  assert.equal(nextDrawerFocus(3, -1, false), 0);
  assert.equal(nextDrawerFocus(3, -1, true), 2);
  assert.equal(nextDrawerFocus(1, 0, false), 0);
  assert.equal(nextDrawerFocus(1, 0, true), 0);
  assert.equal(nextDrawerFocus(0, -1, false), null);
  assert.equal(nextDrawerFocus(0, 0, true), null);
});

test("focusableInDrawer ignores disabled and negative-tabindex elements", () => {
  const included = { disabled: false, hasAttribute: () => false, tabIndex: 0 };
  const negative = { disabled: false, hasAttribute: () => false, tabIndex: -1 };
  const disabled = { disabled: true, hasAttribute: () => true, tabIndex: 0 };
  const root = {
    querySelectorAll: () => [included, negative, disabled] as unknown as NodeListOf<HTMLElement>,
  };
  assert.deepEqual(focusableInDrawer(root), [included]);
});
