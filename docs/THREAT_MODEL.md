# Threat model

Each control lists the phase that builds it. A phase is not finished until its tests pass.

Status on 2026-12-24: **the app sandbox and network isolation are built.** Passing in CI: `T2a`, `T2b`,
`T2c`, `T3a`, `T4a` (apps), `T4c`, `T8a` (apps), `T8b`, and `T4b` for Docker restarts but not yet for a
reboot. CPU and memory limits are set, but `T6a` has not been run. `T4d` is an **open hole**. Everything
else below is still a design.

ShipIt runs code written by strangers. We assume every build and every app is hostile, and that
one of them will eventually break out of its container. The design limits what they find when they do.

## What we protect, in order

1. The control plane: database, encryption key, GitHub App private key.
2. Each user's environment variables and private source code.
3. One user's app from another user's app.
4. The hosting account and the reputation of our IP addresses and app domain.

## Trust boundaries

| Zone | Trusted? | Holds |
|---|---|---|
| Control machine | Yes | Database, encryption key, GitHub App key, image registry |
| Edge machine | Partly. Faces the internet, runs no user code | TLS keys for the app domain, a DNS token for that one zone |
| Builder machine | No. Runs hostile code during builds | One job's source and short-lived tokens |
| Worker machine | No. Runs hostile code all the time | Environment variables of the apps running on it |
| User's browser | No | A session cookie for the dashboard domain only |

Rules that follow from this:

- Builder and worker **call the control plane**. It never connects to them, and they never get
  database credentials.
- Each machine has its own client certificate. The API checks that a machine asks only for jobs or
  apps assigned to it.
