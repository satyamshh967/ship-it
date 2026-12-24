# ShipIt plan

Status on 2026-12-24: plan approved. Nothing here is built yet.
See also [THREAT_MODEL.md](THREAT_MODEL.md), [DECISIONS.md](DECISIONS.md) and [SKILLS.md](SKILLS.md).

## Architecture

```mermaid
flowchart LR
  visitor([Visitor]) -->|HTTPS, apps domain| caddyE
  student([Student]) -->|HTTPS, dashboard domain| api
  github([GitHub]) -->|signed webhooks| api

  subgraph edge[Edge machine]
    caddyE[Caddy: TLS] --> router[Go router]
  end
  subgraph control[Control machine]
    api[Go API, reconciler, dashboard] --> pg[(PostgreSQL)]
    registry[Image registry]
    prom[Prometheus and Grafana]
  end
  subgraph builder[Builder machine]
    bagent[Build agent] --> bk[Rootless BuildKit, one per build]
  end
  subgraph worker[Worker machine]
    agent[Go agent] --> apps[Apps under gVisor]
  end

  router -->|private network| apps
  router -.->|get routes, report drained| api
  bagent -.->|claim job, send logs| api
  bagent -->|push image| registry
  agent -.->|get desired state, send status and logs| api
  agent -->|pull image by digest| registry
  registry --> s3[(Object storage: images, backups)]
```

Dotted lines are calls **into** the control plane over mutual TLS. It never connects outwards to the
other machines. The router keeps its last known routes, so apps stay up if the control plane is down.

### How a push becomes a live app

