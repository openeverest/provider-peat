# PEAT continuous-history recovery design

Status: accepted provider design for PEAT-020; implementation blocked by the
OpenEverest and PEAT API gaps listed below.  
Scope: `provider-peat` on OpenEverest v2.

## Summary

PEAT does not produce a traditional full backup. Its object store already
contains the database's page and WAL history, and a restore is a new PEAT
timeline made from a source at a timestamp or log position. The operation is
copy-on-write and leaves the source untouched.

OpenEverest should expose that model honestly:

- a **recovery point** is a lightweight, durable marker in PEAT history;
- a **point-in-time restore** creates a new OpenEverest Instance from a PEAT
  source at a time;
- a **Backup CR does not mean PEAT copied the database**;
- recovery creates a new database by default;
- in-place restore is a separate, explicitly destructive feature;
- retention is the PEAT history window, not a count of copied backup files.

The provider must not call PEAT's internal control HTTP API or duplicate a
Platform's object-store configuration to simulate a conventional backup
worker.

## Why a recovery design is needed before implementation

The existing provider already accepts `spec.parameters.parent` and
`spec.parameters.at`, so a user can create a restore as a PEAT branch. That is
not yet a production recovery contract because:

1. The OpenEverest `Backup` and `PointInTime` APIs require a `BackupStorage`.
   PEAT's store belongs to the cluster-wide `Platform`, not to an Instance, and
   duplicating that configuration in a BackupStorage creates drift and two
   authorities for one bucket.
2. PEAT's released `Database` API does not declaratively expose history
   retention or the actual earliest/latest restorable point.
3. Backup CR deletion has no native PEAT meaning today.
4. PEAT's released API supports restoring to a new database, not a released
   in-place operation.

## Product model

### Continuous history

Each live PEAT Instance has one continuous recovery stream. Its bounds are the
earliest and latest points PEAT can actually restore:

- the source is the OpenEverest Instance;
- the location is the PEAT Platform's native history, identified internally by
  tenant and timeline;
- retention is a history window, not a count of snapshots;
- a target may be `date` or `latest` through OpenEverest's
  `PointInTime` source.

`latest` means the newest point PEAT currently regards as safe to restore. It
does not promise zero data loss. The provider reports the actual bound PEAT
publishes; until PEAT publishes one, the provider must report the window as
unknown or unavailable rather than derive it from Kubernetes object age.

### Recovery point / Backup CR

An on-demand recovery point is represented by an OpenEverest `Backup` CR with
one of two implementation options:

1. **Bookmark only.** The Backup records the source Instance and a PEAT time/LSN.
   It is restorable only while the source history retains that point. This is
   cheap but a source deletion can invalidate the Backup.
2. **Pinned timeline.** The provider creates a hidden, closed PEAT Database
   from the source at the chosen point. The closed Database is the durable
   recovery point: it keeps the timeline alive, has no serving compute, and
   costs storage only for later PEAT history writes. Deleting the Backup with
   `Delete` removes the hidden Database. `Retain` leaves it recoverable
   out-of-band.

The selected option is **2, pinned timeline**. A Backup that appears Succeeded
must survive source deletion, so a bookmark-only object would be materially
misleading.

The hidden timeline name is an internal PEAT object identity, not an
OpenEverest Instance. The provider must:

- derive a deterministic, collision-safe name from the Backup UID/name;
- keep the timeline closed;
- give it an owner reference to the Backup for `Delete`;
- never present its login as a normal Instance endpoint;
- record `BackupType: "peat-recovery-point"` and the source PostgreSQL major
  version in `Backup.status.sourceMetadata`.

`StartedAt` and `CompletedAt` may be the same near-instant operation; this is
not a capacity claim. `Size` stays unset because PEAT did not copy a dataset
whose size belongs to one Backup.

### Restore from a Backup CR

Restoring a Backup creates a new target Instance whose PEAT Database is a
branch of the hidden recovery-point Database. The target keeps its own
timeline and continues independently.

Provider flow:

1. resolve the Backup's pinned PEAT recovery Database;
2. verify the source mode, PostgreSQL version, and namespace;
3. create the target Database with `parent: <recovery-database>`;
4. wait for PEAT `Ready`;
5. publish target connection details.

Deleting the source Backup does not remove a target already made from the
recovery point because PEAT's ordinary parent/child deletion rule protects the
timeline.

### Restore by PointInTime

A PointInTime restore uses the live source directly:

```yaml
spec:
  dataSource:
    type: PointInTime
    pointInTime:
      source:
        instanceRef:
          name: orders
      recoveryTarget: date
      date: "2026-12-17T12:00:00Z"
```

The provider maps this to:

```yaml
spec:
  parent: orders
  at: "2026-12-17T12:00:00Z"
```

For `latest`, the provider omits `at` and PEAT branches at the current point.
The operation is always a new Instance. Restoring into an existing Instance is
not part of PEAT-020.

Log-position targets remain a PEAT-specific primitive in
`Instance.spec.parameters.at` until OpenEverest has an engine-neutral
recovery-target extension for them. The provider must not pretend a WAL/LSN is
an RFC 3339 date.

## Retention and schedules

PEAT retention is one configurable history window per source timeline. That
window and the hidden recovery-point timelines interact as follows:

- PointInTime restore is allowed only inside the reported window.
- A Backup pins one exact point by keeping a closed recovery timeline.
- Recovery points do not create full data copies and are not counted as
  scheduled backup files.
- Deleting a recovery point with `Delete` removes its hidden PEAT Database and
  releases its retained history according to PEAT's delete hold.
- `Retain` leaves the recovery timeline for out-of-band management by removing
  the Backup owner dependency before the Backup is deleted.

The first implementation deliberately has no scheduled backup files. Schedules
may create pinned recovery-point objects, but that is only useful after the
platform can declare the history window and the provider can enforce a retention
policy without pretending each schedule owns an independent data stream.

Time-based retention is the meaningful policy. Count-based retention means
"keep N recovery-point CRs" and can be supported later as a UI convenience; it
must not be described as retaining N physical backups.

## OpenEverest API gap

OpenEverest currently requires:

- `Backup.spec.storageRef`;
- `Instance.spec.backup.storages`;
- `PointInTime.source.storageRef`;
- a `BackupStorage` whose location is an object store.

PEAT recovery history is owned by `Platform.spec.objectStore`, and the provider
does not need S3 credentials to create a timeline. A synthetic BackupStorage
would either be unconfigured or duplicate the Platform's endpoint, bucket and
Secret. Both are wrong.

Before PEAT backup implementation, OpenEverest needs a provider-managed native
history storage primitive with these generic properties:

1. A BackupClass can advertise that storage identity is provider-managed.
2. For that mode, `Backup.spec.storageRef`,
   `Instance.spec.backup.storages[].storageRef`, and
   `PointInTime.source.storageRef` may be omitted.
3. Admission resolves the native stream through the source Instance and its
   provider rather than through a BackupStorage.
4. Compatibility checks use the BackupClass/provider and PEAT's status, not an
   object-store class.
5. UI may label the stream "Provider storage" and must not offer an unrelated
   S3 picker.
6. Existing storage-backed backup classes remain unchanged.

This is a small, vendor-neutral extension useful for any engine whose durable
history already exists as part of its platform. It avoids exposing PEAT-specific
glue in OpenEverest.

## PEAT API gaps

Before the provider can satisfy the recovery contract, released PEAT needs:

1. Declarative per-Database history retention (`pitr_interval`) in the
   `Database` spec.
2. Declarative checkpoint policy (`checkpoint_timeout`) in the `Database` spec
   or an equivalent supported recovery-RPO primitive.
3. Earliest/latest restorable bounds in `Database.status`.
4. An explicit reason when a point falls outside the window.
5. Stable status identifying a closed recovery Database's timeline identity and
   its parent/source relation.
6. Stable request/answer identity for a retained recovery operation, if a
   hidden timeline must be materialized asynchronously.

The existing control-layer `POST /db/<name>/history` route is internal. The
provider must not depend on it.

## Failure and compatibility rules

- A missing source Instance, missing recovery point, expired window, or
  replica-of-replica source fails with an actionable error.
- A target source and recovery point are same-namespace unless core later adds a
  deliberate cross-namespace import contract.
- A replica may not be used as a branch/restore source; the provider names the
  primary.
- Restoring a point before a PostgreSQL major move is rejected unless PEAT
  resolves it to the retained old copy. The provider surfaces that result; it
  does not guess an old timeline name.
- A target's PostgreSQL version must match the source/recovery-point version.
- A backup does not become Succeeded until PEAT's closed recovery Database is
  Ready.
- An in-flight restore that loses its target leaves no false success; orphan
  PEAT objects are cleaned through normal owner references.

## In-place restore

In-place reset/restore is intentionally not part of this design:

- it replaces an existing serving timeline and is destructive;
- it requires a distinct confirmation workflow and maintenance severity;
- it must preserve the replaced timeline and define rollback;
- the pinned PEAT release does not provide a released stable API for it.

Once released and fenced, OpenEverest may model it as a separate Restore
operation with explicit confirmation. It must never become the default target
for `Instance.spec.dataSource` or a normal Backup restore.

## Implementation order

1. **OpenEverest extension:** native provider-managed history storage identity.
2. **PEAT release:** declarative history window and status bounds.
3. **PEAT-021:** render/provider configuration of that window and publish PITR
   status.
4. **PEAT-022:** hidden closed recovery point, Backup status, and new-Instance
   restore.
5. **PEAT-023:** optional recovery-point schedules and count/time retention
   after the underlying history policy is stable.
6. **PEAT-024:** in-place reset/restore only after a separate maintenance and
   destructive-operation design.

## Decision summary

| Question | Decision |
|---|---|
| What is a PEAT backup? | A durable closed PEAT recovery timeline, not a copied dataset. |
| Default restore shape | A new OpenEverest Instance; source is untouched. |
| Point-in-time source | Source Instance + date/latest on PEAT's native history. |
| StorageRef | Cannot be a duplicated Platform S3 object; OpenEverest needs native provider-managed history storage. |
| Retention | PEAT history window plus optional pinned recovery-point lifetime. |
| Schedules | Later; recovery points, not physical backup files. |
| Source deletion | Recovery-point timeline pins the needed history until the Backup is deleted or retained. |
| In-place restore | Separate future operation with explicit confirmation. |
| Internal PEAT HTTP history route | Never a provider dependency. |