- The Hetzner cloud firewall does not filter private-network traffic or metadata requests
  ([FAQ](https://docs.hetzner.com/cloud/firewalls/faq/)). So the real rules are **nftables on each
  machine**; the cloud firewall is a second layer.

## The nine required threats

### T1. Malicious builds

A Dockerfile can run any command. It may attack the builder, steal another user's source, poison a
shared cache, or never finish.

- **Controls (phase 2)**
  - A fresh rootless BuildKit daemon for each build, under an unprivileged system user, stopped
    with its whole process group afterwards. No daemon is shared between users.
  - Limits per build: 10 minutes, 2 vCPU, 3 GB memory, 10 GB disk, 1 GB image.
  - Build cache is separate for each project.
  - Source is cloned **before** untrusted code starts. The GitHub token covers one repo, is
    read-only, and never enters the build.
  - The registry token can push to that one app's repository only.
  - The builder holds no long-term secrets except its machine certificate.
- **Tests**
  - `T1a` A fork bomb, a full disk and an endless `RUN` each end as a failed build; the next build passes.
  - `T1b` A build that searches the filesystem and environment for tokens finds none.
  - `T1c` Project B's build cannot read a marker left in project A's cache.
  - `T1d` One build's registry token is refused when pushing to another app.
- **Remaining risk:** builds share the builder's Linux kernel. Rootless BuildKit also needs
  unprivileged user namespaces, which Ubuntu 24.04 restricts by default
  ([docs](https://github.com/moby/buildkit/blob/master/docs/rootless.md)). A kernel exploit owns
  the builder, which is why it is a separate machine that we can rebuild from a script. Phase 2
  starts with a short trial of running build steps under gVisor as well.

### T2. Container escape

- **Controls (phase 1, tightened in phase 3)**
  - gVisor (`runsc`) for every app. The agent refuses to start a container under any other runtime.
  - Non-root user, all capabilities dropped, `no-new-privileges`, read-only root filesystem with a
    size-limited `/tmp`, no host mounts, no image `VOLUME`s (they are unlimited host storage), never the Docker socket, limits on memory, CPU and processes.
  - Automatic security updates; gVisor updated monthly.
- **Tests**
  - `T2a` From inside an app, the kernel seen is gVisor's and not the host's.
  - `T2b` Inspecting every running container confirms runtime, user, capabilities and mounts.
  - `T2c` The agent refuses to start an app when `runsc` is missing. It never falls back to `runc`.
- **Remaining risk:** gVisor recommends bare metal over VMs, with `systrap` as the platform if a VM
  is unavoidable ([guide](https://gvisor.dev/docs/user_guide/production/)), and it does not stop
  hardware side channels ([security model](https://gvisor.dev/docs/architecture_guide/security/)).
  We accept both for ten invited students. We would not for open sign-up.

### T3. One app reaching another

- **Controls (phase 3)**
  - One Docker network per app, and nftables drops traffic between app networks.
  - App ports listen only on the worker's private address and accept only the edge machine.
  - Every API query is scoped to the signed-in owner.
- **Tests**
  - `T3a` App A cannot reach app B by container address, host port or name.
  - `T3b` User A gets 404 for every endpoint using user B's IDs. The test lists the API's routes
    itself, so a new endpoint cannot be forgotten.
- **Remaining risk, cookies between sibling apps:** `a.<apps-domain>` can set a cookie for the whole
  apps domain. The usual fix is the Public Suffix List, but it usually declines projects serving
  fewer than thousands of users ([guidelines](https://github.com/publicsuffix/list/wiki/Guidelines)).
  The router removes `Domain=` from `Set-Cookie` headers (`T3c`), but JavaScript can still set such
  a cookie. We tell users to use `__Host-` cookies or a custom domain.

### T4. Cloud metadata address and private networks

- **Controls (phase 1 for apps, phase 2 for builds)**
  - nftables on worker and builder drops traffic from user code to `169.254.0.0/16`, `10.0.0.0/8`,
    `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, multicast, and the machine's own addresses.
  - IPv6 is off for user code at launch.
  - DNS uses public resolvers only.
  - No secrets in cloud-init user data, since the metadata service can return it.
  - ShipIt's own health checks connect only to the address the agent reported and never follow redirects.
- **Tests**
  - `T4a` From an app and from a build, connections to metadata, each private range, the control
    machine and the host all fail, while a public HTTPS site works.
  - `T4b` The same test passes after a reboot and after Docker restarts. Docker rewrites firewall
    rules, so this is where it would silently break.
  - `T4c` A public hostname that resolves to a private address is still blocked.
  - `T4d` `ADD http://...` in a Dockerfile cannot reach any of these addresses either.
- **Open hole, to close in phase 2:** `T4d` fails today. Docker downloads `ADD` addresses itself, outside
  the container, so the firewall does not see it. In a trial on 2026-12-24, a build read a file served
  only on the machine's own `127.0.0.1`. On a cloud server it could read the metadata address. The
  phase 2 builder runs entirely inside a filtered network. Until then, build only trusted repos.
- **Verified in phase 1:** host firewall rules do catch gVisor traffic. Without them, an app under
  gVisor reached every blocked address in `T4a`. gVisor alone does not protect the network.

### T5. Leaked environment variables

- **Controls (phase 4)**
  - AES-256-GCM, with the app and revision bound into the encryption so rows cannot be swapped.
  - The key lives in a file on the control machine, outside the database and its backups. The API
    refuses to start without it.
  - No endpoint returns a value, only names and dates.
  - Values go only to the worker running that app, over mutual TLS.
  - Values are not passed to builds. Build-time variables are a separate, clearly labelled list.
  - Pull request previews never receive production variables, and pull requests from forks are not built.
  - Exact matches of a secret's value are masked in logs.
- **Tests**
  - `T5a` Store a marker value, use every endpoint, then search responses, logs and a database dump. No match.
  - `T5b` A ciphertext copied to another app's row fails to decrypt.
  - `T5c` A preview app does not have the production marker.
  - `T5d` The API exits with a clear error when the key is missing or the wrong length.
- **Remaining risk:** someone who takes over the worker can read variables of apps running there. An
  app can also print its own secrets in a form that masking misses.

### T6. Crypto mining

Hetzner's terms prohibit mining, and a breach lets them lock access
([section 8.3](https://www.hetzner.com/legal/terms-and-conditions/)). One miner could take the
whole platform offline.

- **Controls (limits in phase 1, alerts in phase 4)**
  - Invitation only. Two apps per user, 0.5 vCPU and 256 MB each, 60 build minutes a day.
  - Alert when an app uses over 80% of its CPU limit for 30 minutes. At 2 hours it is paused
    automatically and the owner sees why.
- **Tests**
  - `T6a` A CPU-burning app stays at its limit while a neighbour's response time stays within an
    agreed bound.
  - `T6b` The same app triggers the alert, then the pause (with shortened timers).
- **Remaining risk:** slow mining under the threshold. It earns almost nothing at 0.5 vCPU.

### T7. Phishing pages

One reported page can get the entire app domain flagged by browsers.

- **Controls (domains in phase 1, the rest before phase 7)**
  - User apps use a **separately registered domain**, not a subdomain of the dashboard's.
  - Invitation only; every app is tied to a GitHub account.
  - App names containing well-known brands or words like `login` and `verify` need my approval.
  - A public report-abuse page and an `abuse@` address.
  - Kill switch per app and per user. It stops traffic at the router, stops the container and blocks
    new builds.
- **Tests**
  - `T7a` After the kill switch, the address stops serving the app within 10 seconds, and neither a
    push, a rollback nor a restart revives it.
  - `T7b` The dashboard's session cookie is never sent to an app address.
- **Remaining risk:** we respond to reports; we do not scan pages. Flagging can outlast the page.

### T8. Spam

- **Controls (phase 1)**
  - Block outgoing ports 25, 465 and 587 from user code. Hetzner blocks 25 and 465 by default but
    not 587 ([FAQ](https://docs.hetzner.com/cloud/servers/faq/)).
  - Limit new outgoing connections per app, which also slows scanning and attacks on others.
- **Tests**
  - `T8a` All three ports fail from an app and from a build.
  - `T8b` An app opening thousands of connections is limited, and its neighbour is unaffected.
- **Remaining risk:** spam through a mail provider's HTTPS API. That provider's account is the control.
- **Effect on users:** SMTP will not work. The docs and the build error helper will say so.

### T9. Forged webhooks

- **Controls (phase 2)**
  - Check `X-Hub-Signature-256` over the raw body in constant time **before** parsing. 1 MB limit.
  - The delivery ID has a unique index, so a replay is ignored.
  - The payload is only a hint: repo and installation must match a project we already know, and the
    commit is read back from GitHub.
  - Rate limit per address.
- **Tests**
  - `T9a` Missing, wrong, SHA-1-only and altered-body signatures all return 401 and create nothing.
    GitHub's [published test vector](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries) passes.
  - `T9b` The same delivery sent 20 times at once creates exactly one build.
  - `T9c` A validly signed event for an unknown installation creates nothing.

## Threats I added

| ID | Threat | Control | Test | Phase |
|---|---|---|---|---|
| T10 | Claiming someone else's GitHub installation or repo by sending its ID | Check with GitHub, as that user, that they can access it | User B submits user A's installation ID and is refused | 4 |
| T11 | Hostile log output: scripts, terminal codes, endless lines | Logs shown as text only, codes stripped, lines cut at 8 KB, 10 MB per deployment | A script tag shows as text; a log flood hits the cap and the page stays usable | 4 |
| T12 | Taking over a custom domain | A DNS TXT record with a per-project token before a domain is accepted. Certificates issued only for verified domains | An unverified domain gets no certificate; a second project cannot claim a verified one | 4 |
| T13 | Dashboard session theft or cross-site requests | `__Host-` cookie, HttpOnly, SameSite=Lax, origin check on every write, strict content security policy | A cross-origin write is refused | 4 |
| T14 | A stolen builder or worker certificate | One certificate per machine, limited to its own work, revocable | A revoked certificate is refused; the worker certificate cannot claim builds | 2 |
| T15 | Attack on ShipIt's own repo or CI | Pinned actions, minimal token permissions, branch protection, dependency scanning | Workflow review with `github-actions-hardening` before each workflow merge | 1 |

## Known gaps we accept for launch

- No protection from a large DDoS beyond what the host provides.
- Traffic from the edge to the worker is plain HTTP on the provider's private network.
- One administrator, so nobody reviews what I do. Admin actions are recorded in the audit log.

Review this file at the start of each phase and after every incident.
