# Platform monorepo documents

Read the documents in this order:

1. [Architecture](ARCHITECTURE.md) defines the runtime boundaries, trusted components, and data flow.
2. [Decisions](DECISIONS.md) records accepted choices and proof-gated choices.
3. [Interfaces](INTERFACES.md) defines public, admin, runner, registry, provider, and backup contracts.
4. [Data model](DATA_MODEL.md) defines durable records, migrations, idempotency keys, and policy records.
5. [State model](STATE_MODEL.md) assigns mutable state to one owner and defines lifecycle transitions.
6. [Operations](OPERATIONS.md) defines deployment, release, backup, recovery, policy, and telemetry rules.
7. [Migration](MIGRATION.md) defines the repository and catalog cutover sequence.
8. [Capability map](CAPABILITY_MAP.md) defines delivery modules and their dependencies.
9. [Implementation plan](IMPLEMENTATION_PLAN.md) defines the landing sequence.
10. [Research](RESEARCH.md) records first-party facts and proof-gate constraints.
11. [Lease safety model](STATECHART.md) records the bounded TLA+ verification of lease safety rules.
12. [Provider policy](PROVIDER_POLICY.md) defines provider admission, egress, signal handling, and verification.

Run `powershell -ExecutionPolicy Bypass -File specs/platform-monorepo/verify-docs.ps1` after editing this directory.
