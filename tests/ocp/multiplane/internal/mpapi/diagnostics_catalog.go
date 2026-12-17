package mpapi

const (
	// CaseDiagnostics is TC-RH-040: diagnosis bundle completeness.
	CaseDiagnostics = "TC-RH-040"

	// CaseKeyDiagnosticsFamily is the baseline key of the diagnostics case.
	CaseKeyDiagnosticsFamily = "TC-RH-040"
)

// DiagnosticsCatalog is the committed TC-RH-040 row set.
//
// The case collects one bundle, then asks whether a reader could attribute a failure from it alone. The
// rows are checks on the artefact, not on the cluster: the same bundle can be re-checked months later,
// which is what makes "one must-gather plus scoped dumps answers which component broke" testable.
func DiagnosticsCatalog() []RowSpec {
	return []RowSpec{
		{
			Case: CaseDiagnostics, ID: "C40.1",
			Field:    "bundle index is self-describing and every listed artifact exists",
			Producer: "this suite's collector", Consumer: "the reader who opens the bundle later",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseDiagnostics, ID: "C40.2",
			Field:    "Red Hat half: SR-IOV policies and node state, network operator, pools, nodes",
			Producer: "the Red Hat operator stack", Consumer: "attribution to a Red Hat component",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseDiagnostics, ID: "C40.3",
			Field:    "NVIDIA half: NIC cluster policy, IPAM pools, rail naming, rail pools, operator version",
			Producer: "the NVIDIA operator stack", Consumer: "attribution to an NVIDIA component",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseDiagnostics, ID: "C40.4",
			Field:    "host half: OVS bridges and datapath, RDMA links, kernel arguments, driver, VFs, events",
			Producer: "the node under test", Consumer: "attribution to the host layer",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseDiagnostics, ID: "C40.5",
			Field:    "every failure question is answerable from the bundle alone",
			Producer: "this suite's collector", Consumer: "the reviewer who must name the broken component",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseDiagnostics, ID: "C40.6",
			Field:    "bundle is safe to attach: no credential material, no Secret, bounded size",
			Producer: "this suite's collector", Consumer: "everyone who will read the attached bundle",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
	}
}

// DiagnosticsRowSpecByID returns the catalog entry for a diagnostics row id.
func DiagnosticsRowSpecByID(id string) (RowSpec, bool) {
	for _, spec := range DiagnosticsCatalog() {
		if spec.ID == id {
			return spec, true
		}
	}

	return RowSpec{}, false
}
