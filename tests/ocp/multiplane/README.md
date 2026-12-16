# Multiplane boundary suite

This suite verifies the Red Hat side of the Red Hat to NVIDIA multiplane seam. It answers a question
an end-to-end traffic run cannot: **which side broke**.

It does not measure throughput, latency or plane failover. Those belong to the traffic runner.

| Suite properties | Value |
| --- | --- |
| Feature name | `multiplane` (`ECO_TEST_FEATURES=multiplane`) |
| Suite label | `ocpmultiplane` |
| Case labels | `rh-boundary`, `read-only`, `disruptive`, `tc-rh-010` |
| Writes to the cluster under test | none — enforced by a static check, see below |
| Needs | a deployed multiplane profile, `oc` API access, host read access through an operator daemon pod |

## What it checks

### TC-RH-010 - the API field matrix

The first case is **TC-RH-010**, the field matrix: for every field the NVIDIA stack writes into a Red
Hat API, does the shipped operator declare it, does the API server accept it, does the controller
reconcile it, **does a daemon act on it on the host**, and does the object land where the acting
controller watches?

Each row records five layer verdicts, and every consumer-layer verdict names a host artifact — an
OVS `other_config` key, a devlink parameter, `rdma system show`, a bridge port list, a node
allocatable entry — never "the controller reported Succeeded".

### TC-RH-020/021/022 - CNI and IPAM

Nine read-only rows asserting the CNI seam, where a multiplane configuration most easily breaks the
primary network and where a leaked address stays invisible until a node is replaced.

| Row | Question |
| --- | --- |
| C20.1 | which directory owns the runtime's CNI configuration, and which file sorts first |
| C20.2 | are the binaries the primary chain needs in the declared plugin directories |
| C20.3 | does any plugin directory shadow another |
| C21.1 | does `nv-ipam` install its CNI binary where the container runtime actually looks |
| C21.2 | does every `CIDRPool` allocation name a node that still exists |
| C21.3 | is the allocated per-node prefix routed on the data node |
| C21.4 | no allocated address survives a deliberate pod crash (Blocked: needs a cluster write) |
| C22.1 | is `clusteroperator/network` healthy and every node Ready before any plane action |
| C22.2 | is there `tft-ovnk` isolation evidence for this profile revision (Partial when absent) |

The case reads the CNI directories the container runtime **declares** (`network_dir`, `plugin_dirs`
in `/etc/crio/crio.conf.d`) instead of assuming a path. On OCP 5.0 the configuration directory is
`/etc/kubernetes/cni/net.d`, not `/etc/cni/net.d`, so a hardcoded path would report a healthy node as
broken.

## Prerequisites

1. A cluster with the multiplane profile already applied. The suite verifies a frozen profile; it
   never creates the policy, NAD or bridge it checks.
2. A topology profile file, pointed at by `ECO_OCP_MULTIPLANE_PROFILE`. Start from
   [`profiles/example-profile.yaml`](profiles/example-profile.yaml). Every probe reads its object
   names from that file, so a probe cannot assert a name that is not part of the deployed profile.
3. A kubeconfig in `KUBECONFIG`.
4. Host read access: the suite reads host state through an existing operator daemon pod on the node
   (`sriov-network-config-daemon`, falling back to `machine-config-daemon`). It creates no debug pod,
   because creating one would be a cluster write.

## Run it

```bash
export KUBECONFIG=/path/to/kubeconfig
export ECO_OCP_MULTIPLANE_PROFILE=$PWD/tests/ocp/multiplane/profiles/example-profile.yaml
export ECO_TEST_FEATURES=multiplane
export ECO_TEST_LABELS='ocpmultiplane && read-only'

./scripts/test-runner.sh
```

To write the per-row evidence array (one JSON object per run, diffable between runs):

```bash
export ECO_OCP_MULTIPLANE_EVIDENCE=/tmp/tc-rh-010-evidence.json
```

### What success looks like

* `tc-rh-010-row-verdicts` in the report lists one verdict per row.
* The two control rows (R1 OVS offload MCP name, R6 rdma mode) report `Pass`. If either does not, the
  probe method itself is unproven and **no other verdict of that run may be believed** — the suite
  fails with that message rather than reporting a matrix.
* No row regresses against the committed baseline in
  [`internal/mpapi/tc-rh-010-baseline.json`](internal/mpapi/tc-rh-010-baseline.json).
* Every `Fail (silent)` row names a public tracker.

### Settings

