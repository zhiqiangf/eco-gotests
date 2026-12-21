package mpapi

const (
	// CaseCNIChaining is TC-RH-020: CNI chaining and ownership.
	CaseCNIChaining = "TC-RH-020"
	// CaseCNIIPAM is TC-RH-021: NV-IPAM on immutable RHCOS.
	CaseCNIIPAM = "TC-RH-021"
	// CaseCNIIsolation is TC-RH-022: OVN-K primary network isolation.
	CaseCNIIsolation = "TC-RH-022"

	// CaseKeyCNIFamily is the baseline key for the three CNI cases, which share one array.
	CaseKeyCNIFamily = CaseKeyCNI
)

// CNICatalog is the committed TC-RH-020/021/022 row set.
//
// Every row is read-only. The two steps that genuinely need a cluster write — a deliberate pod crash
// to prove no address leaks, and a traffic smoke — are present as Blocked rows naming the missing
// step, so the gap is visible in the matrix instead of hidden in a comment.
func CNICatalog() []RowSpec {
	return []RowSpec{
		{
			Case: CaseCNIChaining, ID: "C20.1",
			Field:    "runtime CNI config directory: primary configuration and ordering",
			Producer: "cluster network operator", Consumer: "container runtime (CRI-O) and kubelet",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseCNIChaining, ID: "C20.2",
			Field:    "plugin_dirs: binaries the primary chain needs",
			Producer: "cluster network operator", Consumer: "container runtime plugin lookup",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseCNIChaining, ID: "C20.3",
			Field:    "plugin_dirs: no directory shadows another",
			Producer: "cluster network operator plus NVIDIA components", Consumer: "container runtime plugin lookup",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseCNIIPAM, ID: "C21.1",
			Field:    "nv-ipam --cni-bin-dir versus the runtime plugin_dirs",
			Producer: "NVIDIA network operator (nv-ipam daemonset)", Consumer: "container runtime plugin lookup",
			ExpectedVerdict: VerdictFail,
			Expected:        map[Layer]Status{LayerConsumer: StatusFail},
			Tracker:         "nv-ipam chart default --cni-bin-dir on immutable RHCOS (needs a Helm override)",
		},
		{
			Case: CaseCNIIPAM, ID: "C21.2",
			Field:    "CIDRPool allocations name live nodes",
			Producer: "nv-ipam", Consumer: "nv-ipam node daemon",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseCNIIPAM, ID: "C21.3",
			Field:    "per-node pool prefix routed on the node",
			Producer: "nv-ipam", Consumer: "kernel routing table on the data node",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseCNIIPAM, ID: "C21.4",
			Field:    "no allocated address after a deliberate pod crash",
			Producer: "nv-ipam", Consumer: "nv-ipam node daemon",
			ExpectedVerdict: VerdictBlocked,
			Expected:        map[Layer]Status{LayerConsumer: StatusBlocked},
			Tracker:         "needs a workload restart; not a read-only step",
		},
		{
			Case: CaseCNIIPAM, ID: "C21.5",
			Field:    "what a rail pod actually sees: routes via the pool gateway, and the neighbours it resolved",
			Producer: "nv-ipam (or, until the platform distributes them, a per-pod workaround)",
			Consumer: "the workload the rail exists for",
			// Expected on the LaunchPad deployment today: the fabric now routes and the pools
			// distribute, but XPlane steering still flaps kernel-IP flows. The row measures
			// what the pod sees; reachability per flow is NHE-2691's verification.
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
			Tracker:         "NHE-2692 (fabric applied 2026-12-21); NHE-2691 owns the workload run",
		},
		{
			Case: CaseCNIIsolation, ID: "C22.1",
			Field:    "primary network healthy: clusteroperator/network and node readiness",
			Producer: "cluster network operator", Consumer: "OVN-Kubernetes on every node",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerAccepted: StatusPass},
		},
		{
			Case: CaseCNIIsolation, ID: "C22.2",
			Field:    "isolation evidence for this profile revision: tft-ovnk lane",
			Producer: "tft-ovnk CI lane", Consumer: "isolation verdict",
			ExpectedVerdict: VerdictPartial,
			Expected:        map[Layer]Status{LayerAccepted: StatusPass},
			Tracker:         "tft-ovnk lane artifact",
		},
	}
}

// CNIRowSpecByID returns the catalog entry for a CNI row id.
func CNIRowSpecByID(id string) (RowSpec, bool) {
	for _, spec := range CNICatalog() {
		if spec.ID == id {
			return spec, true
		}
	}

	return RowSpec{}, false
}
