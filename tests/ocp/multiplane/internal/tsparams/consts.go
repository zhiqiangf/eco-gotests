// Package tsparams provides test suite parameters and constants for OCP multiplane boundary tests.
package tsparams

import "time"

const (
	// LabelSuite is the multiplane suite label used for test selection.
	LabelSuite = "ocpmultiplane"
	// LabelBoundary marks cases that assert the Red Hat side of the Red Hat to NVIDIA seam.
	LabelBoundary = "rh-boundary"
	// LabelReadOnly marks cases that never create, patch or delete a cluster object.
	LabelReadOnly = "read-only"
	// LabelDisruptive marks cases that reboot, drain or otherwise disturb the cluster.
	LabelDisruptive = "disruptive"
	// LabelFieldMatrix is the TC-RH-010 label.
	LabelFieldMatrix = "tc-rh-010"
	// LabelCNI is the TC-RH-020/021/022 label.
	LabelCNI = "tc-rh-cni"
	// LabelSecurity is the TC-RH-030/031/032 label.
	LabelSecurity = "tc-rh-security"
	// LabelPlatform is the TC-RH-001/002/003 label.
	LabelPlatform = "tc-rh-platform"
	// LabelProvenance is the TC-RH-041 label.
	LabelProvenance = "tc-rh-041"
	// LabelSupportability is the TC-RH-042 label.
	LabelSupportability = "tc-rh-042"
	// LabelDiagnostics is the TC-RH-040 label.
	LabelDiagnostics = "tc-rh-040"

	// CaseFieldMatrix is the case id of the CRD to producer field matrix.
	CaseFieldMatrix = "TC-RH-010"
	// CaseDiagnosticsSeam is the case id reported for the diagnosis bundle case.
	CaseDiagnosticsSeam = "TC-RH-040"
	// CaseSupportabilitySeam is the case id reported for the supportability case.
	CaseSupportabilitySeam = "TC-RH-042"
	// CaseProvenanceSeam is the case id reported for the provenance case.
	CaseProvenanceSeam = "TC-RH-041"
	// CasePlatformSeam is the case id reported for the platform lifecycle family.
	CasePlatformSeam = "TC-RH-001-002-003"
	// CaseSecuritySeam is the case id reported for the security and trust family.
	CaseSecuritySeam = "TC-RH-030-031-032"
	// CaseCNISeam is the case id reported for the CNI and IPAM family. It is also a Ginkgo label, so
	// it must not carry "/" - the three case ids are listed in the suite README instead.
	CaseCNISeam = "TC-RH-020-021-022"

	// TestNamespaceName is the namespace the suite may own; boundary cases need no workload namespace.
	TestNamespaceName = "multiplane-boundary-tests"

	// DefaultNamespace is used when a probe needs a namespace and none is configured.
	DefaultNamespace = "openshift-sriov-network-operator"

	// SRDIOperatorNamespace is the namespace of the Red Hat SR-IOV network operator.
	SRDIOperatorNamespace = "openshift-sriov-network-operator"
	// NNOperatorNamespace is the namespace of the NVIDIA network operator.
	NNOperatorNamespace = "nvidia-network-operator"
	// MCONamespace is the namespace of the machine config daemon pods.
	MCONamespace = "openshift-machine-config-operator"

	// MCODaemonName is the k8s-app label value of the machine config daemon pods.
	MCODaemonName = "machine-config-daemon"

	// DefaultTimeout is the budget for a single probe step.
	DefaultTimeout = 2 * time.Minute
	// PodReadyTimeout is the budget for waiting for a host-access pod to be running.
	PodReadyTimeout = 5 * time.Minute
)

// ReporterNamespacesToDump lists namespaces dumped when a boundary case fails.
var ReporterNamespacesToDump = []string{SRDIOperatorNamespace, NNOperatorNamespace, MCONamespace}

// ReporterCRDsToDump lists CRD names dumped when a boundary case fails.
var ReporterCRDsToDump = []string{
	"sriovnetworkpoolconfigs.sriovnetwork.openshift.io",
	"sriovnetworknodepolicies.sriovnetwork.openshift.io",
	"nicclusterpolicies.mellanox.com",
	"nicinterfacenametemplates.mellanox.com",
	"spectrumxrailpoolconfigs.mellanox.com",
}
