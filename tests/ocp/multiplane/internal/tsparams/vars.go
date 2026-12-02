// Package tsparams provides test suite parameters and constants for the OCP
// multiplane verification suite.
package tsparams

import (
	sriovv1 "github.com/k8snetworkplumbingwg/sriov-network-operator/api/v1"
	"github.com/openshift-kni/k8sreporter"
	mcfgv1 "github.com/openshift/api/machineconfiguration/v1"
)

var (
	// Labels represent the suite-level labels applied to all tests in the suite.
	Labels = []string{LabelSuite}

	// ReporterCRDsToDump tells the reporter what CRDs to dump on failure. The
	// suite never writes these objects; they are dumped to explain a failure.
	ReporterCRDsToDump = []k8sreporter.CRData{
		{Cr: &mcfgv1.MachineConfigPoolList{}},
		{Cr: &sriovv1.SriovNetworkNodePolicyList{}},
		{Cr: &sriovv1.SriovNetworkPoolConfigList{}},
		{Cr: &sriovv1.SriovNetworkList{}},
		{Cr: &sriovv1.SriovNetworkNodeStateList{}},
		{Cr: &sriovv1.SriovOperatorConfigList{}},
		{Cr: &sriovv1.OVSNetworkList{}},
	}

	// ReporterNamespacesToDump tells the reporter what namespaces to dump on
	// failure. The operator namespace is a literal so a nil config at package init
	// cannot panic before suite setup fails clearly.
	ReporterNamespacesToDump = map[string]string{
		"openshift-sriov-network-operator": "openshift-sriov-network-operator",
		TestNamespaceName:                  "other",
	}
)