| Variable | Default | Meaning |
| --- | --- | --- |
| `ECO_OCP_MULTIPLANE_PROFILE` | none (required) | topology profile the cluster was deployed with |
| `ECO_OCP_MULTIPLANE_NODE` | first `role: worker` in the profile | node host probes run on |
| `ECO_OCP_MULTIPLANE_BASELINE` | embedded baseline | baseline to diff against |
| `ECO_OCP_MULTIPLANE_EVIDENCE` | none | where to write the evidence array |
| `ECO_OCP_MULTIPLANE_ALLOW_BASELINE_MISSING` | `false` | keep going on a cluster with no baseline row set |
| `ECO_OCP_MULTIPLANE_CNI_EVIDENCE` | none | where to write the CNI family's evidence array |
| `ECO_OCP_MULTIPLANE_NVIPAM_DAEMONSET` | `nv-ipam-node` | daemon whose arguments declare the NV-IPAM CNI paths |
| `ECO_OCP_MULTIPLANE_TFT_ARTIFACT` | none | tft-ovnk lane artifact; empty makes C22.2 record Partial |

## Verdict vocabulary

The suite uses the multiplane test plan's vocabulary, with no fifth status:

| Verdict | Meaning |
| --- | --- |
| `Pass` | every probed layer crossed |
| `Fail` | a loud failure: controller error, or a host artifact that contradicts the profile |
| `Fail (silent)` | accepted, green reconcile, no host effect — the class this suite exists for |
| `Partial` | evidence incomplete for a reason that is not a defect |
| `Blocked` | a named dependency prevents a verdict: version gap, probe not yet pinned, missing profile input |
| `Not Applicable` | the field does not exist in this operator lineage |
| `Not Run` | no layer was probed |
| `Untrusted` | a control row failed, so the run's other verdicts may not be believed |

A schema rejection is `Blocked` (a release decision), not `Fail` (a defect). An accepted field with no
host effect is `Fail (silent)` and needs a public tracker, not just a comment.

## Troubleshooting

| Exact message | Meaning | Action |
| --- | --- | --- |
| `the topology profile is input: the suite never guesses an object name` | `ECO_OCP_MULTIPLANE_PROFILE` unset or unreadable | point it at the profile the cluster was deployed with |
| `no host access pod (...) found on node "X"` | neither the SR-IOV config daemon nor the machine config daemon runs on that node | pick a worker the profile covers with `ECO_OCP_MULTIPLANE_NODE` |
| `host command "..." contains write verb "set"` | a probe tried to change host state | fix the probe; row probes are read-only by construction |
| `dry-run patch of ns/name rejected: ... field not declared in schema` | L2 version gap | report `Blocked`; record the branch and operator version in the evidence |
| `control row R1 ... reported Blocked, not Pass` | the probe method is unproven on this cluster | fix the probe before judging any other row |
| `row R2 reports a silent no-op with no public tracker` | done-criteria violation | file an issue naming the field, branch, CSV and missing consumer |
| `nv-ipam declares --cni-bin-dir=..., which the runtime does not search` | C21.1: the CNI bin path needs a Helm override | record it; the row stays `Fail` until the daemon installs where `plugin_dirs` points |
| `no route for allocated prefix(es)` | C21.3: a pool handed the node a prefix it does not route | reconcile the pools with the nodes that still carry the planes |
| `no tft-ovnk artifact at ...; recording Partial` | C22.2 has no lane evidence for this revision | expected until the lane runs for this profile; never a failure |

## Safety rules the suite enforces

* **No cluster writes.** `internal/mpapi/readonly_test.go` parses the package and fails if any write
  verb (`Create`, `Patch`, `Update`, `Delete`, …) is called outside a server-side dry-run helper. The
  only permitted write-shaped calls are `Patch` with `dryRun: All`, which persists nothing.
* **No host writes.** Every host command is checked against an allowlist of read-only binaries and
  rejected if it contains a write verb or a shell metacharacter.
* **No debug pods.** Host reads reuse operator daemon pods.
* **Disruptive cases are separate.** A case that reboots, drains or restarts anything carries the
  `disruptive` label and needs a named approval; nothing in TC-RH-010 is disruptive.

## Adding a case

Each case family has its own catalog, builder and committed baseline: `FieldMatrixCatalog()` plus
`tc-rh-010.json` for TC-RH-010, `CNICatalog()` plus `tc-rh-020-021-022.json` for the CNI family. A new
`boundary_*.go` spec picks its baseline with `LoadBaselineForCase` and the matching catalog key.

1. Add the row to `FieldMatrixCatalog()` in `internal/mpapi/catalog.go` with its expected verdict and,
   for a silent no-op, a public tracker.
2. Add the expectation to `internal/mpapi/tc-rh-010-baseline.json`.
3. Wire the probes in `rows_api.go` (or add a new `boundary_*.go` spec with its own catalog and
   baseline).
4. `UNIT_TEST=true go test -tags unit_test ./tests/ocp/multiplane/internal/...` — the offline tests
   fail if the catalog and the baseline disagree, if a row loses its probes, or if the package starts
   writing to the cluster.
