# provider-peat contract

This document is the v1 boundary between OpenEverest, `provider-peat`, and a
PEAT Platform. It describes what the provider currently owns. A PEAT feature
is not part of the OpenEverest contract until this provider reconciles it,
validates it, and reports its outcome in status.

## Scope and ownership

`provider-peat` owns one namespaced PEAT `Database` for each OpenEverest
`Instance`.

| Resource or concern | Owner |
|---|---|
| OpenEverest `Instance`, validation, status, and connection Secret | OpenEverest and `provider-peat` |
| PEAT `Database` with the same name and namespace | `provider-peat` |
| PEAT `Platform` and ordered platform upgrades | PEAT operator / cluster administrator |
| Pageserver/safekeeper placement and node-local storage | PEAT operator / cluster administrator |
| S3-compatible object storage, credentials, buckets, and encryption policy | Cluster administrator |
| Gateway DNS, external access, certificates, and network policy | PEAT operator / cluster administrator |
| Monitoring collection and alert destination | OpenEverest monitoring integration or cluster administrator |
| Kubernetes node health and underlying disk monitoring | Cluster administrator |

Encryption at rest is an external qualification requirement, not a PEAT
capability or a provider parameter. The supported component matrix, key
rotation ownership and fail-closed evidence commands are in
[`ENCRYPTION_AT_REST.md`](ENCRYPTION_AT_REST.md).

The chart installs the provider only. It does not install PEAT, create a
`Platform`, configure S3, label PEAT nodes, or provision a monitoring backend.

## Accepted Instance contract

### Fields the provider reconciles

| Instance field | Contract |
|---|---|
| `spec.providerRef.name` | Must name `peat`; core makes the provider reference immutable. |
| `spec.version` | Version bundle. Supported values are `18` and `19`; `19` is the default. |
| `spec.topology.type` | Only `single`. |
| `spec.components.engine.type` | Must be `postgresql`. |
| `spec.components.engine.version` | Must be `18` or `19`; it resolves to the PEAT PostgreSQL image catalog. |
| `spec.components.engine.resources.requests.memory` | Optional PEAT compute memory request. |
| `spec.components.engine.resources.limits.memory` | Optional PEAT compute memory limit; it must not be lower than the request. |
| `spec.parameters.parent` | Optional same-namespace OpenEverest/PEAT Database name from which to create a branch or point-in-time copy. The value is immutable in PEAT after creation. |
| `spec.parameters.at` | Optional PEAT timestamp or log position. Requires `parent`. The syntax is delegated to the pinned PEAT release. |
| `spec.parameters.replicaOf` | Optional same-namespace primary Instance to replicate. A replica is read-only and cannot be combined with `parent` or `at`. |
| `spec.parameters.idleAfter` | Optional per-Database idle duration overriding the PEAT Platform default. Uses PEAT's `s`, `m`, `h`, or `d` duration format. |
| `spec.parameters.closed` | Optional durable state. `true` closes the PEAT Database and refuses new connections; `false` or omission reopens it. |
| `spec.parameters.pooled` | Optional PEAT PgBouncer transaction-pooled address. Omitted/`false` explicitly disables pooling for the PEAT Database; `true` is refused for read replicas. |
| `spec.parameters.stop` | Optional one-shot request token. A changed token asks PEAT to stop the compute; keeping the token does not stop a later wake. |
| `spec.parameters.keepOldFor` | How long PEAT retains the old stopped PostgreSQL copy after a major move. |
| `spec.parameters.moveVerify` | PEAT move comparison mode: `counts` or `full`. |
| `spec.parameters.rehearseMove` | One-shot copy-and-compare request for a newer PostgreSQL version without switching. |
| `spec.parameters.retryMove` | One-shot retry token for a failed real move. |
| `spec.parameters.moveBack` | One-shot token for PEAT to return to the retained old copy when safe. |
| `spec.parameters.rollover` | One-shot token requesting a warm replacement of the running compute. |
| `spec.parameters.rolloverAutomatic` | Optional PEAT automatic-rollover setting. Omission leaves PEAT's default unchanged. |
| `spec.parameters.autoscaleMin` | Optional PEAT minimum compute-memory bound. Must be supplied with `autoscaleMax`. |
| `spec.parameters.autoscaleMax` | Optional PEAT maximum compute-memory bound. Must not be lower than `autoscaleMin`. |
| `spec.parameters.reset` | Action token that resets a child Database to its parent's current head in place. |
| `spec.parameters.restore` | Action object with `id`, `source`, optional `at`, and optional `preserveAs` for PEAT in-place restore. |

