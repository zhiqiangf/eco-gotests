// Package tsparams provides test suite parameters and constants for the OCP
// multiplane verification suite.
package tsparams

import "time"

const (
	// TestNamespaceName is the disposable namespace this suite creates for itself.
	// It holds no profile-owned objects; the suite verifies those in place.
	TestNamespaceName = "multiplane-verify"

	// LabelSuite represents the multiplane suite label for test selection.
	LabelSuite = "ocpmultiplane"
	// LabelRHBoundary marks cases asserting the Red Hat side of the component seam.
	LabelRHBoundary = "rh-boundary"
	// LabelReadOnly marks cases that must not create, patch or delete cluster objects.
	LabelReadOnly = "read-only"
	// LabelTraffic marks portable functional traffic cases (completion and
	// placement, never a rate threshold).
	LabelTraffic = "traffic"
	// LabelDisruptive marks cases that drain, reboot or otherwise disturb a plane.
	LabelDisruptive = "disruptive"
	// LabelTargetGPU marks cases that require an approved GPU/CX-8 target bundle.
	LabelTargetGPU = "target-gpu"
	// LabelPreflight marks the read-only readiness gate.
	LabelPreflight = "preflight"

	// ResourceNamePrefix is the OpenShift device-plugin resource name prefix.
	ResourceNamePrefix = "openshift.io/"

	// DefaultTimeout represents default timeout for general read-only operations.
	DefaultTimeout = 120 * time.Second
	// WaitTimeout represents default timeout for waiting operations.
	WaitTimeout = 20 * time.Minute
	// RetryInterval represents retry interval for ginkgo Eventually functions.
	RetryInterval = 3 * time.Second
)
