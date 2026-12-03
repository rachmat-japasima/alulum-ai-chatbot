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
} as const;
