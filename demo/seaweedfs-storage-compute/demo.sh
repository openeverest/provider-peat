#!/usr/bin/env bash

set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
KUBECTL=${KUBECTL:-kubectl}
HELM=${HELM:-helm}

require() {
	command -v "$1" >/dev/null 2>&1 || {
		echo "missing required command: $1" >&2
		exit 1
	}
}

wait_for_path() {
	local resource=$1 path=$2 expected=$3 attempts=${4:-120}
	local value
	for _ in $(seq 1 "$attempts"); do
		value=$($KUBECTL get "$resource" -o "jsonpath={$path}" 2>/dev/null || true)
		[ "$value" = "$expected" ] && return 0
		sleep 5
	done
	echo "$resource did not reach $path=$expected" >&2
	return 1
}

setup() {
	require "$KUBECTL"
	require "$HELM"
	require jq

	$KUBECTL create namespace demo-storage --dry-run=client -o yaml | $KUBECTL apply -f -
	$KUBECTL create namespace demo --dry-run=client -o yaml | $KUBECTL apply -f -

	$HELM upgrade --install everest-core \
		https://github.com/openeverest/helm-charts/releases/download/openeverest-2.0.0-alpha.1/openeverest-2.0.0-alpha.1.tgz \
		--namespace everest-system --create-namespace \
		--set controller.replicas=1 \
		--set plugins.hub.enabled=false \
		--wait --timeout 12m
	$HELM upgrade --install provider-seaweedfs \
		oci://ghcr.io/openeverest/charts/provider-seaweedfs \
		--version 0.3.1 --namespace provider-system --create-namespace \
		--wait --timeout 8m
	$HELM upgrade --install provider-peat \
		oci://ghcr.io/openeverest/charts/provider-peat \
		--version 0.1.2 --namespace provider-system --create-namespace \
		--wait --timeout 5m
	$HELM upgrade --install plugin-branching \
		oci://ghcr.io/solanicaio/charts/plugin-branching \
		--version 0.2.2 --namespace everest-system \
		--wait --timeout 5m

	$KUBECTL apply -f "$ROOT/manifests/00-seaweedfs-instance.yaml"
	$KUBECTL -n demo-storage wait instance/seaweedfs \
		--for=condition=Ready=True --timeout=15m
	$KUBECTL -n demo-storage delete job seaweedfs-bucket-setup --ignore-not-found
	$KUBECTL apply -f "$ROOT/manifests/20-bucket-job.yaml"
	$KUBECTL -n demo-storage wait job/seaweedfs-bucket-setup \
		--for=condition=complete --timeout=10m
	$KUBECTL -n demo-storage logs job/seaweedfs-bucket-setup

	$KUBECTL apply --server-side \
		-f https://github.com/Zabaca/peat/releases/download/release-2026-12-17/peat.yaml

	local node=${DEMO_NODE:-$($KUBECTL get nodes -o jsonpath='{.items[0].metadata.name}')}
	$KUBECTL label node "$node" peat.zabaca.com/machine=true --overwrite

	$KUBECTL -n demo-storage get secret seaweedfs-conn -o json |
		jq '{apiVersion:"v1",kind:"Secret",metadata:{name:"peat-store",namespace:"peat"},type:"Opaque",data:{AWS_ACCESS_KEY_ID:.data.AWS_ACCESS_KEY_ID,AWS_SECRET_ACCESS_KEY:.data.AWS_SECRET_ACCESS_KEY}}' |
		$KUBECTL apply -f -
	$KUBECTL -n demo-storage get secret seaweedfs-conn \
		-o jsonpath='{.data.ca\.crt}' | base64 -d |
		$KUBECTL -n peat create configmap seaweedfs-s3-ca \
			--from-file=ca.crt=/dev/stdin \
			--dry-run=client -o yaml |
		$KUBECTL apply -f -
	[ "$($KUBECTL -n peat get configmap seaweedfs-s3-ca \
		-o jsonpath='{.data.ca\.crt}')" = \
	  "$($KUBECTL -n demo-storage get secret seaweedfs-conn \
		-o jsonpath='{.data.ca\.crt}' | base64 -d)" ]

	$KUBECTL apply -f "$ROOT/manifests/30-peat-platform.yaml"
	wait_for_path platform/peat '.status.phase' Ready 180
	[ "$($KUBECTL -n peat get platform peat \
		-o jsonpath='{.spec.objectStore.endpoint}')" = \
	  "https://seaweedfs-s3.demo-storage.svc:8334" ]
	[ "$($KUBECTL -n peat get platform peat \
		-o jsonpath='{.spec.objectStore.ca.configMap}')" = "seaweedfs-s3-ca" ]
	$KUBECTL apply -f "$ROOT/manifests/40-peat-instance.yaml"
	$KUBECTL -n demo wait instance/demo --for=condition=Ready=True --timeout=10m

	echo "setup complete"
	$KUBECTL -n demo-storage get instance seaweedfs
	$KUBECTL -n demo get instance demo
	$KUBECTL get platform peat
}

