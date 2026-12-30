# Code from sibling projects

Some of Whisperwell comes from Gidora, another project of the same owner under
the same licence (Apache 2.0). It was copied once and changed; there is no shared
library. When a bug is fixed in one, look whether the other has it.

Copied from commit `761cc5bc9863c8d383eccb28ec3ac216fa83b85d` of
`occupysaas/gidora` (2026-12-29).

| Here | In Gidora | Changes |
|---|---|---|
| `api/` | `api/` | Only the operations for accounts, under `/whisperwell/1/`. Integer IDs, and pages with a total |
| `internal/store` | `internal/store` | One first migration with the final state of the account tables |
| `internal/httpapi`, `internal/audit` | the same | Without the branches for projects and builds |
| `internal/outbound`, `internal/s3` | the same | Names only |
| `internal/mail` | the same | Without summaries and quotes |
| `internal/files` | `internal/attachments` | Files belong to a person and not to an issue. The caller decides who may read one |
| `internal/auth` | `internal/auth` | Without SCIM, OAuth programs and pictures |
| `internal/people` | `internal/users` | Groups only, with new operations |
| `internal/server`, `cmd/whisperwell` | `internal/server`, `cmd/gidora` | Only what is above |
| `api/extract.mjs`, `web/mock/plugin.ts` | the same | Written again for Zulip's description |
| `web/` | `web/` | Components, languages, sign-in and the settings of accounts |
| `compat/`, `web/provider` | the same | Only the check with ZeroAuthy |
| `Dockerfile`, `compose.yaml`, `scripts/`, `.github/` | the same | Only what is needed here |