The provider writes this PEAT shape:

```yaml
apiVersion: peat.zabaca.com/v1alpha1
kind: Database
metadata:
  name: <Instance metadata.name>
  namespace: <Instance metadata.namespace>
spec:
  pgVersion: <18 or 19>
  parent: <optional parent>
  at: <optional timestamp or log position>
  replicaOf: <optional primary name>
  idleAfter: <optional duration>
  closed: true # only when requested
  pooled: true # only when requested
  requests:
    stop: <optional request token>
    rehearseMove: <optional version@token>
    retryMove: <optional token>
    moveBack: <optional token>
    rollover: <optional token>
    reset: <optional request token>
    restore:
      id: <operation id>
      source: <this Instance or a PEAT-preserved copy>
      at: <required for self-history>
      preserveAs: <optional retained Database name>
  keepOldFor: <optional duration>
  moveVerify: <counts or full>
  rollover:
    automatic: <optional explicit value>
  autoscale:
    min: <optional quantity>
    max: <optional quantity>
  memory:
    request: <optional quantity>
    limit: <optional quantity>
```

Fields omitted from the OpenEverest Instance are omitted from the PEAT
`Database`. The provider intentionally does not infer or write other PEAT
Database fields.

### Fields accepted for backward compatibility but currently ignored

Older provider releases did not declare `supportedFields`, so OpenEverest
accepted every core `ComponentSpec` field. To avoid rejecting an existing
Instance, this release continues to accept those fields and returns admission
warnings when they are present:

- `spec.components.engine.image`;
- `spec.components.engine.storage`;
- `spec.components.engine.replicas`;
- `spec.components.engine.schedulingPolicy`;
- `spec.components.engine.service`;
- `spec.components.engine.parameters`.

These values do not change the PEAT `Database` today. In particular, a custom
image, CPU resource, Service type, or replica count is not applied by the
provider. A `resources` block containing memory plus ignored CPU/other
resources applies the memory values and warns about the rest.

`spec.topology.parameters` and
`spec.components.engine.parameters` are different: this provider declares no
schema for either payload, so a non-empty value is rejected during validation.

OpenEverest-wide fields currently accepted but not implemented by this
provider are warned in the same way:

- `spec.backup`;
- `spec.userSecretRef`;
- `spec.monitoring`.

`spec.dataSource` is not ignored: a new Instance that sets it gets
`DataSourceReady=False` (`DataSourceUnsupported`) and no PEAT `Database`,
because an empty database would look like a completed restore. An Instance
whose `Database` already exists keeps reconciling. To seed from an existing
PEAT database, use `spec.parameters.parent` and `spec.parameters.at`.

The recovery design for these backup and data-source fields is documented in
[`RECOVERY_DESIGN.md`](RECOVERY_DESIGN.md). A PEAT Backup is a pinned
copy-on-write recovery timeline, not a physical dataset copy. Implementation is
blocked until OpenEverest supports provider-managed native history without a
duplicated BackupStorage and PEAT releases declarative recovery-window/status
fields.

Compatibility warnings are not a support promise. A field moves from this list
to the reconciled contract only when implementation, schema validation, status,
documentation, and end-to-end tests are added.

### Core fields not owned by the provider

