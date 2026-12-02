#!/usr/bin/env bash
# Fails if the multiplane verification suite can write node-level SR-IOV or
# network configuration. The suite verifies a frozen profile; creating a policy,
# pool config or SR-IOV network would reconfigure the environment under test.
set -euo pipefail

SUITE_DIR="tests/ocp/multiplane"

if [[ ! -d "${SUITE_DIR}" ]]; then
    echo "check-multiplane-readonly: ${SUITE_DIR} not found" >&2
    exit 1
fi

# Builders and helpers that change cluster or node state.
FORBIDDEN_PATTERNS=(
    'sriov\.NewPolicyBuilder'
    'sriov\.NewPoolConfigBuilder'
    'sriov\.NewNetworkBuilder'
    'sriov\.NewOperatorConfigBuilder'
    'nmstate\.NewPolicyBuilder'
    'sriovoperator\.RemoveSriovPolicy'
    'sriovoperator\.RemoveAllPoliciesAndWaitForSriovAndMCPStable'
    'sriovoperator\.RemoveSriovConfigurationAndWaitForSriovAndMCPStable'
    'sriovoperator\.CreateSriovPolicyAndWaitUntilItsApplied'
)

status=0

for pattern in "${FORBIDDEN_PATTERNS[@]}"; do
    # -r: recurse, -n: line numbers, -I: skip binaries. Match Go sources only.
    while IFS= read -r hit; do
        echo "forbidden write path in ${hit}" >&2
        status=1
    done < <(grep -rnI --include='*.go' -E "${pattern}" "${SUITE_DIR}" || true)
done

if [[ ${status} -ne 0 ]]; then
    cat >&2 <<'MESSAGE'

The multiplane suite must stay read-only: it verifies the profile and never
creates, patches or deletes policies, pool configs, SR-IOV networks or NMState
policies. Move the write into the suite that owns that state (tests/ocp/sriov or
tests/ocp/hwol), or open an issue against the profile owner.
MESSAGE
    exit 1
fi

# A test-only NAD inside the suite's own namespace is allowed; a SriovNetwork CR
# is not, because it is generated from a node policy.
echo "check-multiplane-readonly: ${SUITE_DIR} performs no node-level writes"
