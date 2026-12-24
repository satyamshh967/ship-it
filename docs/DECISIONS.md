# Decisions

Phase 0 decisions, approved on 2026-12-24. D1 to D3 change the original brief.

## D1. Queue builds in PostgreSQL, not Redis Streams

- **Choice:** the `builds` table is the queue. The API claims a row with
  `SELECT ... FOR UPDATE SKIP LOCKED` and gives it a lease that expires if the builder dies.
- **Alternatives:** Redis Streams (the brief), RabbitMQ.
- **Why:** saving a build in Postgres and also adding it to Redis is two writes with no shared
  transaction. A crash between them loses a build or runs a ghost one, and fixing that needs an
  outbox table in Postgres, which is already a queue. Dropping Redis also removes a service to
  secure and back up. Builders ask the API for work, so a hostile builder never holds queue or
  database credentials.
- **When Redis is right:** if learning Redis Streams is itself a goal. Then we keep it and add the outbox.
- **At 100x:** claiming is not the limit; builder machines are. Frequent polling and dead rows in
  the table would need attention first.

## D2. Caddy for TLS, plus a small Go router behind it

- **Choice:** Caddy handles HTTPS and certificates with a config that does not change on deploys.
  Behind it, our own router maps a hostname to a container.
- **Alternatives:** Caddy alone with API updates, Traefik alone.
- **Why Caddy over Traefik:** certificates on demand for custom domains, after asking our API whether
  the domain is allowed ([docs](https://caddyserver.com/docs/caddyfile/options)). That is exactly the
  custom domain feature. Traefik's main strength, discovering containers through the Docker socket,
  is something we do not want on an internet-facing machine.
- **Why a router too:** Caddy forcibly closes WebSockets whenever its config reloads, unless a delay
  is set ([docs](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy)). With Caddy alone,
  one student's deploy would affect every other student's connections. We also need code in the
  request path for waking sleeping apps, counting open requests while draining, and the kill switch.
- **Cost:** we own code that every request passes through. It uses Go's standard `ReverseProxy` and
  gets the heaviest tests in the project.
- **At 100x:** one edge machine is a bottleneck and a single point of failure. We would need several,
  with shared certificate storage.

## D3. A fourth machine for the edge

- **Choice:** edge, control, builder and worker are separate.
- **Alternatives:** the edge on the control machine (saves about €6 a month), or on the worker.
- **Why:** on the control machine, a flood against a student app takes down the dashboard and the kill
  switch with it. On the worker, a dead worker also removes the thing that should redirect traffic.
- **At 100x:** the split still holds, with more of each machine.

## D4. Machines pull their work; the control plane never connects to them

- **Choice:** the agent asks for its desired state, compares it with what is running, fixes the
  difference and reports back. Builders ask for jobs the same way.
- **Alternatives:** the control plane sends commands over SSH or gRPC.
- **Why:** no open port on machines that run hostile code. A missed command does not matter, because
  the next comparison fixes it. Restarting any part mid-deploy is the normal case, not a special one.
- **At 100x:** thousands of agents asking every two seconds is heavy. Long polling or a stream comes next.

## D5. Docker Engine with gVisor

- **Alternatives:** containerd directly, Firecracker microVMs, Kubernetes (out of scope).
- **Why:** Docker supports gVisor as a runtime with simple setup. gVisor's `systrap` platform needs no
  hardware virtualisation, so ordinary cloud VMs work. Firecracker isolates better but needs KVM.
- **At 100x with open sign-up:** move to microVMs or bare metal. gVisor itself recommends bare metal.

## D6. A release is an image plus a set of variables, and never changes

- **Choice:** each release records an image digest and an environment revision. Rollback creates a new
  release that points at the old pair.
- **Alternatives:** roll back code only and keep today's variables.
- **Why:** a bad variable breaks an app as often as bad code, so rollback must undo both. History stays
  append-only.
- **Trade-off:** rolling back can restore an old secret. The rollback screen warns when variables differ.
- **At 100x:** image storage grows fastest. "Any earlier release" would need a retention limit.

## D7. One GitHub App for both sign-in and repo access

- **Alternatives:** a separate OAuth app for sign-in.
- **Why:** one thing to configure, users choose exactly which repos to share, and tokens last an hour.
- **Permissions:** contents read, metadata read, pull requests read, commit statuses write. The preview
  address is posted as a commit status, so we never need write access to pull requests.
- **At 100x:** GitHub's API rate limits, which are per installation.

## D8. Server-sent events and Postgres for logs

- **Alternatives:** WebSockets; Loki for storage.
- **Why:** logs flow one way, and browsers reconnect server-sent events by themselves and say where they
  stopped. Logs are stored in chunks with a size cap and 7-day retention.
- **At 100x:** logs would dominate the database. Move them to Loki or object storage first.

## D9. A separate nftables table for untrusted traffic (phase 1)

- **Choice:** our own nftables table, evaluated before Docker's rules, covering every Docker bridge.
  Docker is not allowed to start if it fails to load.
- **Alternatives:** Docker's `DOCKER-USER` chain; one network per app with no internet access.
- **Why:** Docker rewrites its own chains on every start. A drop in our table is final whatever Docker's
  rules say, and one file shows everything that is blocked.
- **What a review caught:** the first version covered only the default bridge, so a container on any
  other Docker network bypassed it. A test now covers that.
- **Trade-off:** the block list has to be kept complete. Blocking by default is safer, but students'
  apps need to reach databases and APIs we cannot list in advance.
- **At 100x:** the limit on new connections is per container, so a busy but honest app would hit it.
  It would have to become a per-app setting.

## D10. One Caddy file per app, and Docker labels as the only state (phase 1)

- **Choice:** a deploy writes `/etc/caddy/apps/NAME.caddy` and reloads Caddy. Which containers belong to
  an app is read from Docker labels.
- **Alternatives:** Caddy's admin API; a database from the start.
- **Why:** both survive a reboot without extra work, and an operator can see the whole state with `ls` and
  `docker ps`. PostgreSQL arrives in phase 2, when there is a queue to store.
- **Trade-off:** every deploy reloads Caddy, which closes other apps' WebSockets. The phase 3 router
  removes that (D2).
- **At 100x:** one deploy at a time per machine becomes the bottleneck first.

## D11. Strict containers, even though some images will not run (phase 1)

- **Choice:** always run as user 10001 with a read-only filesystem, and refuse images with a `VOLUME`.
- **Alternatives:** respect the image's own user; allow root, since gVisor contains it.
- **Why:** each limit is a layer that still holds if gVisor has a bug. Loosening a rule later is easy;
  tightening it would break apps that are already live.
- **Trade-off:** stock images that expect root fail. The error message lists the rules.
- **At 100x:** this would be the top support question. Phase 5 builds images that follow the rules.
