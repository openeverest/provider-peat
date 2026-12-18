#!/usr/bin/env python3

import argparse
import json
import os
import sys
import urllib.request
import uuid


SUPPORTED_S3_ENCRYPTION = {"AES256", "aws:kms", "aws:kms:dsse"}


def require_encryption(client, bucket: str, key: str) -> str:
    result = client.head_object(Bucket=bucket, Key=key)
    algorithm = result.get("ServerSideEncryption")
    if algorithm not in SUPPORTED_S3_ENCRYPTION:
        raise SystemExit(
            f"FAIL: object {key!r} in bucket {bucket!r} has no supported server-side "
            f"encryption (reported: {algorithm!r})"
        )
    return algorithm


def verify_s3(args: argparse.Namespace) -> None:
    try:
        import boto3
        from botocore.config import Config
    except ImportError as exc:
        raise SystemExit("boto3 is required for S3 verification") from exc

    endpoint = args.endpoint or os.environ.get("S3_ENDPOINT_URL")
    bucket = args.bucket or os.environ.get("S3_BUCKET")
    if not endpoint or not bucket:
        raise SystemExit("--endpoint/S3_ENDPOINT_URL and --bucket/S3_BUCKET are required")

    client = boto3.client(
        "s3",
        endpoint_url=endpoint,
        region_name=args.region or os.environ.get("S3_REGION", "us-east-1"),
        aws_access_key_id=os.environ.get("AWS_ACCESS_KEY_ID"),
        aws_secret_access_key=os.environ.get("AWS_SECRET_ACCESS_KEY"),
        config=Config(s3={"addressing_style": "path"}),
    )
    key = args.probe_key or f"peat-encryption-probe/{uuid.uuid4()}"
    client.put_object(Bucket=bucket, Key=key, Body=b"peat encryption qualification\n")
    try:
        algorithm = require_encryption(client, bucket, key)
    finally:
        try:
            client.delete_object(Bucket=bucket, Key=key)
        except Exception as exc:
            print(f"WARNING: could not delete qualification object {key!r}: {exc}", file=sys.stderr)

    print(f"PASS: normal S3 PUT is encrypted at rest with {algorithm}")
    for prefix in args.verify_prefix:
        objects = client.list_objects_v2(Bucket=bucket, Prefix=prefix, MaxKeys=1).get(
            "Contents", []
        )
        if not objects:
            raise SystemExit(f"FAIL: no object found below prefix {prefix!r}")
        stored_key = objects[0]["Key"]
        stored_algorithm = require_encryption(client, bucket, stored_key)
        print(f"PASS: stored object {stored_key} uses {stored_algorithm}")


def verify_linode_lke(args: argparse.Namespace) -> None:
    token = os.environ.get("LINODE_TOKEN")
    if not token:
        raise SystemExit("LINODE_TOKEN is required for the Linode LKE check")
    base = os.environ.get("LINODE_API_URL", "https://api.linode.com/v4")
    request = urllib.request.Request(
        f"{base}/lke/clusters/{args.cluster}/pools",
        headers={"Authorization": f"Bearer {token}"},
    )
    with urllib.request.urlopen(request) as response:
        payload = json.load(response)
    pools = payload.get("data", [])
    if not pools:
        raise SystemExit("FAIL: the LKE cluster has no node pools")
    disabled = [
        str(pool.get("id"))
        for pool in pools
        if pool.get("disk_encryption") != "enabled"
    ]
    if disabled:
        raise SystemExit(
            "FAIL: these LKE node pools do not have local disk encryption enabled: "
            + ", ".join(disabled)
        )
    print(f"PASS: local disk encryption is enabled for all {len(pools)} node pools")


def main() -> None:
    parser = argparse.ArgumentParser(
        description="Fail qualification when PEAT's external storage is not encrypted at rest."
    )
    subcommands = parser.add_subparsers(dest="target", required=True)

    s3 = subcommands.add_parser("s3", help="Verify default server-side encryption on every normal object PUT")
    s3.add_argument("--endpoint")
    s3.add_argument("--bucket")
    s3.add_argument("--region")
    s3.add_argument("--probe-key")
    s3.add_argument("--verify-prefix", action="append", default=[])
    s3.set_defaults(run=verify_s3)

    linode = subcommands.add_parser("linode-lke", help="Verify LKE node-pool local disk encryption")
    linode.add_argument("--cluster", type=int, required=True)
    linode.set_defaults(run=verify_linode_lke)

    args = parser.parse_args()
    args.run(args)


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        sys.exit(130)
