import assert from "node:assert/strict";
import { test } from "node:test";
import {
  enqueueToast,
  TOAST_DURATIONS,
  TOAST_LIMIT,
  type ToastItem,
} from "./toast.ts";

test("toast stack dedupes by key/message and moves newest to the end", () => {
  let items: ToastItem[] = [];
  items = enqueueToast(items, { tone: "success", message: "Tersimpan" }, 1);
  items = enqueueToast(items, { tone: "error", message: "Gagal" }, 2);
  items = enqueueToast(items, { tone: "success", message: "Tersimpan" }, 3);
  assert.equal(items.length, 2);
  assert.equal(items.at(-1)?.id, 3);
  assert.equal(items[0]?.message, "Gagal");
});

test("toast stack caps at the queue limit while keeping newest", () => {
  let items: ToastItem[] = [];
  for (let id = 1; id <= TOAST_LIMIT + 2; id += 1) {
    items = enqueueToast(items, { tone: "info", message: `Pesan ${id}` }, id);
  }
  assert.equal(items.length, TOAST_LIMIT);
  assert.equal(items[0]?.message, "Pesan 3");
  assert.equal(items.at(-1)?.message, "Pesan 6");
});

test("errors never auto-dismiss while success/info/warning do", () => {
  assert.equal(TOAST_DURATIONS.error, null);
  assert.ok((TOAST_DURATIONS.success ?? 0) > 0);
  assert.ok((TOAST_DURATIONS.info ?? 0) > 0);
  assert.ok((TOAST_DURATIONS.warning ?? 0) > 0);
  const item = enqueueToast([], { tone: "error", message: "Gagal" }, 1)[0];
  assert.equal(item?.duration, null);
  const custom = enqueueToast([], { tone: "success", message: "Ok", duration: 10 }, 2)[0];
  assert.equal(custom?.duration, 10);
});
