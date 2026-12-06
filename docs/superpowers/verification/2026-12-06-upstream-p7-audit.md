# P7: contract and build entry repair

Baseline 09c7e532b4dd72214f9bf02f69908aca9d15acff. No main merge or CI dispatch.

- The old contract script referenced an absent untracked resolver, treated missing verification tools as skips, used a single output file for multi-package builds, and treated most HTTP failures as success. Replace route resolution with actual Gin route registration test, require build checks, isolate scratch files, include Analytics, and make optional HTTP checks require successful JSON and collection shape. No application route or authorization changes.
- CI now explicitly tests the registration contract and builds all three integration images from the PR head rather than the synthetic merge ref, stamps revision/independent service version, and logs image IDs. No registry publishing.
- Trace uploader Dockerfile copies the two local replacement module manifests before `go mod download`, as in the root Dockerfile; GOWORK=off. The former file omitted these after upstream RelayKit/TokenKit extraction.
- Actual Go tests, image builds, live API and full-history merge preview are still pending. Do not interpret source checks as acceptance. Keep Draft, no merge, no deployment, no CI before approval.

Post-write inspection caught a malformed CI edit (duplicated job keys and truncated regex). Rebuilt CI from P6 and applied literal replacements, verified unique backend/frontend/integration-images jobs and retained make test. Both CI and shell gate require the exact named test's PASS record, rather than allowing Go's zero-matched-test success. Full workflow execution still pending.