The runtime owns `metadata`, finalization, `spec.deletionPolicy`, and the
general shape of `spec.maintenance`. This provider currently raises no
maintenance actions, so `maintenance` does not change a PEAT Database.

## Validation and transition rules

Admission and pre-sync validation guarantee:

- `engine` exists;
- `engine.type` is the provider-defined PostgreSQL type;
- the selected component and bundle versions are in the provider catalog;
- `at` has a `parent`;
- `replicaOf` is not combined with `parent` or `at`;
- `replicaOf` cannot name the Instance itself and creation-source fields are
  immutable after creation;
- PostgreSQL versions cannot be lowered; a replica cannot move independently of
  its primary; a rehearsal target must be a supported newer version.
- an Instance cannot branch from itself.
- memory requests and limits are positive; a limit is not below its request.
- a rollover token is non-empty when present.
- autoscaling bounds are both present or both absent, positive Kubernetes
  quantities, and the maximum is not below the minimum.
- reset is available only for a child; reset and restore cannot be requested
  together; replicas cannot use either action;
- a self-history restore names `at`; a retained copy cannot use the source
  Instance's name.

The provider currently delegates these rules to PEAT:

- whether `parent` resolves to a valid Database;
- whether `at` names an available history point;
- whether a PostgreSQL major-version transition is permitted;
- whether a moved Database can roll back or retain its previous version;
- whether a replica, branch, or moved Database can be used as a parent.

Do not assume that OpenEverest admission is a substitute for PEAT status.
Customers must observe `Instance.status`, PEAT `Database.status`, and the
connection Secret.

## TLS, credentials and CA ownership

There are two independent trust domains:

1. **Client PostgreSQL TLS.** PEAT creates the login Secret named by
   `Database.status.loginSecret` and publishes the client CA in the
   ConfigMap named by `Database.status.caConfigMap`. The login Secret owns the
   database user, password, host, port, database name, direct and pooled URLs,
   and connection identity. The CA ConfigMap owns the public trust anchor only.
2. **Platform object-store TLS.** `Platform.spec.objectStore.ca` is a separate
   Platform-level trust input for PEAT's S3 client. It is not copied into an
   OpenEverest database connection Secret.

The provider reads the PEAT login Secret and client CA, validates that the
required values and a currently valid CA certificate are present, and writes a
new OpenEverest connection Secret named `<Instance>-conn`. The copied Secret is
the public connection interface; the PEAT login Secret remains an internal
implementation object. The provider never writes passwords or CA data to logs,
events, errors, conditions or diagnostics.

The provider normalizes every PostgreSQL URI it publishes to
`sslmode=verify-full`, including the optional pooled URI. `sslmode=require`,
an omitted mode, or a non-PostgreSQL URI is never published. Consumers must
also set the CA supplied as `ca.crt` (for example, `PGSSLROOTCERT`) and trust
that the hostname used to connect is the one in the certificate.

| Failure | OpenEverest result |
|---|---|
| PEAT login Secret is absent or incomplete | Instance remains Progressing with `PeatTLSInvalid`; no incomplete connection Secret is published as Ready |
| PEAT CA ConfigMap or `ca.crt` is absent | Instance remains Progressing/unavailable with the missing trust input named |
| `ca.crt` contains no currently valid CA certificate | Instance remains Progressing/unavailable with `PeatTLSInvalid` and a non-secret reason |
| PEAT rotates the login Secret or CA | the owner-reference watch reconciles the OpenEverest connection Secret |
| client certificate/hostname verification fails | clients reject the connection; the provider never falls back to `require`, `prefer` or plaintext |

PEAT performs the certificate issuance and rotation. The provider does not
generate database credentials or CA keys and does not copy either into a
Platform-level object-store Secret. A PEM bundle may contain historical CAs;
it is accepted while at least one CA is valid now.

## Status and connection contract

PEAT status maps as follows:

