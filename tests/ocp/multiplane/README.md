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

### TC-RH-030/031/032 - security and trust

Nine rows that write down the privilege minimum, record what the cluster actually enforces about
signatures per image digest, and produce a namespace-scoped credential for traffic cases.

| Row | Question |
| --- | --- |
| C30.1 | which SCC is each NVIDIA workload family admitted under |
| C30.2 | does any family hold privilege above the written-down minimum (privileged, host namespaces, capabilities, hostPath) |
| C30.3 | does that set survive a reboot (Blocked: needs an approved reboot) |
| C30.4 | can the suite's own traffic runner use the privileged SCC (it must not) |
| C31.1 | what image trust policy does the node enforce, recorded against every image digest in use |
| C31.2 | does kernel module signing match the node's Secure Boot state |
| C32.1 | does the traffic runner's RBAC allow any change to policy, NAD or bridge configuration |
| C32.2 | is a forbidden write, attempted as the runner, actually refused |
| C32.3 | can the runner still create its workload and attach pinned NADs |

**The privilege minimum is a file, and growing it is a test failure.**
[`internal/mpapi/baselines/tc-rh-030-privileges.json`](internal/mpapi/baselines/tc-rh-030-privileges.json)
is a ceiling per workload family. `C30.2` fails when a pod exceeds it, so the set cannot drift by
accident; editing the file is a reviewed decision. A family that is not running is named in the
evidence as not evaluated rather than counted as a pass.

**The one cluster write in this suite.** TC-RH-032 exists to produce a credential, so its setup creates
a namespace, a ServiceAccount, a Role and a RoleBinding — inside `multiplane-boundary-tests` only. The
forbidden write it must prove is issued as that ServiceAccount and with `dryRun=All`, so a permission
bug cannot create anything. `readonly_test.go` carries named exceptions for those two functions and
nothing else.

### TC-RH-001/002/003 - platform lifecycle

Nine rows that compare what the MachineConfig declares with what the node runs, and record the facts a
reboot must preserve before any disruptive window is approved.

| Row | Question |
| --- | --- |
| C00.1 | are the kernel arguments the rendered MachineConfig declares live on the node |
| C00.2 | is the node's MachineConfigPool settled: rendered, updated, not degraded |
| C00.3 | are 1G hugepages reserved and IOMMU enabled |
| C00.4 | is `irdma` blacklisted (not merely unloaded) and what is `ib_core.netns_mode` |
| C00.5 | is the derived set unchanged after a reboot (Blocked: needs an approved reboot) |
| C00.6 | does the kernel NEVRA match the DOCA driver container's build source |
| C00.7 | do `mlx5_core` and `mlx5_fwctl` resolve, and which build and signer are they |
| C00.8 | pre-reboot facts: `sriov_numvfs`, the OVS bridge set, the RDMA device list, the GID count |
| C00.9 | does post-reboot state match those facts (Blocked: needs a named approval, one plane at a time) |

Two details make these rows trustworthy rather than decorative:

* **The rendered MachineConfig is found by following the pool**, not by a label query. The rendered
  object carries no labels on OCP 5.0, so a label selector finds every custom config and none of the
  one the node applied.
* **Kernel arguments are compared after normalisation.** The rendered config writes
  `cgroup_no_v1="all"`; `/proc/cmdline` shows `cgroup_no_v1=all`. A raw string compare would report a
  healthy node as broken.

`C00.4` distinguishes *unloaded* from *blacklisted*: a module that is merely absent can return on the
next boot, so the row reads `/etc/modprobe.d` and fails when nothing declares it.

### TC-RH-041 - version and provenance record

Six rows that answer the question every other verdict depends on: **what exactly is this deployment?**
The case writes its own artifact, `tc-rh-041-provenance.json`, and diffs the deployment against a
committed contract.

| Row | Question |
| --- | --- |
| C41.1 | platform build: OCP version, payload image, primary network type |
| C41.2 | operator set: SR-IOV CSV and version, NVIDIA chart and app version, `USE_DTK`, CNI bin dir |
| C41.3 | component images, each recorded by digest |
| C41.4 | CRD schema fingerprints (sha256 of each served structural schema) match the committed record |
| C41.5 | node build: kernel NEVRA, OS image and ostree version, module path and signer, NIC firmware |
| C41.6 | no contract drift since the record was committed |