snapshot_s3() {
	$KUBECTL -n demo-storage delete pod seaweedfs-s3-snapshot --ignore-not-found --wait=true
	$KUBECTL apply -f "$ROOT/manifests/70-s3-snapshot.yaml"
	$KUBECTL -n demo-storage wait pod/seaweedfs-s3-snapshot \
		--for=jsonpath='{.status.phase}'=Succeeded --timeout=10m
	$KUBECTL -n demo-storage logs seaweedfs-s3-snapshot
}

prove() {
	require "$KUBECTL"

	$KUBECTL -n demo delete branch demo-dev --ignore-not-found --wait=true --timeout=300s
	$KUBECTL -n demo delete pod peat-demo-write peat-demo-read \
		peat-branch-parent-write peat-branch-child-verify \
		--ignore-not-found --wait=true

	echo "=== 1. Write data through PEAT ==="
	$KUBECTL apply -f "$ROOT/manifests/50-write-client.yaml"
	$KUBECTL -n demo wait pod/peat-demo-write \
		--for=jsonpath='{.status.phase}'=Succeeded --timeout=5m
	local write_output
	write_output=$($KUBECTL -n demo logs peat-demo-write)
	echo "$write_output"
	grep -q '100000' <<<"$write_output"
	grep -q 'e71b17d1fcc7c58c2448634413346542' <<<"$write_output"

	local old_uid
	old_uid=$($KUBECTL -n peat-compute get pods -o jsonpath='{.items[0].metadata.uid}')
	echo "compute_before=$(date -u +%Y-%m-%dT%H:%M:%SZ) uid=$old_uid"

	echo "=== 2. Durable object store before sleep ==="
	snapshot_s3

	echo "=== 3. Wait for automatic scale-to-zero ==="
	local awake computes
	for _ in $(seq 1 120); do
		awake=$($KUBECTL -n demo get database demo -o jsonpath='{.status.awake}')
		computes=$($KUBECTL -n peat-compute get pods --no-headers 2>/dev/null | wc -l)
		[ "$awake" = false ] && [ "$computes" -eq 0 ] && break
		sleep 5
	done
	[ "$awake" = false ] && [ "$computes" -eq 0 ]
	$KUBECTL -n demo get database demo \
		-o custom-columns=PHASE:.status.phase,AWAKE:.status.awake
	echo "compute_pods=$computes"
	$KUBECTL -n demo-storage get pods \
		-o custom-columns=STORAGE_POD:.metadata.name,STATUS:.status.phase,READY:.status.containerStatuses[0].ready

	echo "=== 4. Storage remains readable while compute is absent ==="
	snapshot_s3

	echo "=== 5. Reconnect and wake fresh compute ==="
	local started=$SECONDS
	$KUBECTL apply -f "$ROOT/manifests/60-read-client.yaml"
	$KUBECTL -n demo wait pod/peat-demo-read \
		--for=jsonpath='{.status.phase}'=Succeeded --timeout=5m
	local read_output new_uid
	read_output=$($KUBECTL -n demo logs peat-demo-read)
	echo "$read_output"
	grep -q '100000' <<<"$read_output"
	grep -q 'e71b17d1fcc7c58c2448634413346542' <<<"$read_output"
	new_uid=$($KUBECTL -n peat-compute get pods -o jsonpath='{.items[0].metadata.uid}')
	[ "$new_uid" != "$old_uid" ]
	$KUBECTL -n demo get database demo \
		-o custom-columns=PHASE:.status.phase,AWAKE:.status.awake
	echo "wake_seconds=$((SECONDS-started))"
	echo "compute_after=$new_uid"
	echo "proof complete: same data, different compute Pod"

	echo "=== 6. Create an OpenEverest PEAT branch ==="
	$KUBECTL apply -f "$ROOT/manifests/80-peat-branch.yaml"
	$KUBECTL -n demo wait branch/demo-dev \
		--for=jsonpath='{.status.phase}'=Ready --timeout=10m
	$KUBECTL -n demo get branch demo-dev \
		-o custom-columns=PHASE:.status.phase,INSTANCE:.status.instance,COPY:.status.copyMethod,DURATION:.status.duration
	$KUBECTL -n demo get instance demo-dev \
		-o jsonpath='branch_parameters={.spec.parameters} ready={.status.conditions[?(@.type=="Ready")].status}{"\n"}'
	$KUBECTL -n demo get database demo-dev \
		-o jsonpath='database_parent={.spec.parent} phase={.status.phase}{"\n"}'

	echo "=== 7. Prove parent and branch writes diverge ==="
	$KUBECTL apply -f "$ROOT/manifests/90-parent-marker.yaml"
	$KUBECTL -n demo wait pod/peat-branch-parent-write \
		--for=jsonpath='{.status.phase}'=Succeeded --timeout=5m
	$KUBECTL -n demo logs peat-branch-parent-write
	$KUBECTL apply -f "$ROOT/manifests/100-branch-verify.yaml"
	$KUBECTL -n demo wait pod/peat-branch-child-verify \
		--for=jsonpath='{.status.phase}'=Succeeded --timeout=5m
	$KUBECTL -n demo logs peat-branch-child-verify
	echo "branch proof complete: shared history, isolated writes"
}