| PEAT state | OpenEverest behavior |
|---|---|
| no Database or no phase | Progressing |
| `Creating` | Progressing |
| `Ready` with login Secret | Ready/Provisioned with a generated connection Secret; `desiredReplicas` is zero while PEAT reports the compute asleep |
| `Ready` without login Secret or named CA | Progressing |
| `Ready`, pooling requested but no pooled endpoint published | Available through the direct endpoint, with problem `PeatPooledConnectionUnavailable` |
| `Ready` with a pending memory change (`resize`) | Unchanged; the reason is in the status message and the `resize` fact |
| requested stop not yet acknowledged | Progressing; the connection facts retain the requested token until PEAT acknowledges it |
| `Closed` | Progressing, unavailable, with problem `DatabaseClosed` |
| `Moving` | Progressing |
| `Deleting` | Progressing |
| `Failed` | Failed with terminal problem `PeatDatabaseFailed` |
| unknown phase | Progressing; PEAT's phase is included in the message |

A PEAT `Ready` Database may be asleep. `Ready` means PEAT can accept and wake
the database; it does not guarantee a live compute Pod.

The connection Secret contains the PEAT login values:

- `type`: `postgresql`;
- `host`: `serviceHost`, falling back to `host`;
- `port`;
- `username`;
- `password`;
- `uri`, normalized to `sslmode=verify-full`;
- additional `database`, `serviceHost`, and, when published, `ca.crt`.
- additional `pooled` status plus `pooledHost`, `pooledServiceHost`, and
  `pooledUrl` with `sslmode=verify-full` only when pooled connections are
  enabled and published by PEAT.
- additional status facts when PEAT publishes them: `awake`, `pgVersion`,
  `memory.request`, `memory.limit`, `resize`, `stop.requested`,
  `stop.answered`, `mode`, `readOnly`, `replicaOf`, `move.from`, `move.to`,
  `move.state`, `move.verify`, `move.rehearsal`, `rollover.requested`,
  `rollover.answered`, `rollover.id`, `rollover.kind`, `rollover.state`,
  `rollover.why`, `rollover.gapMs`, `rollover.sessionsCut`, `autoscale.min`,
  `autoscale.max`, `scaled`, applied `step.*` memory facts,
  `capabilities.repoint`, `reset.requested`,
  `reset.answered`, `restore.*`, and `repoint.*` operation facts.

Only consume connection values from the OpenEverest connection Secret. Do not
read the provider's copied PEAT login Secret as a stable public interface.
The provider watches PEAT's login Secret and CA ConfigMap through their PEAT
`Database` owner references, so rotation or recreation triggers a fresh
OpenEverest connection Secret reconcile.

## Lifecycle and compatibility policy

The provider never removes an accepted Instance field in the same release in
which it declares the field unsupported:

1. Keep the field accepted and warn that it is ignored.
2. Add validation and reconciliation in a later release, or mark it
   deprecated with a documented replacement and migration window.
3. Reject a field only after the deprecation window and only when the
   OpenEverest/Provider CRD cannot preserve existing Instances otherwise.

The provider may tighten a validation rule without migration only when the
already-accepted value is invalid for every supported PEAT release and no
existing Instance can legitimately carry it.

Version and topology additions must keep existing version bundles valid. The
provider release compatibility table in `README.md` is the source of truth for
the combined OpenEverest, PEAT, and Kubernetes matrix.

## Explicitly out of scope in v1

- PEAT Platform creation or adoption;
- S3 bucket and credential management;
- node labels, PEAT storage class selection, and disk encryption;
- CPU resources, storage sizing, service exposure, or custom images;
- backup schedules, Backup/Restore CRs, and recovery-window reporting;
- Backup/DataSource-backed restore (explicit in-place reset/restore actions
  are supported separately);
- OpenEverest monitoring integrations;
- provider-level PostgreSQL encryption or KMS.

These limitations may become supported only through the versioned provider
contract above.
