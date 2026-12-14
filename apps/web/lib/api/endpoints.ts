/**
 * Paths below /api/v1. Only endpoint groups documented in
 * docs/09-api-contracts.md are listed; final paths and payloads come from
 * packages/contracts/openapi once the backend publishes them.
 */
export const endpoints = {
  conversations: {
    list: "/conversations",
    detail: (id: string) => `/conversations/${encodeURIComponent(id)}`,
    messages: (id: string) => `/conversations/${encodeURIComponent(id)}/messages`,
  },
  executions: {
    detail: (id: string) => `/ai/runs/${encodeURIComponent(id)}`,
  },
  knowledge: {
    intakePolicy: "/knowledge/intake-policy",
    intakeLookup: (idempotencyKey: string) =>
      `/knowledge/intake-requests/${encodeURIComponent(idempotencyKey)}`,
    documents: "/knowledge/documents",
    document: (id: string) => `/knowledge/documents/${encodeURIComponent(id)}`,
    versions: (id: string) =>
      `/knowledge/documents/${encodeURIComponent(id)}/versions`,
    version: (id: string, versionId: string) =>
      `/knowledge/documents/${encodeURIComponent(id)}/versions/${encodeURIComponent(versionId)}`,
    extraction: (id: string, versionId: string) =>
      `/knowledge/documents/${encodeURIComponent(id)}/versions/${encodeURIComponent(versionId)}/extraction`,
    review: (id: string, versionId: string) =>
      `/knowledge/documents/${encodeURIComponent(id)}/versions/${encodeURIComponent(versionId)}/review`,
    publish: (id: string, versionId: string) =>
      `/knowledge/documents/${encodeURIComponent(id)}/versions/${encodeURIComponent(versionId)}/publish`,
    reprocess: (id: string, versionId: string) =>
      `/knowledge/documents/${encodeURIComponent(id)}/versions/${encodeURIComponent(versionId)}/reprocess`,
    source: (id: string, versionId: string) =>
      `/knowledge/documents/${encodeURIComponent(id)}/versions/${encodeURIComponent(versionId)}/source`,
    archive: (id: string) => `/knowledge/documents/${encodeURIComponent(id)}/archive`,
  },
} as const;
