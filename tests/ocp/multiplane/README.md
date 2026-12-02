# OCP Multiplane Verification Suite

Verifies that an already-configured multiplane OpenShift cluster still satisfies
the profile it was built from, and attributes failures to the Red Hat or NVIDIA
side of the seam. This suite **verifies**; it does not configure.

Its question: *is the multiplane contract satisfied, and which side broke?*
It is not the traffic or performance suite — rates, NCCL and fabric claims belong
to the profile-driven runner.

## What this suite may change

| Object | Allowed |
| --- | --- |
| Its own disposable namespace (`multiplane-verify`) | create and delete |
| Per-run test-only NetworkAttachmentDefinitions inside that namespace | create and delete |
| Profile-owned policies, pool configs, NV-IPAM pools, `br-xplane`, OVS config | **verify only** |
| MachineConfigs, operator subscriptions, node SR-IOV state | **never** |

`scripts/check-multiplane-readonly.sh` enforces this mechanically: CI fails if any
file under this suite calls a policy, pool-config, network or operator-config
builder, or the SR-IOV removal helpers.

## Prerequisites

- OpenShift cluster with the SR-IOV Network Operator deployed and healthy.
- A multiplane profile already applied by its owner: SR-IOV policies, per-plane
  NADs, advertised device-plugin resources, bridge and rail state.
- A profile file the suite can read. Worker names, planes, NADs, resources and
  the topology-contract revision come from it.
- `KUBECONFIG` pointing at the cluster, with read access at minimum. The suite
  creates its own namespace, so it needs that too.

## Configuration

| Variable | Required | Description |
| --- | --- | --- |
| `ECO_OCP_MULTIPLANE_PROFILE` | yes | Path to the profile YAML to verify |
| `ECO_OCP_MULTIPLANE_OPERATOR_NAMESPACE` | no | SR-IOV operator namespace, default `openshift-sriov-network-operator` |
| `ECO_OCP_MULTIPLANE_WORKER_LABEL` | no | Node label for the profile's worker pool |
| `ECO_OCP_MULTIPLANE_TEST_CONTAINER` | no | Workload image; empty means no image pull, so preflight needs no registry |
| `ECO_OCP_MULTIPLANE_DISRUPTIVE` | no | Must be `true`, together with a label filter, before any disruptive case runs |

A worked schema with synthetic values is in
[`profiles/example-two-plane.yaml`](profiles/example-two-plane.yaml). Real profiles
name real workers and VLANs and stay in the lab's own record.

## Run it

```bash
export KUBECONFIG=/path/to/kubeconfig
export ECO_TEST_FEATURES=multiplane
export ECO_TEST_LABELS='ocpmultiplane && read-only'
export ECO_OCP_MULTIPLANE_PROFILE=$PWD/tests/ocp/multiplane/profiles/example-two-plane.yaml

scripts/test-runner.sh
```

By label:

| Label | Selects |
| --- | --- |
| `ocpmultiplane` | the whole suite |
| `read-only` | cases that must not write cluster objects |
| `preflight` | the readiness gate only |
| `rh-boundary` | cases asserting the Red Hat side of the seam |
| `traffic` | portable functional traffic (completion and placement, never a rate) |
| `disruptive` | drain, reboot and fault cases; needs `ECO_OCP_MULTIPLANE_DISRUPTIVE=true` and an approval |
| `target-gpu` | cases that need an approved GPU/CX-8 bundle |

## What exists today

| Spec | Case | Checks |
| --- | --- | --- |
| `tests/preflight.go` | `TC-ETH-015` | selected ClusterOperators available and not degraded; every profile node Ready |
| `tests/preflight.go` | `TC-ETH-001` | every profile NAD exists; every profile resource is advertised on at least one profile node |

Both are read-only. The profile's `topologyContractRevision` is recorded with
every report, so a verdict is attributable to a known configuration.

## What is not here yet

- Boundary cases (`TC-RH-*`): the field matrix, platform lifecycle, CNI/IPAM,
  security and supportability families.
- Portable traffic cases (`traffic` label) and anything requiring GPUs.
- Disruptive cases: reboot, drain, plane fault.

A case that needs a capability the profile does not declare reports `Blocked`
with the reason, rather than being skipped silently.

## Reading a failure

The suite never repairs the cluster. On a mismatch it fails with one of:

| Message | Meaning | Owner |
| --- | --- | --- |
| `profile node "X" is not in the cluster` | profile and cluster disagree | whoever owns the profile |
| `NAD ns/name not found` | the multiplane configuration is not applied | cluster owner |
| `resource X is not advertised on any profile node` | SR-IOV policy or device plugin not reconciled | SR-IOV operator owner |
| `ClusterOperator "X" is Degraded` | platform problem; every later verdict is meaningless | OCP |
