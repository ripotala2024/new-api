# P15 — final-main delta audit checkpoint

Candidate: c2bc3a667f3be4edaa089fe60fc85880a22917b6
Private main: f95abcb3743dcf13b6eb5cfa65e44a5a140b1448
Pinned main: 536e4a615bbadcc23035f46c43b306b4a81fd45a

Full recursive Git trees (not the 300-path compare response), non-tree entries compared by path/blob/mode. Candidate 5010 entries, private main 4446. Recent pinned-main → current-main delta: 221 paths, 215 exact matches, six intentional source differences reviewed against current main:

| Path | Disposition |
| --- | --- |
| .github/workflows/analytics-mirror.yml | Adds PG/Redis scoped PAT receipt fixture; preserves existing steps |
| analytics-site/docs/embed-configuration.md | Adds PAT cutover, grants, scopes and deployment guidance |
| analytics-site/internal/mirror/embed.go | Adds scoped receipt authentication, legacy retirement and one-use Redis marker |
| ops-site/internal/shell/server/analytics_embed.go | Requests scoped grant for PAT, prohibits fallback and credential reflection |
| ops-site/qa/analytics-ui/embed-cache-browser.mjs | Uses mobile page locator instead of closed desktop locator |
| ops-site/internal/shell/server/error_attribution_delivery.go | Allows independently authorized station at same origin after failed authentication, prevents retry after claim |

These six dispositions are source review, not new live acceptance. Keep candidate versions. Eight PR workflows passed for the exact candidate: 47661116049, 47661116002, 47661115902, 47661116027, 47661115983, 47661116035, 47661116114, 47661115930.

Older baseline 640e3313ee9393ef37eea7d484a0c2408f56bee6 → pinned main: 934 paths; 656 exact matches against candidate, 278 differ. Of the 278, 124 now match current main exactly (superseded or deleted by later main), leaving 154 differences requiring disposition; 56 of the original 278 are web paths. Do not equate this with an unresolved Git index count. Review remaining older deltas, relocated UI/scripts and upstream-only changes before ancestry convergence.

Real candidate/current-main merge preview 47661116035: 1234 unmerged paths, 1360 conflict records, target not ancestor. Preview workflow success means evidence collection succeeded, not conflict resolution. No merge-parent creation until review is complete. No changes to application code in this checkpoint; no main merge, deployment, publication or auto-merge. Independent G1–G9 acceptance remains mandatory. CI results above apply to the pre-documentation candidate only.