verify_ca() {
	require "$KUBECTL"

	$KUBECTL -n peat create configmap seaweedfs-s3-ca-invalid \
		--from-literal=ca.crt=not-a-certificate \
		--dry-run=client -o yaml |
		$KUBECTL apply -f -

	if $KUBECTL -n peat patch platform/peat --type=merge \
		-p '{"spec":{"objectStore":{"ca":{"configMap":"seaweedfs-s3-ca-invalid","key":"ca.crt"}}}}' \
		>/dev/null 2>&1; then
		echo "running Platform accepted an objectStore CA change" >&2
		exit 1
	fi
	echo "running Platform refused an objectStore CA change"

	$KUBECTL -n peat patch platform/peat --type=merge \
		-p '{"spec":{"stopped":true}}'
	wait_for_path platform/peat '.status.phase' Stopped 180
	$KUBECTL -n peat patch platform/peat --type=merge \
		-p '{"spec":{"stopped":false,"objectStore":{"ca":{"configMap":"seaweedfs-s3-ca-invalid","key":"ca.crt"}}}}'

	local phase message
	for _ in $(seq 1 60); do
		phase=$($KUBECTL -n peat get platform peat -o jsonpath='{.status.phase}')
		message=$($KUBECTL -n peat get platform peat -o jsonpath='{.status.message}')
		[ "$phase" = Failed ] && break
		sleep 5
	done
	[ "$phase" = Failed ]
	grep -q 'objectStore.ca' <<<"$message"
	echo "invalid_ca_phase=$phase message=$message"

	$KUBECTL -n peat patch platform/peat --type=merge \
		-p '{"spec":{"stopped":true,"objectStore":{"ca":{"configMap":"seaweedfs-s3-ca","key":"ca.crt"}}}}'
	wait_for_path platform/peat '.status.phase' Stopped 180
	$KUBECTL -n peat patch platform/peat --type=merge \
		-p '{"spec":{"stopped":false}}'
	wait_for_path platform/peat '.status.phase' Ready 180

	$KUBECTL -n demo delete pod peat-demo-read --ignore-not-found --wait=true
	$KUBECTL apply -f "$ROOT/manifests/60-read-client.yaml"
	$KUBECTL -n demo wait pod/peat-demo-read \
		--for=jsonpath='{.status.phase}'=Succeeded --timeout=5m
	$KUBECTL -n demo logs peat-demo-read
	$KUBECTL -n peat delete configmap seaweedfs-s3-ca-invalid
	echo "CA failure and recovery proof complete"
}

cleanup() {
	$KUBECTL -n demo delete instance demo --ignore-not-found --wait=false
	$KUBECTL -n demo-storage delete instance seaweedfs --ignore-not-found --wait=false
	$KUBECTL delete namespace demo demo-storage peat peat-compute peat-db \
		peat-gateway peat-system --ignore-not-found --wait=false
	$HELM uninstall provider-peat -n provider-system 2>/dev/null || true
	$HELM uninstall provider-seaweedfs -n provider-system 2>/dev/null || true
	$HELM uninstall plugin-branching -n everest-system 2>/dev/null || true
	$HELM uninstall everest-core -n everest-system 2>/dev/null || true
	echo "Kubernetes cleanup requested. Check persistent volumes retained by the storage class."
}

case ${1:-} in
	setup) setup ;;
	prove) prove ;;
	verify-ca) verify_ca ;;
	cleanup) cleanup ;;
	*)
		echo "usage: $0 {setup|prove|verify-ca|cleanup}" >&2
		exit 2
		;;
esac
