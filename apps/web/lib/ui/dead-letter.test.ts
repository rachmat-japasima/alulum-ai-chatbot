import assert from "node:assert/strict";
import { test } from "node:test";
import {
  formatCurrentDeadLetter,
  formatDeadLetterAge,
} from "./dead-letter.ts";

test("current dead-letter summary distinguishes no rows from degraded rows", () => {
  assert.equal(
    formatCurrentDeadLetter({ count: 0, oldestAgeSeconds: null }),
    "Dead-letter saat ini: 0 · tidak ada",
  );
  assert.equal(
    formatCurrentDeadLetter({ count: 2, oldestAgeSeconds: 900 }),
    "Dead-letter saat ini: 2 · tertua 15 mnt",
  );
});

test("current dead-letter summary keeps count when age metric is missing", () => {
  assert.equal(
    formatCurrentDeadLetter({ count: 3, oldestAgeSeconds: null }),
    "Dead-letter saat ini: 3 · umur tertua tidak tersedia",
  );
});

test("dead-letter age formats ranges safely including large values", () => {
  assert.equal(formatDeadLetterAge(null), "umur tidak tersedia");
  assert.equal(formatDeadLetterAge(Number.NaN), "umur tidak tersedia");
  assert.equal(formatDeadLetterAge(Number.POSITIVE_INFINITY), "umur tidak tersedia");
  assert.equal(formatDeadLetterAge(-5), "umur tidak tersedia");
  assert.equal(formatDeadLetterAge(0), "0 dtk");
  assert.equal(formatDeadLetterAge(45), "45 dtk");
  assert.equal(formatDeadLetterAge(90), "1 mnt");
  assert.equal(formatDeadLetterAge(3600), "1 jam");
  assert.equal(formatDeadLetterAge(90000), "1 hari");
  assert.equal(formatDeadLetterAge(86400000), "1000 hari");
});
