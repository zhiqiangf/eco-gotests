package mpapi

// RowSpec is the static description of one matrix row: what it tests, who acts on it, what the
// last verified observation was, and which public tracker owns a silent no-op.
//
// This table is the committed contract. The runtime row set is built from it, and a baseline that
// no longer matches it fails the suite offline, so a version move cannot silently drop a row.
type RowSpec struct {
	// Case is the case id the row belongs to, e.g. TC-RH-010 or TC-RH-021.
	Case string
	// ID is the row id used by the plan and by the baseline file.
	ID string
	// Field is the object path the probe reads.
	Field string
	// Producer is the component that writes the field.
	Producer string
	// Consumer is the component that must act on it on the host.
	Consumer string
	// Control marks a calibration row: when a control row does not pass, no verdict is trusted.
	Control bool
	// ExpectedVerdict is the last verified verdict, and what a regression is measured against.
	ExpectedVerdict Verdict
	// Expected layers carry the hard per-layer expectations, where the plan states one.
	Expected map[Layer]Status
	// Tracker is the public tracker or upstream change that owns the current state.
	Tracker string
	// FailSilentIssue records where a silent no-op is tracked. A fail-silent verdict without one
	// is a suite failure, so an accepted-and-ignored field cannot be reported and forgotten.
	FailSilentIssue string
}

const (
	// CaseKeyFieldMatrix is the baseline key of the field matrix family.
	CaseKeyFieldMatrix = "TC-RH-010"
	// CaseKeyCNI is the baseline key of the CNI and IPAM family.
	CaseKeyCNI = "TC-RH-CNI"
)

// FieldMatrixCatalog is the committed TC-RH-010 row set.
func FieldMatrixCatalog() []RowSpec {
	return []RowSpec{
		{
			Case: CaseKeyFieldMatrix,
			ID:   "R1", Field: "SriovNetworkPoolConfig.spec.ovsHardwareOffloadConfig.name",
			Producer: "Spectrum-X profile or its owner", Consumer: "SR-IOV poolconfig controller to MachineConfig",
			Control:         true,
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			ID: "R2", Field: "SriovNetworkPoolConfig.spec.ovsHardwareOffloadConfig.otherConfig",
			Producer: "NVIDIA Spectrum-X controller", Consumer: "k8splugin to ovs-vswitchd service options",
			ExpectedVerdict: VerdictFailSilent,
			Expected:        map[Layer]Status{LayerConsumer: StatusFailSilent},
			Tracker:         "OCPBUGS-137687",
			FailSilentIssue: "OCPBUGS-137687",
		},
		{
			ID: "R3", Field: "SriovNetworkNodePolicy.spec.devlinkParams",
			Producer: "Spectrum-X controller or NIC configuration", Consumer: "Mellanox plugin to devlink and firmware",
			ExpectedVerdict: VerdictBlocked,
			Expected:        map[Layer]Status{LayerCRDSchema: StatusFail},
			Tracker:         "openshift/sriov-network-operator#986, #1036",
		},
		{
			ID: "R4", Field: "SriovNetworkNodePolicy.spec.bridge.groupingPolicy",
			Producer: "Spectrum-X profile", Consumer: "bridge lifecycle in the SR-IOV daemon",
			ExpectedVerdict: VerdictBlocked,
			Expected:        map[Layer]Status{LayerCRDSchema: StatusFail},
			Tracker:         "openshift/sriov-network-operator#986, #1036",
		},
		{
			ID: "R5", Field: "NetworkAttachmentDefinition.spec.config rdmaQoS and rdmaDeviceName",
			Producer: "Spectrum-X controller, per rail", Consumer: "RDMA CNI binary",
			ExpectedVerdict: VerdictBlocked,
			Expected:        map[Layer]Status{LayerCRDSchema: StatusPass, LayerConsumer: StatusBlocked},
			Tracker:         "k8snetworkplumbingwg/rdma-cni",
		},
		{
			ID: "R6", Field: "SriovNetworkPoolConfig.spec.rdmaMode",
			Producer: "Spectrum-X profile", Consumer: "SR-IOV daemon to ib_core.netns_mode and rdma system mode",
			Control:         true,
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			ID: "R7", Field: "NicInterfaceNameTemplate rail naming",
			Producer: "NIC configuration operator", Consumer: "udev at boot",
			ExpectedVerdict: VerdictPartial,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			ID: "R8", Field: "SpectrumXRailPoolConfig to rail NADs and device resources",
			Producer: "Spectrum-X controller", Consumer: "SR-IOV device plugin allocatable, Multus attach",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			ID: "R9", Field: "NicClusterPolicy driver and OFED settings",
			Producer: "NVIDIA network operator", Consumer: "driver container on the node",
			ExpectedVerdict: VerdictPass,
		},
		{
			ID: "R10", Field: "NicClusterPolicy.spec.spectrumXOptimized.version",
			Producer: "profile owner", Consumer: "Spectrum-X controller to NIC parameters",
			ExpectedVerdict: VerdictPass,
		},
	}
}

// RowSpecByID returns the catalog entry for a row id.
func RowSpecByID(id string) (RowSpec, bool) {
	for _, spec := range FieldMatrixCatalog() {
		if spec.ID == id {
			return spec, true
		}
	}

	return RowSpec{}, false
}