Two shapes matter here, and they are deliberately different:

* **The committed record is a contract.** `baselines/tc-rh-041-provenance.json` carries the profile,
  platform build, operator set and CRD fingerprints — the things that must not move without a reviewed
  change. It carries **no node identity and no image digests**: those are per-run observations, they
  differ per node, and a lab hostname has no place in a public repository. An offline test fails if the
  committed record ever grows them.
* **The run artifact is the observation.** `ECO_OCP_MULTIPLANE_PROVENANCE` gets the full record,
  including node identity, firmware and digests. That is the file to attach to a report and diff
  between runs.

Drift is a failure, not a note: `C41.6` names every contract field that moved, because a verdict measured
across a version move describes neither version. First run against a new deployment: run the case, review
the artifact, commit it as `tc-rh-041-provenance.json` in the same change that moves the deployment.

### TC-RH-042 - unsupported input fails loudly

Five rows that keep the silent-ignore class from returning. The class has two mechanisms, and this case
attacks both.

| Row | Question |
| --- | --- |
| C42.1 | is a field the schema does not declare refused **by name**, on every object the profile owns |
| C42.2 | is the documented-unsupported field (`otherConfig`) refused, rather than accepted and ignored |
| C42.3 | is a value outside a supported field's contract (`rdmaMode: ecogotests-not-a-mode`) refused |
| C42.4 | does every field the matrix records as accepted-and-ignored name a public tracker |
| C42.5 | does the suite itself report an absent input as `Blocked` with its name, never as a pass |

`C42.5` is the case turned on the suite: a probe that turns absence into a pass is the same defect as a
controller that ignores a field, one layer up. It reads a CRD that does not exist in this build and
requires `Blocked` with the object named.

Where the build *does* declare a field the plan lists as unsupported, `C42.2`/`C42.3` record
`Not Applicable` instead of a pass: the field is supported there, and belongs to TC-RH-010.

Every refusal is a server-side dry-run patch, so the case learns whether an input is refused without
creating anything.

### TC-RH-040 - diagnosis bundle

One bundle, then the question that makes it worth having: **could a reader attribute a failure from this
bundle alone?** Six rows, and the rows check the artifact rather than the cluster — a stored bundle can be
re-checked months later.

| Row | Question |
| --- | --- |
| C40.1 | is the bundle self-describing: an index that names the deployment, and every listed artifact on disk |
| C40.2 | Red Hat half: SR-IOV pools, policies, node states, operator config, network operator, MCPs, nodes |
| C40.3 | NVIDIA half: NIC cluster policy, CIDR pools, rail naming, rail pools, operator version |
| C40.4 | host half: OVS bridges and datapath, RDMA links, kernel arguments, driver build, VF count, events |
| C40.5 | can every failure question be answered from the bundle alone (the attribution drills) |
| C40.6 | is it safe to attach: no credential material, no Secret collected, bounded size |

The attribution drills are the point. Each is a failure question with the artifacts that answer it —
"why did a pod not attach to its plane", "why did the plane not come back", "which side is at fault for a
rejected field", "is the datapath the one the profile claims". A bundle that cannot answer one of them
fails `C40.5`, because a second collection is exactly what a diagnosis bundle is meant to avoid.

Two properties are enforced rather than intended:

* **Absence is evidence.** A source that returns nothing writes `(no output: the source returned
  nothing)`, and a resource the cluster does not have writes its reason. An empty file is
  indistinguishable from a collection that never ran.