1. GitHub sends a webhook. The API checks the signature, saves the build and replies. GitHub expects an
   answer [within 10 seconds](https://docs.github.com/en/webhooks/using-webhooks/best-practices-for-using-webhooks).
2. A builder claims the build, clones the commit, builds it, and pushes the image.
3. The API creates a release and points the environment at it.
4. The agent starts the new container **next to** the old one and checks its health.
5. The router sends new requests to the new container and lets the old one finish its open requests.
6. The agent stops the old container. If step 4 fails, the old container was never touched.

GitHub [does not retry failed webhooks](https://docs.github.com/en/webhooks/testing-and-troubleshooting-webhooks/redelivering-webhooks).
So the reconciler also compares each branch's latest commit with our latest build every 10 minutes.

## Changes to the original brief (approved)

| Original brief | Now | Why, in short |
|---|---|---|
| Redis Streams queue | Queue in PostgreSQL | One write instead of two, one service fewer ([D1](DECISIONS.md)) |
| Caddy **or** Traefik | Caddy, plus a small Go router | Caddy closes WebSockets on config reload; we need our own code for waking and draining anyway ([D2](DECISIONS.md)) |
| Three separated roles | Add a fourth machine for the edge | An attack on one app must not take down the kill switch ([D3](DECISIONS.md)) |

Other gaps in the brief that I would settle now:

- **App files are temporary.** With no managed database or disks, a SQLite file disappears on every
  deploy. Students must use an outside database such as Neon or Supabase. The UI must say this before
  the first deploy, or someone will lose real data.
- **"First deploy under two minutes" depends on the student's app.** I would measure it with a fixed set
  of sample repos and publish those numbers.
- **"One-click rollback" in phase 3 is one command** until the dashboard exists in phase 4.
- **Only your own repos run until phase 7.** The isolation work spans phases 1 to 4, and strangers'
  code should wait until all of it has passed.
- **Recovering from a dead worker needs a second worker.** Phase 6 rents one by the hour. At launch,
  with one worker, recovery means rebuilding it from a script while apps are down.

## Data model

```mermaid
erDiagram
  users ||--o{ sessions : has
  users ||--o{ installations : linked_to
  users ||--o{ projects : owns
  installations ||--o{ projects : gives_access
  projects ||--o{ environments : "production and previews"
  projects ||--o{ domains : has
  projects ||--o{ builds : has
  environments ||--o{ env_revisions : has
  environments ||--o{ releases : has
  builds ||--o{ releases : produces
  env_revisions ||--o{ releases : used_by
  releases ||--o{ instances : runs_as
  nodes ||--o{ instances : hosts
```

| Table | Main columns | Rule the database enforces |
|---|---|---|
| `users` | github_id, login, role, suspended_at | One row per GitHub ID |
| `invites` | github_login, invited_by, used_at | One per login |
| `sessions` | token_hash, user_id, expires_at | Only a hash is stored |
| `installations` | github_installation_id, account | Unique installation ID |
| `projects` | owner_id, repo_id, name, branch, suspended_at, quotas | Name is globally unique: it is the address |
| `environments` | project_id, kind, pr_number, desired_release_id, live_release_id, asleep | One production per project; one preview per pull request |
| `env_revisions` | environment_id, number, key_version, ciphertext | Never updated |
| `builds` | project_id, commit_sha, status, lease_until, attempt, image_digest, error_code | One active build per environment and commit |
| `releases` | environment_id, number, build_id, env_revision_id, reason | Never updated. Reason: deploy, rollback or config |
| `instances` | release_id, node_id, state, port, last_seen_at | Port unique per node |
| `nodes` | name, role, cert_fingerprint, last_seen_at, capacity | Unique fingerprint |
| `domains` | project_id, hostname, verify_token, verified_at | A verified hostname belongs to one project |
| `webhook_deliveries` | delivery_id, event, received_at | Unique delivery ID |
| `log_chunks` | build_id or instance_id, sequence, text | Unique sequence per source |
| `usage_hourly` | project_id, hour, cpu_seconds, memory, bytes_out | One row per project and hour |
| `audit_events` | actor_id, action, target, at | Append-only |

`desired_release_id` is what should run and `live_release_id` is what does. The reconciler's whole job is
to make them equal.

## Cost

Prices were read on 2026-12-24 and exclude VAT. EU locations. Totals are for launch in phase 7.

| | Hetzner cost-optimised (preferred) | Hetzner regular, all small | DigitalOcean |
|---|---|---|---|
| Edge | CX23, 2 vCPU / 4 GB: €5.99 | CPX22, 2 / 4: €16.99 | 1 / 2: $12 |
| Control | CX23: €5.99 | CPX22: €16.99 | 2 / 4: $24 |
| Builder | CX33, 4 vCPU / 8 GB: €8.99 | CPX22: €16.99 | 2 / 4: $24 |
| Worker | CX33: €8.99 | CPX22: €16.99 | 4 / 8: $48 |
| Backups of control | about €1.10 | about €3.30 | $4.80 |
| Object storage | €6.49 | €6.49 | not checked |
| **Per month** | **about €37.55** | **about €77.75** | **about $112.80 plus storage** |

- **Main cost risk:** Hetzner's [cost-optimised](https://www.hetzner.com/cloud/cost-optimized) and
  [regular](https://www.hetzner.com/cloud/regular-performance) pages both showed these plans as "currently
  unavailable" when read automatically. Check in the Hetzner console before relying on this column.
- The 20% backup rate for Hetzner comes from a [third party](https://costgoat.com/pricing/hetzner).
  [DigitalOcean](https://www.digitalocean.com/pricing/droplets) prices are from its own page.
- A 4 GB worker may not fit 10 students with two 256 MB apps each. Not measured yet.
- **Before launch:** phases 1 to 6 need one CX23 at most (€5.99 a month), rented only while testing.
  Phase 6 also needs a second worker for a few days.
- **Domains:** two, roughly $11 to $14 a year each ([price list](https://cfdomainpricing.com/)).
- **Student pack:** it lists a free first-year [Namecheap `.me` and a Name.com domain](https://education.github.com/pack).
  The old DigitalOcean $200 credit no longer appears there.

## What you need to set up

**Before phase 1**

- [ ] **WSL2.** Not installed on this laptop. In an administrator terminal: `wsl --install -d Ubuntu-24.04`,
      then restart.
- [ ] Inside Ubuntu: Docker Engine, Go, Node and k6. I will give exact commands in phase 1.
- [ ] **Move the project out of OneDrive** to `~/code/shipit` inside Ubuntu. OneDrive would sync
      `node_modules` and build files, and Linux tools are slow on Windows folders.
- [x] A GitHub repository.
- [ ] A hosting account with billing alerts and two-factor sign-in.
- [ ] **Two separately registered domains**, for example one for the dashboard and one for apps. The apps
      domain's DNS must have an API, such as Cloudflare's free plan, for wildcard certificates.

**Before phase 2:** a GitHub App. I will give the exact settings.

**Before phase 7:** an `abuse@` address, a short acceptable-use page and privacy note, and 10 students.
Hetzner's terms make you, the customer, liable for what is published on your servers.

This laptop has 32 threads, 15.7 GB of memory and 151 GB free. Memory is the tight part: running all four
roles locally should fit, but that is not tested yet.

## Phases

| Phase | Built | Finished when |
|---|---|---|
| 1. One app by hand | Go module, CI, `shipit deploy`, gVisor, Caddy, outgoing traffic rules | A fresh VM serves a sample repo over HTTPS using only the README. T2, T4 (apps), T8 (apps) and T15 pass |
| 2. Push to deploy | Postgres, API, GitHub App, build queue, builder, cache, cancelling, commit status | A push goes live. T1, T4 and T8 (builds), T9 and T14 pass |
| 3. Zero-downtime releases | Agent, router, health checks, draining, rollback | k6 runs through a deploy and a rollback with zero failed requests. T3 passes |
| 4. Dashboard | Design system first, then sign-in, projects, logs, variables, domains, usage, kill switch | Playwright covers the main journeys, 10,000 log lines stay smooth, T5 to T7 and T10 to T13 pass |
| 5. No Dockerfile | Detection for Node, Python, Go and static sites, plus previews | Sample repos of each type deploy, and closing a pull request removes its preview |
| 6. Reliability | Sleep and wake, dead worker, restart mid-deploy, full disk | Each failure is caused on purpose in a test and its recovery time is recorded |
| 7. Launch | Four machines, two of your projects, then 10 students | 10 students host a project for a month; the first real incident has a public post-mortem |

### Phase 1 in more detail

One Go program, `shipit`, run on the server: `shipit deploy <repo-url> --name <app>`. It clones, builds, starts
the container under gVisor and tells Caddy about it. No database, API or agent yet; Docker labels hold the
state. Until phase 2 this builds and runs on one machine, with your own repos only.

First tasks, in order:

1. Repository, CI (lint, types, tests, build) and branch protection.
2. A server setup script: Docker, gVisor, firewall rules.
3. The isolation tests T2 and T4, written before the deploy command.
4. `shipit deploy`, then the README tested on a fresh VM.
