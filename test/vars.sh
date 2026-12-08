#!/bin/bash

# Environment variables sourced by the `make test-integration*` targets before
# running chainsaw. Use it to pin the operator/engine versions your tests run
# against so they are reproducible locally and in CI.
#
# Reference values in chainsaw test files via ($values) bindings or plain
# environment substitution in `script:` steps.

export PROVIDER_ROOT_PATH=${PROVIDER_ROOT_PATH:-${PWD}}
echo "PROVIDER_ROOT_PATH=${PROVIDER_ROOT_PATH}"

export PEAT_RELEASE=${PEAT_RELEASE:-"release-2026-11-29.3"}
export POSTGRES_VERSION=${POSTGRES_VERSION:-"19"}
echo "PEAT_RELEASE=${PEAT_RELEASE}"
echo "POSTGRES_VERSION=${POSTGRES_VERSION}"
