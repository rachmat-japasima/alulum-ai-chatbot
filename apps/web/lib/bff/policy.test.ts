import assert from "node:assert/strict";
import { test } from "node:test";
import {
  KNOWLEDGE_BFF_TIMEOUT_MS,
  KNOWLEDGE_EXTRACTION_BODY_LIMIT,
  KNOWLEDGE_UPLOAD_BODY_LIMIT,
  bffRouteKind,
  isAllowedBFFRoute,
  isKnowledgeBodyCapped,
  isTrustedBFFMutation,
  isValidKnowledgeUploadAttempt,
  knowledgeLookupQueryError,
} from "./policy.ts";

const document = "22222222-2222-4222-8222-222222222222";
const adminUser = "20000000-0000-4000-8000-000000000001";
const version = "33333333-3333-4333-8333-333333333333";

const OPERATIONS: Array<{ method: string; path: string }> = [
  { method: "GET", path: "/api/v1/knowledge/intake-policy" },
  { method: "GET", path: "/api/v1/knowledge/intake-requests/key-1" },
  { method: "POST", path: "/api/v1/knowledge/documents" },
  { method: "GET", path: "/api/v1/knowledge/documents" },
  { method: "GET", path: `/api/v1/knowledge/documents/${document}` },
  { method: "GET", path: `/api/v1/knowledge/documents/${document}/versions` },
  { method: "POST", path: `/api/v1/knowledge/documents/${document}/versions` },
  { method: "GET", path: `/api/v1/knowledge/documents/${document}/versions/${version}` },
  {
    method: "GET",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/extraction`,
  },
  {
    method: "PUT",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/extraction`,
  },
  {
    method: "POST",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/review`,
  },
  {
    method: "POST",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/publish`,
  },
  {
    method: "POST",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/reprocess`,
  },
  {
    method: "GET",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/source`,
  },
  {
    method: "GET",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/preview`,
  },
  { method: "POST", path: `/api/v1/knowledge/documents/${document}/archive` },
];

test("BFF allowlist covers exactly the 16 knowledge operations", () => {
  for (const operation of OPERATIONS) {
    assert.equal(
      isAllowedBFFRoute(operation.method, operation.path),
      true,
      `${operation.method} ${operation.path}`,
    );
  }
});

test("BFF allowlist rejects wrong methods, bad IDs, and broad prefixes", () => {
  const rejected = [
    ["PUT", "/api/v1/knowledge/documents"],
    ["POST", `/api/v1/knowledge/documents/${document}`],
    ["PUT", `/api/v1/knowledge/documents/${document}/versions/${version}/review`],
    ["DELETE", `/api/v1/knowledge/documents/${document}/archive`],
    ["GET", "/api/v1/knowledge"],
    ["GET", "/api/v1/knowledge/"],
    ["GET", "/api/v1/knowledge/documents/"],
    ["GET", `/api/v1/knowledge/documents/${document}/`],
    ["GET", "/api/v1/knowledge/documents/not-a-uuid"],
    ["GET", "/api/v1/knowledge/documents/ABCDEF01-2345-4678-8ABC-ABCDEF012345"],
    ["GET", "/api/v1/knowledge/intake-requests/bad key"],
    ["GET", `/api/v1/knowledge/intake-requests/${"a".repeat(129)}`],
    ["GET", `/api/v1/knowledge/documents/${document}/versions/${version}/source/extra`],
    ["POST", `/api/v1/knowledge/documents/${document}/versions/${version}/preview`],
    ["PUT", `/api/v1/knowledge/documents/${document}/versions/${version}/preview`],
    ["DELETE", `/api/v1/knowledge/documents/${document}/versions/${version}/preview`],
    ["GET", `/api/v1/knowledge/documents/${document}/versions/${version}/preview/extra`],
    ["GET", `/api/v1/knowledge/documents/not-a-uuid/versions/${version}/preview`],
    ["GET", `/api/v1/knowledge/documents/${document}/versions/not-a-uuid/preview`],
    ["GET", "/api/v1/knowledge/preview"],
    ["GET", "/internal/v1/knowledge/search"],
  ] as const;
  for (const [method, path] of rejected) {
    assert.equal(isAllowedBFFRoute(method, path), false, `${method} ${path}`);
  }
});

test("BFF route kinds select the approved transport rules", () => {
  assert.equal(bffRouteKind("POST", "/api/v1/knowledge/documents"), "upload");
  assert.equal(
    bffRouteKind("POST", `/api/v1/knowledge/documents/${document}/versions`),
    "upload",
  );
  assert.equal(
    bffRouteKind(
      "PUT",
      `/api/v1/knowledge/documents/${document}/versions/${version}/extraction`,
    ),
    "extraction",
  );
  assert.equal(
    bffRouteKind(
      "GET",
      `/api/v1/knowledge/documents/${document}/versions/${version}/source`,
    ),
    "source",
  );
  assert.equal(
    bffRouteKind(
      "GET",
      `/api/v1/knowledge/documents/${document}/versions/${version}/preview`,
    ),
    "preview",
  );
  assert.equal(
    bffRouteKind("GET", "/api/v1/knowledge/intake-requests/key-1"),
    "lookup",
  );
  assert.equal(bffRouteKind("POST", "/api/v1/conversations"), "plain");
  assert.equal(bffRouteKind("PUT", "/api/v1/conversations"), null);
});

test("knowledge body caps are exact and absent elsewhere", () => {
  assert.equal(KNOWLEDGE_UPLOAD_BODY_LIMIT, 27_000_000);
  assert.equal(KNOWLEDGE_EXTRACTION_BODY_LIMIT, 12_582_912);
  assert.equal(KNOWLEDGE_BFF_TIMEOUT_MS, 125_000);
  assert.equal(isKnowledgeBodyCapped("upload"), 27_000_000);
  assert.equal(isKnowledgeBodyCapped("extraction"), 12_582_912);
  assert.equal(isKnowledgeBodyCapped("plain"), null);
  assert.equal(isKnowledgeBodyCapped("source"), null);
  assert.equal(isKnowledgeBodyCapped("preview"), null);
  assert.equal(isKnowledgeBodyCapped("lookup"), null);
});

test("upload attempt header accepts exactly 1 through 3", () => {
  for (const value of ["1", "2", "3"]) {
    assert.equal(isValidKnowledgeUploadAttempt(value), true, value);
  }
  for (const value of [null, "", "0", "4", "-1", "1.0", "abc", " 1", "1 "]) {
    assert.equal(isValidKnowledgeUploadAttempt(value), false, String(value));
  }
});

test("lookup query contract matches the Go operation rules", () => {
  const lookup = "/api/v1/knowledge/intake-requests/key-1";
  assert.equal(
    knowledgeLookupQueryError(lookup, new URLSearchParams("operation=create_document")),
    null,
  );
  assert.equal(
    knowledgeLookupQueryError(
      lookup,
      new URLSearchParams(`operation=create_version&document_id=${document}`),
    ),
    null,
  );
  assert.equal(
    knowledgeLookupQueryError(
      lookup,
      new URLSearchParams("operation=create_document&document_id="),
    ),
    null,
  );
  assert.equal(
    knowledgeLookupQueryError(lookup, new URLSearchParams("operation=create_version"))?.code,
    "INVALID_ID",
  );
  assert.equal(
    knowledgeLookupQueryError(
      lookup,
      new URLSearchParams("operation=create_version&document_id=nope"),
    )?.code,
    "INVALID_ID",
  );
  assert.equal(
    knowledgeLookupQueryError(
      lookup,
      new URLSearchParams(`operation=create_document&document_id=${document}`),
    )?.code,
    "INVALID_REQUEST",
  );
  assert.equal(
    knowledgeLookupQueryError(lookup, new URLSearchParams("operation=publish"))?.code,
    "INVALID_REQUEST",
  );
  assert.equal(knowledgeLookupQueryError(lookup, new URLSearchParams(""))?.code, "INVALID_REQUEST");
  assert.equal(
    knowledgeLookupQueryError(
      "/api/v1/knowledge/documents",
      new URLSearchParams("operation=publish"),
    ),
    null,
  );
});

test("BFF mutation requires exact same-origin browser metadata", () => {
  const previous = process.env.BETTER_AUTH_URL;
  process.env.BETTER_AUTH_URL = "https://app.example.test";
  try {
    const trusted = new Request("https://app.example.test/api/v1/conversations", {
      method: "POST",
      headers: {
        origin: "https://app.example.test",
        "sec-fetch-site": "same-origin",
      },
    });
    const crossSite = new Request("https://app.example.test/api/v1/conversations", {
      method: "POST",
      headers: {
        origin: "https://evil.example.test",
        "sec-fetch-site": "cross-site",
      },
    });
    const missingMetadata = new Request(
      "https://app.example.test/api/v1/conversations",
      { method: "POST" },
    );
    assert.equal(isTrustedBFFMutation(trusted), true);
    assert.equal(isTrustedBFFMutation(crossSite), false);
    assert.equal(isTrustedBFFMutation(missingMetadata), false);
    assert.equal(
      isTrustedBFFMutation(
        new Request(`https://app.example.test/api/v1/knowledge/documents/${document}`, {
          method: "GET",
        }),
      ),
      true,
    );
  } finally {
    if (previous === undefined) delete process.env.BETTER_AUTH_URL;
    else process.env.BETTER_AUTH_URL = previous;
  }
});


