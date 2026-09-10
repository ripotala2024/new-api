# Digest — existence & status — r1 — assistant 1

Topic: gpt-6-astra on QuantumNous/new-api
Decision: whether this fork should follow upstream gpt-6-astra commits/PRs
Accessed: 2026-09-06

## Findings (claims)

1. {claim: "Upstream main contains gpt-6-astra in OpenAI ModelList and a built-in billing expression, landed as commit eb99ab1b40343c3317bb47981cccdbb2b159a5fa on 2026-09-05.", source: "https://github.com/QuantumNous/new-api/commit/eb99ab1b40343c3317bb47981cccdbb2b159a5fa", publisher: "GitHub / QuantumNous/new-api", pub_date: "2026-09-05", accessed: "2026-09-06", confidence: high, class: versions/compatibility}
2. {claim: "That billing commit has no linked GitHub Pull Request (direct push to main).", source: "https://api.github.com/repos/QuantumNous/new-api/commits/eb99ab1b40343c3317bb47981cccdbb2b159a5fa/pulls", publisher: "GitHub API", pub_date: "2026-09-05", accessed: "2026-09-06", confidence: high, class: versions/compatibility}
3. {claim: "Open unmerged PR #7211 (pdmaker, 2026-09-05) fixes IsOpenAIGPT5Model so gpt-6-astra is treated like gpt-5+: rewrite max_tokens to max_completion_tokens. State OPEN, MERGEABLE, REVIEW_REQUIRED. Author reports Azure OpenAI gpt-6-astra (2026-09-03) returns 400 if max_tokens is forwarded.", source: "https://github.com/QuantumNous/new-api/pull/7211", publisher: "GitHub / pdmaker", pub_date: "2026-09-05", accessed: "2026-09-06", confidence: high, class: versions/compatibility}
4. {claim: "No GitHub issues whose title/body match gpt-6-astra in QuantumNous/new-api.", source: "https://github.com/search?q=gpt-6-astra+repo%3AQuantumNous%2Fnew-api+type%3Aissue", publisher: "GitHub Search", pub_date: "2026-09-06", accessed: "2026-09-06", confidence: high, class: versions/compatibility}
5. {claim: "No GitHub Discussions matching gpt-6 or astra in QuantumNous/new-api (repo has 97 discussions total; search issueCount=0).", source: "GitHub GraphQL search type DISCUSSION", publisher: "GitHub", pub_date: "2026-09-06", accessed: "2026-09-06", confidence: high, class: versions/compatibility}
6. {claim: "Official gpt-6-astra list price is $10 / $50 per 1M input/output tokens, cached input $1, cache writes $12.50; prompts >272K input tokens billed 2x input/cache and 1.5x output for the whole request. Upstream builtin expr matches these numbers.", source: "https://developers.openai.com/api/docs/models/gpt-6-astra", publisher: "OpenAI", pub_date: "2026-09-06 (page current)", accessed: "2026-09-06", confidence: high, class: pricing}
7. {claim: "PR #2103 (watermark) and PR #6049 (feat gpt-5.6) matched broad 'astra'/'gpt-6' searches but are not gpt-6-astra work.", source: "https://github.com/QuantumNous/new-api/pull/2103", publisher: "GitHub Search", pub_date: "2025-10-25 / 2026-07-10", accessed: "2026-09-06", confidence: medium, class: versions/compatibility}

## Leads

- Watch PR 7211 until merge; after merge, a second follow-up of the merged SHA.
- Billing commit also adds setting/billing_setting/builtin_billing.go — a new subsystem, not a one-line model add.
- PR 7211 paths are relaykit/dto/*; older trees still use dto/.

## Looked for and did not find

- Merged PR specifically titled or scoped to gpt-6-astra (billing landed without a PR).
- Issues or Discussions named gpt-6-astra.
- Additional open PRs besides 7211 whose primary subject is gpt-6-astra (6049 is gpt-5.6).
