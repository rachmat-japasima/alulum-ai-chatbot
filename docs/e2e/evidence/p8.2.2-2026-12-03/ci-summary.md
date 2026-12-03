# P8.2.2 CI Evidence Summary

Repository: rachmat-japasima/alulum-ai-chatbot

Corrective PR: 6

Source branch: fix/frontend-test-discovery-node22

Head: e8c3c1cb3f216ba8367feed50f480e60eb0c434e

Base: master f23ff4051d6e5ae0ffe2065a7573251389c601bf

Workflow: CI

Run: 47095164897

Conclusion: success

Mergeability: MERGEABLE

Merge state: CLEAN

| Job | Job ID | Conclusion |
|---|---:|---|
| go-api | 144214062087 | SUCCESS |
| contracts | 144214062556 | SUCCESS |
| detect-services | 144214062653 | SUCCESS |
| frontend | 144214138451 | SUCCESS |
| agent-runtime | 144214138462 | SUCCESS |

Frontend steps:

| Step | Conclusion |
|---|---|
| npm ci | success |
| npm test | success |
| npm run lint | success |
| npm run typecheck | success |
| npm run build | success |

Frontend test output:

    # tests 46
    # pass 46
    # fail 0
    # skipped 0

The frontend job also completed the Next.js production build and generated all
12 routes.

Pull requests 4 and 5 were not modified. Their correction revalidation remains
pending because PR 6 has not been merged.
