# Skills

Checked on 2026-12-24: skills available in the session, `~/.claude/skills`, `~/.agents/skills` and
installed plugins. This project has no `.claude/skills`. Re-check at the start of each phase.

## Installed and used

| Skill | What it is for | Phase |
|---|---|---|
| `find-skills` | Finding skills for uncovered areas | 0, then each phase start |
| `ponytail` | Keeping changes small | All |
| `github-actions-hardening` | Reviewing CI workflow files | 1, then every workflow change |
| `security-review` | Security review before merging auth, uploads or code execution | 1 to 7 |
| `code-review`, `pr-review-toolkit:review-pr` | Reviewing each branch before merge | 1 to 7 |
| `commit-commands:commit`, `commit-push-pr` | Commits and pull requests | 1 to 7 |
| `impeccable` | Lead design skill: design system, dashboard screens, critique | 4 |
| `vercel-react-best-practices` | React performance. The Next.js rules do not apply | 4 |
| `web-design-guidelines` | Accessibility and interface audit. Downloads its rules from Vercel's GitHub each run | 4, 5 |
| `emil:break-ui` | Testing screens with awful data, such as huge names and logs | 4 |
| `emil:fix-layout-shift`, `emil:animation-performance` | Meeting the CLS and 60 fps targets | 4 |
| `taste-skill:taste-copywriting` | Explaining build errors in plain words | 4, 5 |
| `dataviz` | Usage charts | 4 |
| Playwright plugin (browser tools) | Real screenshots at mobile and desktop widths | 4 to 7 |

`impeccable`, `frontend-design`, `taste-skill:design-taste-frontend` and `emil:emil-design-eng`
overlap. I use `impeccable` as the lead so four style guides do not pull in different directions.

## Left out

`threejs-*` (no 3D), `nodejs-backend-patterns` (the backend is Go), `pytest-coverage` (no Python code
of our own), `graphify` (only on request), and the office, video, Swift and Expo skills.

## Added in phase 0 (approved and installed on 2026-12-24)

I downloaded these to a temporary folder and read each `SKILL.md` and its scripts in full. I
pattern-searched the longer reference files for unexplained commands and data being sent out, and
found none, but did not read them line by line.

| Area | Skill | Installs | GitHub stars | Version read | Reason |
|---|---|---|---|---|---|
| Go | `samber/cc-skills-golang@golang-testing` | 49.1K | 4.2K | `545e9d9` | Table tests, race detector, goroutine leaks |
| Go | `samber/cc-skills-golang@golang-concurrency` | 47K | 4.2K | `545e9d9` | The reconciler, agent and log streaming are all concurrent |
| Go and database | `samber/cc-skills-golang@golang-database` | 45.5K | 4.2K | `545e9d9` | Transactions, row locks, `pgx` |
| Observability | `samber/cc-skills-golang@golang-observability` | 44.2K | 4.2K | `545e9d9` | `slog` and Prometheus |
| Database | `wshobson/agents@postgresql-table-design` | 30.8K | 44K | `dcc9d91` | Types, constraints, indexes |
| API design | `addyosmani/agent-skills@api-and-interface-design` | 97.3K | 126K | `702dac3` | Error format, pagination, idempotency |
| Docker | `docker/skills@docker-build-strategies` | 3.8K | 695 | `80c327c` | Official. Also useful for phase 5 generated Dockerfiles |
| End-to-end tests | `currents-dev/playwright-best-practices-skill@playwright-best-practices` | 124.7K | 462 | `0b75b58` | Fixtures, flaky tests, accessibility checks |
| Load testing | `grafana/skills` → `k6` | not listed in search | 343 | `8fb72a5` | Official, from the makers of k6 |

Where these conflict with `CLAUDE.md`, `CLAUDE.md` wins:

- `golang-database` says an AI must not write schemas or migrations. I will draft them, and Satyam
  reviews every one before it runs.
- `golang-observability` wants tracing and product analytics from day one. We start with logs and
  metrics only, and no third-party analytics.
- `golang-testing` and others suggest launching several agents for audits. Not by default.

### Considered and rejected

| Skill | Why not |
|---|---|
| `k6-load-testing` from other publishers | 122 installs at most; the official one exists |
| Caddy skills | One has 7K installs from an unfamiliar publisher, the rest under 200. Caddy's own docs are enough |
| `samber/cc-skills-golang@golang-security` | Good, but `security-review` already covers the area |
| Threat modelling skills | The threat model is written; none was needed |

### No extra skill needed

UI design, React performance, accessibility, security review and CI have installed skills.
Documentation: `CLAUDE.md` already sets the README rules.