* **The bundle is safe to attach.** MachineConfigs are recorded as a summary (kernel arguments, modules,
  extensions, OS image) with the ignition payload redacted, because that payload carries password
  hashes. Scans for credential-shaped text and value-shaped credentials run before the case passes, and
  collecting a Secret is itself a failure.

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
| `ECO_OCP_MULTIPLANE_SECURITY_EVIDENCE` | none | where to write the security family's evidence array |
| `ECO_OCP_MULTIPLANE_PLATFORM_EVIDENCE` | none | where to write the platform lifecycle evidence array |
| `ECO_OCP_MULTIPLANE_PROVENANCE` | none | where to write the provenance record (the artifact, not just its evidence) |
| `ECO_OCP_MULTIPLANE_PROVENANCE_EVIDENCE` | none | where to write the provenance family's evidence array |
| `ECO_OCP_MULTIPLANE_SUPPORTABILITY_EVIDENCE` | none | where to write the supportability evidence array |
| `ECO_OCP_MULTIPLANE_DIAG_BUNDLE` | `$ECO_REPORTS_DUMP_DIR/tc-rh-040-bundle` | directory the diagnosis bundle is collected into |
| `ECO_OCP_MULTIPLANE_DIAG_EVIDENCE` | none | where to write the diagnostics evidence array |

## Baselines: embedded, profile-scoped, override

Each case family has a committed baseline embedded in the build, and those remain the default. A second
cluster no longer needs code edits to be measured against its own expectations:

| Priority | Source | How it is chosen |
| --- | --- | --- |
| 1 | `ECO_OCP_MULTIPLANE_BASELINE` | an explicit file path; must exist, a missing file is an error and not a silent fallback |
| 2 | `<profile-dir>/baselines/<case>.json` | a `baselines/` directory next to the profile; absent files fall through to 3 |
| 3 | the embedded baseline | the build default, always present |

The evidence array records which one a run was diffed against (`baseline.origin`:
`embedded`, `profile` or `override`, plus the path), so a verdict names the expectations behind it. A
failure message names the origin too: "the run disagrees with the **profile** baseline (…)".

**Workflow for a new deployment:** run once with the embedded default, review the evidence, then commit
the measured verdicts as `baselines/*.json` next to the profile. From then on that deployment is diffed
against what was actually measured, so a fix shows up as a delta and a regression cannot hide inside
another cluster's expectations. Keep the profile's `profile:` field and these notes lab-neutral: they can
flow into a public repository, and a lab identifier there is a leak (the same reason the smoke profile's
name field is neutral).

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
| `privilege above the written-down minimum: <family> ...` | C30.2: a workload gained privilege | decide whether the workload needs it; only then edit `tc-rh-030-privileges.json`, in a reviewed change |
| `the node accepts every image reference without verifying a signature` | C31.1: no image policy is configured | record it; the row stays `Fail` until a policy names the digests it verifies |
| `the runner was allowed to create network-attachment` | C32.2: the least-privilege credential is not least privilege | fix the Role in `runnerRoleRules()` before using this credential anywhere |
| `impersonation was refused, so the runner's own permissions were not exercised` | the runner needs cluster-admin to impersonate | run as an account allowed to impersonate, or grant `impersonate` on that ServiceAccount |
| `declared but not live on the node: <arg>` | C00.1: the pool declares an argument the kernel is not running | the node has not converged, or the argument was added to a pool the node is not in |
| `1G hugepages: none reserved; IOMMU: not enabled` | C00.3: the node is not configured for a RDMA data path | set the hugepages and IOMMU kernel arguments in the profile's MachineConfig |
| `irdma is not loaded, but nothing in /etc/modprobe.d blacklists it` | C00.4: the module can return after a reboot | declare it absent, do not rely on it being unloaded |
| `no DOCA or OFED driver container is running ...` | C00.6: nothing to compare the kernel with | run it where the driver container is deployed |
| `the profile names PF "<if>", which is not on node "<node>"` | C00.8: the profile does not describe this node | fix the profile before asking for a reboot window |
| `no committed provenance record yet: commit the artifact the first run writes` | C41.4/C41.6 on a deployment with no committed contract | review the run artifact, then commit it as `baselines/tc-rh-041-provenance.json` |
| `a CRD schema changed since the record was committed (a version move)` | C41.4: the operator moved and the record did not | re-record the contract in the same change as the version move |
| `the deployment moved since the record was committed: <field> recorded ... now ...` | C41.6: contract drift | confirm the move is intended, then update the record; never widen the comparison to make it pass |
| `an input the schema does not declare was not refused by name` | C42.1: the API server accepted or pruned an undeclared field | the silent-ignore class is live on this build; record it and file against the operator that owns the CRD |
| `an unsupported field was accepted, so nothing downstream can tell it was ignored` | C42.2: the documented-unsupported field is accepted | this is the gap the case exists for; it must stay red until the field has a consumer |
| `silent no-op with no public tracker, so nothing will fix it` | C42.4: the matrix records a silent row with no owner | add the tracker to the row in `catalog.go`, never delete the row |
| `an absent input produced <status> instead of Blocked` | C42.5: the suite turned absence into a verdict | fix the probe; this is a defect in the suite, not in the cluster |
| `the bundle cannot answer a failure question without a second collection` | C40.5: an attribution drill is missing an artifact | add the artifact to the drill and to the collector, in that order |
| `the bundle is not safe to attach: credential-shaped text in ...` | C40.6: a dump carries credential material | redact it at collection (see the MachineConfig summary), never by exempting the scan |
| `the manifest lists artifacts that are missing or empty` | C40.1: a collection wrote nothing where it claimed to write | fix the collector; an empty file must carry its reason instead |