const ADMIN_OPERATIONS: Array<{ method: string; path: string }> = [
  { method: "GET", path: "/api/v1/admin/conversations" },
  { method: "GET", path: "/api/v1/admin/conversations/assignees" },
  { method: "GET", path: `/api/v1/admin/conversations/${document}` },
  { method: "GET", path: `/api/v1/admin/conversations/${document}/messages` },
  { method: "POST", path: `/api/v1/admin/conversations/${document}/messages` },
  { method: "POST", path: `/api/v1/admin/conversations/${document}/takeover` },
  { method: "POST", path: `/api/v1/admin/conversations/${document}/reassign` },
  { method: "POST", path: `/api/v1/admin/conversations/${document}/return-to-ai` },
  { method: "POST", path: `/api/v1/admin/conversations/${document}/unit` },
  { method: "GET", path: "/api/v1/admin/users" },
  { method: "GET", path: `/api/v1/admin/users/${adminUser}` },
  { method: "POST", path: `/api/v1/admin/users/${adminUser}/assignments` },
  { method: "PATCH", path: `/api/v1/admin/users/${adminUser}/assignments/${document}` },
  { method: "GET", path: "/api/v1/admin/access-catalog" },
  { method: "GET", path: "/api/v1/admin/audit-events" },
  { method: "GET", path: "/api/v1/admin/monitoring/snapshot" },
];

test("BFF allowlist covers exactly the 16 approved admin operations", () => {
  for (const operation of ADMIN_OPERATIONS) {
    assert.equal(isAllowedBFFRoute(operation.method, operation.path), true, `${operation.method} ${operation.path}`);
  }
  const rejected = [
    ["GET", "/api/v1/admin"],
    ["GET", "/api/v1/admin/"],
    ["GET", `/api/v1/admin/conversations/${document}/`],
    ["GET", "/api/v1/admin/conversations/not-a-uuid"],
    ["GET", `/api/v1/admin/users/${"A".repeat(36)}`],
    ["POST", "/api/v1/admin/conversations/assignees"],
    ["GET", "/api/v1/admin/conversations/assignees/"],
    ["PUT", `/api/v1/admin/conversations/${document}/messages`],
    ["DELETE", `/api/v1/admin/users/${adminUser}/assignments/${document}`],
  ] as const;
  for (const [method, path] of rejected) {
    assert.equal(isAllowedBFFRoute(method, path), false, `${method} ${path}`);
  }
});
