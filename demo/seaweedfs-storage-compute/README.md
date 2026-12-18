# PEAT: storage, compute and branch decoupling

This demo uses the SeaweedFS OpenEverest provider as PEAT's durable,
S3-compatible object store. It writes a real dataset, waits for PEAT to put the
database compute to sleep, shows that the storage objects remain available,
reconnects to a fresh compute Pod, then creates an independent PEAT branch
through OpenEverest and proves that later writes do not cross between timelines.

The demo is intentionally disposable. SeaweedFS and PEAT both run in a small
configuration and this does not demonstrate node-loss resilience, HA, backup,
or production storage operations.

## What the demo proves

```mermaid
flowchart LR
  OE[OpenEverest Instance] -->|provider-peat| DB[PEAT Database]
  DB -->|client connection| Compute[PostgreSQL compute<br/>ephemeral and wakeable]
  DB -->|pages and WAL| Storage[PEAT pageserver + safekeeper]
  Storage -->|TLS-verified path-style S3| S3[SeaweedFS S3 gateway]
  S3 --> Volume[SeaweedFS volume + filer PVCs]
  OE -->|plugin-branching| Branch[Child PEAT Instance<br/>copy-on-write timeline]
  Branch -->|parent: demo| DB
```

At the key moment:

- `Database.status.phase` stays `Ready`;
- `Database.status.awake` becomes `false`;
- PEAT has zero compute Pods;
- SeaweedFS remains running with readable S3 objects;
- a new connection creates a different compute Pod;
- the row count, table size, and dataset fingerprint match the pre-sleep values.
- a Branch resource creates a child Instance from `parent: demo`;
- a write added after the branch appears in one timeline only.

## Direct TLS to the object store

SeaweedFS exposes an HTTPS endpoint with a provider-generated CA. The demo
copies that CA into a ConfigMap in the PEAT Platform namespace and sets
`spec.objectStore.ca`. PEAT's operator, pageservers, safekeepers, storage
controller and control layer all reach SeaweedFS directly; certificate
verification is never disabled and no plaintext S3 proxy is installed.

To rotate the authority, stop the Platform, publish the replacement PEM under
a **new ConfigMap name**, patch `objectStore.ca.configMap`, then start it.
PEAT does not watch PEM content changed under the same ConfigMap name. A
missing, invalid or mismatched authority is rejected instead of falling back
to public roots or plaintext.

## Prerequisites

- Kubernetes `1.30+`
- `kubectl`, `helm`, and `jq`
- credentials for a default `StorageClass`
- access to GHCR and the public PEAT/OpenEverest release artifacts

Use an empty cluster. The `setup` phase installs OpenEverest
`2.0.0-alpha.1`, provider-seaweedfs `0.3.1`, provider-peat `0.1.2`,
plugin-branching `0.2.3`, and PEAT `release-2026-12-17`.

## Run

```bash
cd demo/seaweedfs-storage-compute
./demo.sh setup
./demo.sh prove | tee /tmp/peat-seaweedfs-demo.txt
./demo.sh verify-ca
```

The setup selects the first node by default. Set `DEMO_NODE` to choose another:

```bash
DEMO_NODE=node-name ./demo.sh setup
```

The `prove` phase writes 100,000 rows, captures the original compute Pod UID,
waits for PEAT's one-minute idle timeout, lists durable S3 prefixes while
compute is absent, reconnects, verifies the data fingerprint after wake,
creates a child PEAT branch, and proves parent/child write isolation.
`verify-ca` then proves that a running Platform refuses a store-CA change,
that an invalid replacement CA keeps it failed, and that restoring the valid
named CA recovers the Platform and its data.

For terminal recording:

```bash
asciinema rec -c './demo.sh prove' peat-compute-storage-demo.cast
```

## Blog capture points

1. OpenEverest shows `seaweedfs` and `demo` both ready.
2. SeaweedFS has `volume` and `filer` PVCs; PEAT has no compute PVC per database.
3. Before sleep, the terminal shows `awake=true` and the compute Pod UID.
4. S3 inspection shows `pageserver/`, `safekeeper/`, and
   `storage-controller/` objects.
5. After idle, PEAT is still `Ready`, but `awake=false` and `peat-compute` has
   zero Pods.
6. The reconnect report shows a different Pod UID and the same database
   fingerprint.
7. OpenEverest creates `demo-dev` from `parent: demo`; the parent and branch
   each keep only the row written after branching on its own timeline.

The demo proves branch creation and isolation. Newer branching-plugin builds
also expose PEAT native reset, restore points and rollback; Promote remains
unsupported because PEAT does not accept an arbitrary branch as an in-place
restore source.

Use [evidence/verified-output.txt](evidence/verified-output.txt) as the
sanitized baseline, not as a substitute for running the proof.

## Cleanup

```bash
./demo.sh cleanup
```

Inspect retained persistent volumes after cleanup. A storage class with
`Retain` may leave its backing storage allocated until its volume is removed.
