# P8.2.1 CI Evidence Summary

Repository: rachmat-japasima/alulum-ai-chatbot

## Master baseline

| Item | Result |
|---|---|
| HEAD | f23ff4051d6e5ae0ffe2065a7573251389c601bf |
| Branch protection | disabled |
| Repository rulesets | none |
| Required check contexts | none |
| CI run | 47073645952 |
| CI conclusion | failure |
| Frontend job | 144139260422, failure |
| Other jobs | detect-services, contracts, go-api, agent-runtime all success |

The frontend failure on this master push contains the same Node.js 22 error as
the two pull request runs.

## Pull request 4

| Item | Result |
|---|---|
| PR | 4 |
| Branch | fix/p8.1-litellm-mcp-dependency |
| Head | db9fa75e2155a20f6e7624b85bac9b25ab3f68c8 |
| Tested merge ref | e4d6ff8b4999fd99525ff7295de300fc1244f25d |
| Workflow | CI |
| Run | 47092394263 |
| Conclusion | failure |
| Mergeability | MERGEABLE |
| Merge state | UNSTABLE |

Jobs:

| Job | Conclusion |
|---|---|
| detect-services | success |
| contracts | success |
| go-api | success |
| frontend | failure |
| agent-runtime | success |

The agent-runtime job installed mcp 2.2.0, ran 78 pytest tests successfully,
then passed Ruff lint and format checks.

## Pull request 5

| Item | Result |
|---|---|
| PR | 5 |
| Branch | fix/p8.1-retry-message-dedup |
| Head | 70fa42d51f8ccf91d2c400124f38171f2a895f79 |
| Tested merge ref | 6ab462a4a5add7f77958fde67abd9deea4b1e9b3 |
| Workflow | CI |
| Run | 47092414573 |
| Conclusion | failure |
| Mergeability | MERGEABLE |
| Merge state | UNSTABLE |

Jobs:

| Job | Conclusion |
|---|---|
| detect-services | success |
| contracts | success |
| go-api | success |
| frontend | failure |
| agent-runtime | success |

The go-api job passed formatting, vet, migration up/down/up, PostgreSQL tests
under the race detector, and the API Docker build.

## Frontend failure

Both PRs failed at npm test:

    Error: Cannot find module '/home/runner/work/alulum-ai-chatbot/alulum-ai-chatbot/apps/web/lib'

Subsequent frontend steps were skipped:

- npm run lint
- npm run typecheck
- npm run build

Neither remediation branch changes any file under apps/web.

## Diagnosis

The tracked frontend script is:

    node --experimental-strip-types --test lib/

Node.js 26.13.1 accepted that form locally, while the CI-pinned Node.js
22.23.5 treats lib/ as a module and fails. Replacing the command with the
explicit glob:

    node --experimental-strip-types --test "lib/**/*.test.ts"

passed all 46 tests under Node.js 22.23.5 without changes to the tested source.

This is an existing frontend test harness compatibility defect. It is not
introduced by either remediation diff.
