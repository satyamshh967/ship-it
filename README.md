# ShipIt

A small self-hosted platform for student projects: connect a GitHub repo, push code, and get a live
HTTPS address with logs and one-click rollback.

**Status: phase 1 of 7, in progress. It cannot deploy an app yet**, and there is no demo.

What works today: one command prepares an Ubuntu 24.04 machine to run untrusted containers under
gVisor, with a firewall that keeps them away from the cloud metadata address, private networks, the
machine itself, mail ports and each other. [Tests](host/firewall_test.go) check this on every pull
request, using real containers.

- [Plan, architecture and costs](docs/PLAN.md)
- [Threat model](docs/THREAT_MODEL.md)
- [Decisions and trade-offs](docs/DECISIONS.md)

## Development

You need Go 1.27, `golangci-lint` and `shellcheck`.

```sh
make -j check            # build, tests, lint and vulnerability scan
```

The isolation tests change the firewall and Docker settings, so run them on a machine you can throw
away, with Ubuntu 24.04:

```sh
sudo ./host/setup.sh
make isolation
```

## Roadmap

1. Deploy one app by hand over HTTPS
2. Deploy on every push
3. Zero-downtime releases and rollback
4. Dashboard
5. Builds without a Dockerfile, and pull request previews
6. Recovery from failures
7. Launch with 10 invited students