## CI

The offline guards run on every change to `tests/ocp/multiplane/**` (`.github/workflows/multiplane-guards.yml`,
also dispatchable by hand): unit guards (catalog↔baseline, row coverage, read-only, baseline resolution),
`go vet`, and a ginkgo dry run that proves suite discovery and labels without a cluster. The same set is
`make run-multiplane-pkg-unit-tests` locally. A version move that drops a row therefore fails CI with a job
that names the cause, not as one package among many in `make test`.

The cluster-facing half needs a multiplane cluster and is registered separately (Prow/Jenkins lane); the
offline lane is the gate that must stay green first.

## Safety rules the suite enforces

* **No cluster writes, with one named exception.** `internal/mpapi/readonly_test.go` parses the package
  and fails if any write verb (`Create`, `Patch`, `Update`, `Delete`, …) is called outside a reviewed
  helper. The permitted ones are the server-side dry-run probes — `dryRunPatch`, `dryRunCurrent` and the
  shared `patchDryRun` helper, all of which persist nothing — and, for TC-RH-032 only,
  `EnsureTrafficRunner` (creates the suite's own namespace-scoped credential) and `subjectAccessAllowed`
  (creates an authorization review, not cluster state). The forbidden write that case proves is sent with
  `dryRun=All`.
* **No host writes.** Every host command is checked against an allowlist of read-only binaries and
  rejected if it contains a write verb or a shell metacharacter.
* **No debug pods.** Host reads reuse operator daemon pods.
* **Disruptive cases are separate.** A case that reboots, drains or restarts anything carries the
  `disruptive` label and needs a named approval; nothing in TC-RH-010 is disruptive.

## Adding a case

Each case family has its own catalog, builder and committed baseline: `FieldMatrixCatalog()` plus
`tc-rh-010.json` for TC-RH-010, `CNICatalog()` plus `tc-rh-020-021-022.json` for the CNI family,
`SecurityCatalog()`, `PlatformCatalog()`, `ProvenanceCatalog()`, `SupportabilityCatalog()` and
`DiagnosticsCatalog()` with their own baselines. TC-RH-041
additionally commits a *contract* record (`tc-rh-041-provenance.json`), which is a different file from
its row baseline (`tc-rh-041.json`). A new
`boundary_*.go` spec picks its baseline with `LoadBaselineForCase` and the matching catalog key.

1. Add the row to `FieldMatrixCatalog()` in `internal/mpapi/catalog.go` with its expected verdict and,
   for a silent no-op, a public tracker.
2. Add the expectation to `internal/mpapi/tc-rh-010-baseline.json`.
3. Wire the probes in `rows_api.go` (or add a new `boundary_*.go` spec with its own catalog and
   baseline).
4. `UNIT_TEST=true go test -tags unit_test ./tests/ocp/multiplane/internal/...` — the offline tests
   fail if the catalog and the baseline disagree, if a row loses its probes, or if the package starts
   writing to the cluster.
