import assert from "node:assert/strict";
import { test } from "node:test";
import {
  accessNoticeFor,
  updateAccessNotice,
  type AccessNotice,
} from "./access-notice.ts";

const userA = "11111111-1111-1111-1111-111111111111";
const userB = "22222222-2222-2222-2222-222222222222";
const assignmentA = "assignment-a";
const assignmentB = "assignment-b";
const savedMessage = "Assignment diperbarui dan dicatat di audit.";

function savedNotice(source: string): AccessNotice {
  const notice = updateAccessNotice(null, {
    userId: userA,
    source,
    message: savedMessage,
  });
  assert.notEqual(notice, null);
  return notice as AccessNotice;
}

test("assignment success notice stays visible for the same user across reload", () => {
  const notice = savedNotice(assignmentA);
  assert.equal(accessNoticeFor(notice, userA), savedMessage);
});

test("editing or submitting another assignment form keeps the active user's notice", () => {
  const saved = savedNotice(assignmentA);
  const afterEditingOther = updateAccessNotice(saved, {
    userId: userA,
    source: assignmentB,
    message: null,
  });
  assert.equal(afterEditingOther, saved);
  assert.equal(accessNoticeFor(afterEditingOther, userA), savedMessage);

  const afterSubmittingOther = updateAccessNotice(afterEditingOther, {
    userId: userA,
    source: assignmentB,
    message: null,
  });
  assert.equal(afterSubmittingOther, saved);
  assert.equal(accessNoticeFor(afterSubmittingOther, userA), savedMessage);
});

test("editing the form that produced the notice clears only that form's notice", () => {
  const saved = savedNotice(assignmentA);
  const cleared = updateAccessNotice(saved, {
    userId: userA,
    source: assignmentA,
    message: null,
  });
  assert.equal(cleared, null);
});

test("a notice from the previous user is never visible for the active user", () => {
  const notice = savedNotice(assignmentA);
  assert.equal(accessNoticeFor(notice, userB), null);

  const clearedForOtherUser = updateAccessNotice(notice, {
    userId: userB,
    source: assignmentA,
    message: null,
  });
  assert.equal(clearedForOtherUser, notice);
  assert.equal(accessNoticeFor(clearedForOtherUser, userB), null);

  const replacedForOtherUser = updateAccessNotice(notice, {
    userId: userB,
    source: assignmentB,
    message: "Assignment dibuat dan dicatat di audit.",
  });
  assert.equal(
    accessNoticeFor(replacedForOtherUser, userB),
    "Assignment dibuat dan dicatat di audit.",
  );
  assert.equal(accessNoticeFor(replacedForOtherUser, userA), null);
});
