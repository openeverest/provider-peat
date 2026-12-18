# Encryption at rest for provider-peat

## Support boundary

PEAT `release-2026-12-17` does **not** implement transparent data encryption,
customer-managed keys, PostgreSQL TDE, `SSE-KMS` headers, or a KMS integration.
The provider must not expose a field that claims otherwise.

A supported deployment therefore requires the infrastructure underneath PEAT
to encrypt every durable copy. The provider can verify the OpenEverest
provider's own behavior, but the cluster/platform owner must supply and prove
the storage controls below.

## Required posture

| PEAT data path | Durable storage | Required encryption control | Key owner |
|---|---|---|---|
| Pageserver layer files | S3-compatible object store and pageserver local disk | bucket default server-side encryption on a normal PUT; encrypted node/host disk | object-store service; node/cloud operator |
| Safekeeper WAL | encrypted safekeeper local disk and object-store copies | encrypted node/host disk; the bucket's default SSE policy | cloud operator; object-store service |
| Compute `scratch` and cache | node ephemeral storage | encrypted node disk; with no such guarantee, set PEAT cache to `0` and do not qualify the hostPath | node/cloud operator |
| PEAT control-record copies | S3-compatible object store | the same bucket SSE policy as pageserver data | object-store service |
| Object-store credentials and CA material | Kubernetes Secrets/ConfigMaps; etcd is the only durable store | Kubernetes API encryption at rest and KMS for the Secret encryption key | Kubernetes control-plane operator |
| Connection Secrets | OpenEverest connection Secret and PEAT login Secret | Kubernetes Secret encryption at rest; TLS in transit is separate and does not encrypt etcd | Kubernetes control-plane operator |

Minimum support claims:

- a provider release does **not** mean "encrypted at rest" by itself;
- every S3 write must inherit server-side encryption without PEAT sending a
  special client header;
- every PEAT node's local and ephemeral disks must be encrypted, including
  pageserver, safekeeper, compute cache and scratch;
- the Kubernetes control plane must encrypt Secrets at rest;
- the qualification record names the encryption mechanism, key owner,
  rotation path, recovery dependency and residual risk.

A bucket with TLS or an encrypted HTTP endpoint is not an encrypted-at-rest
control. A `StorageClass` name is not proof either; capture provider/API evidence.

## Supported qualification

Use [`hack/verify-encryption.py`](hack/verify-encryption.py) for
non-destructive, fail-closed evidence:

```bash
AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=... \
  python3 hack/verify-encryption.py s3 \
    --endpoint https://s3.example.test \
    --bucket peat-data \
    --region us-east-1

LINODE_TOKEN=... \
  python3 hack/verify-encryption.py linode-lke \
    --cluster 123456
```

The S3 check uploads a unique probe with no encryption header, reads the
`HeadObject.ServerSideEncryption` result, and deletes the probe. It passes only
when the store applied `AES256`, `aws:kms` or `aws:kms:dsse` by default. The
Linode check passes only when every LKE node pool reports
`disk_encryption: enabled`.

This proves the default for new writes. A bucket with older, unencrypted
objects requires a rewrite and per-object evidence before it is qualified.
Likewise, enabling disk encryption does not encrypt an existing node in place:
rebuild or replace its node pool and re-verify the pool evidence.

For another infrastructure, record equivalent API evidence showing default
object encryption and encrypted node/ephemeral disks. If the object store or
node operator does not expose verifiable evidence, that configuration fails
qualification; do not replace the check with documentation alone.

## Key rotation and recovery

- **S3 SSE-S3:** the object-store operator owns rotation; confirm old objects
  remain readable through the service during key changes.
- **S3 KMS:** the customer or cloud account owns the CMK. Key deletion is a
  data-loss event, and PEAT's recovery copy is not a recovery source when the
  KMS key is gone. Preserve old key versions until every object is no longer
  required.
- **Encrypted node disks:** the cloud/platform operator owns the disk key.
  Replacing a PEAT node must not require the provider to access the key;
  pageserver/safekeeper recovery proceeds only from data that reached the
  encrypted durable store.
- **Kubernetes Secret encryption:** the cluster operator owns the envelope key.
  Back up the key-recovery material separately and test that old Secrets remain
  decryptable after key rotation.

Loss of the object-store key, node-disk key or etcd encryption key cannot be
fixed by rotating a provider-peat credential. Treat it as an infrastructure
disaster with the same recovery plan and owner as that control plane.

## Explicitly not supported

- PEAT-managed PostgreSQL TDE;
- PEAT-managed application-layer encryption of pages/WAL;
- PEAT-managed SSE-KMS headers or CMK selection;
- provider-managed encryption of etcd, PVCs, hostPath, or node disks;
- a parameter or status condition that merely says "encrypted" without
  verifiable infrastructure evidence;
- MinIO/SeaweedFS/Linode/AWS object storage being encrypted merely because TLS
  or a private endpoint is configured.
