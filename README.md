# ShipIt

A small self-hosted platform for student projects: connect a GitHub repo, push code, and get a live
HTTPS address with logs and one-click rollback.

**Status: planning is done and nothing is built yet.** There is no demo and there are no
measurements so far.

- [Plan, architecture and costs](docs/PLAN.md)
- [Threat model](docs/THREAT_MODEL.md)
- [Decisions and trade-offs](docs/DECISIONS.md)

## Roadmap

1. Deploy one app by hand over HTTPS
2. Deploy on every push
3. Zero-downtime releases and rollback
4. Dashboard
5. Builds without a Dockerfile, and pull request previews
6. Recovery from failures
7. Launch with 10 invited students
