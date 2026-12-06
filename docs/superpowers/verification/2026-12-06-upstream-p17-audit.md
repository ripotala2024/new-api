# P17 — unified frontend path dispositions

Reviewed candidate 2346992311e696dad10efb965aacf68c3c25c00d; current private main f95abcb3743dcf13b6eb5cfa65e44a5a140b1448. Historical private baseline 640e3313ee9393ef37eea7d484a0c2408f56bee6. All 29 changed old default-web paths map to existing web/src paths. Three match main blob/mode exactly. Remaining 26 compared in source against current main (six locale files compared against the original baseline as well).

| Old default path (relative to web/default/src) | Disposition |
| --- | --- |
| features/bill-exports/api.ts | Keep current auth refresh/single-use request and server errors |
| features/bill-exports/components/bill-coverage-dialog.tsx | Exact |
| features/bill-exports/components/bill-export-form.tsx | Exact |
| features/bill-exports/components/bill-export-history.tsx | Pass file metadata to stream downloader |
| features/bill-exports/hooks.ts | Session/role-scoped query keys and authenticated streaming, cancel on auth change |
| features/bill-exports/index.tsx | Admin+session gate, remount on auth change |
| features/bill-exports/model.test.ts | Old URL checks replaced by dedicated download.test.ts signed-route and stream tests |
| features/bill-exports/model.ts | URL helper replaced by stricter download.ts billTicketPath |
| routes/_authenticated/bills/index.tsx | Exact |
| features/channels/components/data-table-row-actions.tsx | Retain upstream balance-query and detect-update behavior, private estimate switch with write permission |
| features/channels/lib/channel-actions.ts | Upstream error handling and private estimate mutation; upstream balance UX replaces legacy helper |
| features/channels/types.ts | Upstream expanded types plus private estimate field |
| features/usage-logs/components/common-logs-filter-bar.tsx | Scoped admin/self filters, group lookup, mobile apply, opt-in stats invalidation |
| features/usage-logs/components/common-logs-header-actions.tsx | Stats component mounted; request enabled only by opt-in |
| features/usage-logs/components/common-logs-stats.tsx | Scope-aware API, require success, opt-in query |
| features/usage-logs/components/dialogs/details-dialog.tsx | Keep upstream billing path, plugin and request rules; recovery evidence separate and optional fields guarded; admin-only diagnostics |
| features/usage-logs/constants.ts | Legacy login/manage filter types explicitly deprecated, audit page now canonical; stats opt-in replaces hard disable |
| features/usage-logs/index.tsx | Bills shortcut plus admin/self scope and login section |
| features/usage-logs/lib/format.ts | Expanded upstream billing units, cache and tool costs, historical verification helper |
| features/usage-logs/lib/utils.ts | One-hour default pinned in route; query builder moved to query-params |
| features/usage-logs/types.ts | Expanded upstream billing/diagnostic types, optional recovery fields; reject_reason nested under admin_info |
| hooks/use-sidebar-data.ts | Bills requiredRole ADMIN, audit route retained |
| i18n/locales/en.json | 44/46 changed main keys present unchanged, two obsolete estimate tooltips omitted |
| i18n/locales/fr.json | 40/40 main delta keys present unchanged |
| i18n/locales/ja.json | 40/40 main delta keys present unchanged |
| i18n/locales/ru.json | 40/40 main delta keys present unchanged |
| i18n/locales/vi.json | 40/40 main delta keys present unchanged |
| i18n/locales/zh.json | 44/46 main delta keys present; 3 whitespace-only label differences; two obsolete estimate tooltips omitted |
| i18n/static-keys.ts | Preserve bill labels and upstream auth/pricing catalog; obsolete price sorting labels absent (verify source usage separately) |

Scope: source-level migration disposition, not proof of full runtime parity. Remaining Classic semantic mapping (27 old paths) and core/non-web review still required. New log filter exposes deprecated historical records intentionally; upstream recovery must not change settlement. No claim that all historical rejection records display under the new schema. No application changes. P16 closed 28 paths, this checkpoint records 29 additional default paths (including previously reported but uncommitted 14), leaving 97 of original 154. Existing CI evidence still applies to c2bc3a66, not this docs-only SHA. No main merge or deployment.
