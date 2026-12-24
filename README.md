# ShipIt

A small self-hosted platform for student projects: connect a GitHub repo, push code, and get a live
HTTPS address with logs and one-click rollback.

**Status: phase 1 of 7, in progress.** One command deploys a public GitHub repo that has a Dockerfile,
on a single machine. There is no dashboard, no deploy on push and no public demo yet.

> **Deploy only repos you trust for now.** Running apps are isolated, but a hostile *build* can still
> read web addresses that only the server can reach. Phase 2 moves builds to a separate, locked-down
> machine. Details are under T4 in the [threat model](docs/THREAT_MODEL.md).

## Try it

On a spare Ubuntu 24.04 machine with Go 1.27 and `make`. Setup installs Docker, gVisor and Caddy, and
changes the firewall.

```sh
git clone https://github.com/satyamshh967/ship-it && cd ship-it
make build
sudo ./host/setup.sh localhost     # or a domain whose *.domain DNS points at this machine
sudo ./bin/shipit deploy https://github.com/OWNER/REPO --name my-app
```

The app is then at `https://my-app.localhost`, using a certificate only that machine trusts. Using a real
domain should get a public certificate, but that has not been tested yet.

**Your app must** listen on `0.0.0.0` at the port in `$PORT`, answer `GET /` with a status below 500, run
without root, and write files only to `/tmp`. Files there are lost on every deploy, so keep data in an
outside database. Many stock images, such as `nginx`, expect root and will not start.

## What happens on a deploy

1. Clone the repo and build its Dockerfile.
2. Start the new version next to the old one, under gVisor: no root, no capabilities, a read-only
   filesystem, 256 MB of memory and half a CPU.
3. Wait until it answers a request, then move traffic to it and stop the old version.

If anything fails before step 3, the old version keeps running and the new one is removed.
[Tests](internal/deploy/deploy_integration_test.go) deploy seven kinds of broken app to check this. A
[separate set](host/firewall_test.go) checks that apps cannot reach the cloud metadata address, private
networks, the machine itself, mail ports or each other. Both run on every pull request.

- [Plan, architecture and costs](docs/PLAN.md)
- [Threat model](docs/THREAT_MODEL.md)
- [Decisions and trade-offs](docs/DECISIONS.md)

## Development

You need Go 1.27, `golangci-lint` and `shellcheck`.

```sh
make -j check            # build, tests, lint and vulnerability scan
```

These tests change the firewall and Docker settings, so run them on a machine you can throw
away, with Ubuntu 24.04:

```sh
sudo ./host/setup.sh localhost
make isolation           # what apps can reach
make integration         # real deploys
```

## Roadmap

1. Deploy one app by hand over HTTPS
2. Deploy on every push
3. Zero-downtime releases and rollback
4. Dashboard
5. Builds without a Dockerfile, and pull request previews
6. Recovery from failures
7. Launch with 10 invited students
