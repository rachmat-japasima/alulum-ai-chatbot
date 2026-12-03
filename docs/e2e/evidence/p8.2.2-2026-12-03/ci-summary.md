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

PR 6 merged as d9fa1c3dd79e6a5d7b8340e5c51b2bcc1d59d1d4.

Post-fix revalidation:

| PR | Updated head | Run | Result |
|---|---|---|---|
| 4 | 0581eed6abc04ec2eda6b3b4a39cc67256945550 | 47105104164 | SUCCESS |
| 5 | 08ab8d1a60d67ab542180bb840f07c795f216fd8 | 47105106232 | SUCCESS |

Both revalidation workflows passed all five jobs and all 46 frontend tests.

Final master:

    Head: 684be26d18e3b12a1d1677d38568297b9ea3a03f
    Run: 47105844196
    Result: SUCCESS

PR 4 merged as e49077aa5731cac61ef76cbc256c3d256337f349.
PR 5 merged as 684be26d18e3b12a1d1677d38568297b9ea3a03f.
