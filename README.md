# OpenEverest PEAT provider (MVP)

> [!WARNING]
> This is an experimental, pre-alpha provider. PEAT itself is alpha, and this
> repository does not provide an upgrade or production-support commitment.

This provider maps one OpenEverest `Instance` to one PEAT `Database` CR. PEAT's
cluster-wide `Platform` is deliberately a separate prerequisite: it owns
PostgreSQL compute, storage-controller, gateway, S3, and node-level storage
configuration.

## Compatibility

| Provider | OpenEverest | PEAT release | Kubernetes |
|---|---|---|---|
| `0.3.x` | `2.0.0-rc.1` | `release-2026-12-26` | `1.32+` |
| `0.2.x` | `2.0.0-alpha.2` | `release-2026-12-26` | `1.32+` |
| `0.1.x` | `2.0.0-alpha.1` | `release-2026-12-17` | `1.30+` |

Each chart also names the OpenEverest it is built for, in the
`openeverest.io/contract-version` annotation of its `Chart.yaml`, which
`make generate` writes. A Helm install on an OpenEverest that does not serve
that version fails, and a build applied any other way waits, unready, until
OpenEverest serves it; see [Install](#install).

## What the MVP supports

- PostgreSQL versions 18 and 19.
- The `single` topology.
- Per-Instance compute memory requests/limits and idle timeout.
- Explicit one-shot stop requests and durable close/open state.
- Read replicas through `spec.parameters.replicaOf`.
- Controlled PostgreSQL major moves with rehearsal, retry and retained-old-copy
  controls.
- Explicit and automatic warm compute rollover controls with acknowledged
  progress and switch-gap facts.
- Optional PEAT memory autoscaling bounds and applied memory-step status.
- In-place child reset and self-history restore request/status support for
  destructive operations driven by the OpenEverest branching integration.
- Optional transaction-pooled connections through PEAT PgBouncer, with direct
  and pooled endpoints both published when enabled.
- PEAT lifecycle status (`Creating`, `Ready`, `Closed`, `Moving`, `Failed`),
  including sleeping compute, applied PostgreSQL version, memory and resize
  state.
- OpenEverest connection Secrets populated from PEAT's login Secret and CA.
- Reconciliation when PEAT rotates or recreates its login Secret or CA
  ConfigMap.
- Owner-reference cleanup when an `Instance` is deleted.

It does not expose CPU sizing, storage sizing, backups or monitoring.
In-place restore is a destructive action rather than a Backup/DataSource
default. Branching is available through the
provider's instance-wide `parent` and optional `at` parameters for integration
with the OpenEverest branching plugin. Replication uses `replicaOf`.

The supported, ignored-for-compatibility, and provider-managed fields are
defined in the [provider contract](PROVIDER_CONTRACT.md). Keep that contract in
mind before adding fields that PEAT already supports: a field is not supported
by this provider until it is both reconciled and reflected in status.

Encryption at rest is an infrastructure prerequisite, not a PEAT provider
feature. [The encryption contract](ENCRYPTION_AT_REST.md) defines the required
S3, node-disk and Kubernetes Secret posture and the fail-closed qualification
commands. PEAT does not claim transparent encryption or KMS management.

PEAT already has continuous history and point-in-time branches. The intended
OpenEverest recovery model—and the API gaps that block its implementation—are
defined in [RECOVERY_DESIGN.md](RECOVERY_DESIGN.md).

## Prerequisites

1. OpenEverest v2 CRDs and controller.
2. PEAT `release-2026-12-26` and its CRDs.
3. A ready PEAT `Platform`.

The Platform's S3 identity must support PEAT's released cache-state and
control-record paths: read, write, delete and list access in the
safekeepers' bucket folder. Keep the Platform's authentication and CA keys
outside the cluster if control-record recovery is part of the operating plan.

For a disposable evaluation only, PEAT's repository supplies
`control/examples/minio.yaml` and `control/examples/trial.yaml`. The MinIO
example has no persistent volume; do not use it for data you need to retain.
Use `make install-crds` to install the release CRDs/operator for integration
tests; the target scales the operator down so the test can drive status.

## Install

Install the PEAT operator and create its `Platform` before installing this
chart. Then:

```bash
helm install provider-peat ./charts/provider-peat \
  --namespace provider-system \
  --create-namespace
```

Set `image.repository` and `image.tag` to the provider build you want to run.
The operator is not bundled in this chart.

- With Helm or Flux, the install fails, before anything is applied, when the
  OpenEverest in the cluster does not serve the OpenEverest the chart is built
  for, and the error names the OpenEverest it needs. Argo CD, and any tool that
  applies pre-rendered manifests, renders the chart without reading the
  cluster, so that check passes there. Whichever tool applies it, a new build
  of the provider that the installed OpenEverest does not support stays running
  but unready until OpenEverest does, while the previous build, if any, keeps
  serving under the default `RollingUpdate` strategy; a Warning Event on the
  `Provider` says why (`kubectl describe provider peat`).
- To install anyway, set `compatibility.acknowledge.coreVersion` to the
  OpenEverest version the cluster runs, which the error also names. The chart
  writes it on the `Provider` and the presets as
  `openeverest.io/compatibility-acknowledged`, and the provider reads it on its
  `Provider` at startup, so it lets a held build start too. It holds on that
  release and on later ones that keep its contract, such as its patch releases,
  and expires with the first OpenEverest release that changes the contract,
  which is checked again.
- The chart sets no annotation for any tool itself: `openeverest.annotations`
  adds annotations to the `Provider`, the presets and any generated
  `BackupClass`, such as `argocd.argoproj.io/sync-wave: "-1"` to have Argo CD
  apply them before the provider's `Deployment`.

## Use

```yaml
apiVersion: core.openeverest.io/v1
kind: Instance
metadata:
  name: orders
  namespace: shop
spec:
  providerRef:
    name: peat
  version: "19"
  topology:
    type: single
  components:
    engine:
      type: postgresql
      version: "19"
      resources:
        requests:
          memory: 512Mi
        limits:
          memory: 1Gi
  parameters:
    idleAfter: 30m
    # pooled: true
    # rolloverAutomatic: true
    # rollover: maintenance-1
    # autoscaleMin: 512Mi
    # autoscaleMax: 2Gi
    # closed: true
    # stop: maintenance-1
```

The provider creates `Database/orders` in the same namespace. Once PEAT
publishes its login Secret, the provider writes `orders-conn` and
`status.connectionSecretRef` on the OpenEverest `Instance`. A PEAT database in
`Ready` may still be asleep; the first client connection wakes it.

Use the copied connection values with `sslmode=verify-full` and the copied
`ca.crt`. The provider enforces that mode on direct and pooled URIs and keeps
the Instance non-Ready when the login material or CA is missing, malformed or
expired. See [the TLS and credential model](PROVIDER_CONTRACT.md#tls-credentials-and-ca-ownership).

## Storage and compute separation demo

[`demo/seaweedfs-storage-compute`](demo/seaweedfs-storage-compute/) uses
provider-seaweedfs as PEAT's durable S3 object store. It writes 100,000 rows,
waits for compute to reach zero, lists the surviving storage objects, then
wakes a fresh PostgreSQL compute Pod and verifies the dataset fingerprint.

## Definition

| Topology | Default | Description |
|---|---|---|
| `single` | yes | One logical serverless PEAT database |

| Version | PEAT PostgreSQL |
|---|---|
| `18` | 18 |
| `19` | 19 (default) |

Source of truth: [`definition/`](definition/).

## Development

```bash
make generate
make verify
make test-unit
make test-integration-core
```

`make generate` refreshes RBAC, the generated Provider spec, and the
OpenEverest stamp in `Chart.yaml` with `templates/_openeverest_contract.tpl`
and `templates/openeverest-compat-check.yaml`. `make verify` fails when
generated files are stale — run `make generate` and commit the result — or
when the chart is not stamped with the OpenEverest the provider is built
against, which `make generate` writes from the core `go.mod` requires.

Tests cover version mapping, PEAT status parsing, connection data, and a
Chainsaw lifecycle that creates an `Instance`, simulates PEAT readiness, and
verifies owner-based cleanup. See [`test/integration/README.md`](test/integration/README.md).

### Release

The provider release is the `Chart.yaml` `appVersion`, committed before the
tag:

1. Run `make bump VERSION=X.Y.Z`, which sets `version` and `appVersion` in
   `Chart.yaml` and runs `make generate` to stamp the release into the
   Provider's `spec.release.version`. Commit the result through a pull request
   and merge it. A pre-release (`X.Y.Z-rc1`) needs its own bump commit too.
2. Tag that commit `vX.Y.Z` and push the tag. The image build and the chart
   release run `go tool provider-sdk verify --release --version X.Y.Z` first,
   and fail unless the tagged commit is stamped with `X.Y.Z` and built against
   a released OpenEverest.

## Known limitations

- PEAT is a platform operator rather than a per-database operator. Platform
  lifecycle, S3 credentials, node labels, and node-local storage must be
  managed outside this provider.
- PEAT currently rejects `storageClass` for pageserver/safekeeper storage.
- A one-node trial is useful only for experiments and cannot survive node loss.
- PEAT release images and OpenEverest provider pins are experimental; update
  them together deliberately.

## License

Apache License 2.0 — see [LICENSE](LICENSE).
