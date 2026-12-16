package mpapi

const (
	// CaseSecurityContract is TC-RH-030: the privileged workload contract.
	CaseSecurityContract = "TC-RH-030"
	// CaseSecurityTrust is TC-RH-031: trust and signing.
	CaseSecurityTrust = "TC-RH-031"
	// CaseSecurityRunner is TC-RH-032: the least-privilege traffic runner.
	CaseSecurityRunner = "TC-RH-032"

	// CaseKeySecurityFamily is the baseline key for the three security cases.
	CaseKeySecurityFamily = "TC-RH-SEC"
)

// SecurityCatalog is the committed TC-RH-030/031/032 row set.
//
// C32.2 is the only row that issues a write, and it does so twice over safely: it acts as the
// suite's own ServiceAccount by impersonation, and the attempted create is sent with dryRun=All, so a
// permission bug cannot leave an object behind. The privilege-growth row is what makes the minimum
// set enforceable instead of aspirational.
func SecurityCatalog() []RowSpec {
	return []RowSpec{
		{
			Case: CaseSecurityContract, ID: "C30.1",
			Field:    "SCC in force for each NVIDIA workload family",
			Producer: "NVIDIA operators (pod specs)", Consumer: "SCC admission on the node",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseSecurityContract, ID: "C30.2",
			Field:    "privilege set per workload family: privileged, host namespaces, capabilities, hostPath",
			Producer: "NVIDIA operators (pod specs)", Consumer: "kubelet and CRI-O on the node",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseSecurityContract, ID: "C30.3",
			Field:    "privilege set and SCC survive a reboot",
			Producer: "NVIDIA operators", Consumer: "kubelet after a node reboot",
			ExpectedVerdict: VerdictBlocked,
			Expected:        map[Layer]Status{LayerConsumer: StatusBlocked},
			Tracker:         "needs an approved reboot; not a read-only step",
		},
		{
			Case: CaseSecurityContract, ID: "C30.4",
			Field:    "the suite's traffic runner holds no privileged SCC",
			Producer: "this suite (RBAC it creates)", Consumer: "SCC admission",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseSecurityTrust, ID: "C31.1",
			Field:    "image trust policy the node enforces, recorded per image digest",
			Producer: "cluster image configuration", Consumer: "CRI-O policy on the node",
			ExpectedVerdict: VerdictFail,
			Expected:        map[Layer]Status{LayerConsumer: StatusFail},
			Tracker:         "no image policy configured: every reference is accepted without verification",
		},
		{
			Case: CaseSecurityTrust, ID: "C31.2",
			Field:    "kernel module signing against Secure Boot state",
			Producer: "RHCOS kernel and the driver module", Consumer: "kernel module loader",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseSecurityRunner, ID: "C32.1",
			Field:    "traffic runner RBAC: no permission to change policy, NAD or bridge configuration",
			Producer: "this suite", Consumer: "the API server's authorization layer",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseSecurityRunner, ID: "C32.2",
			Field:    "forbidden write attempted as the runner is rejected",
			Producer: "this suite", Consumer: "the API server's authorization layer",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseSecurityRunner, ID: "C32.3",
			Field:    "the runner can still attach pinned NADs and create its workload",
			Producer: "this suite", Consumer: "the API server's authorization layer",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
	}
}

// SecurityRowSpecByID returns the catalog entry for a security row id.
func SecurityRowSpecByID(id string) (RowSpec, bool) {
	for _, spec := range SecurityCatalog() {
		if spec.ID == id {
			return spec, true
		}
	}

	return RowSpec{}, false
}

// forbiddenRunnerResources are the resources the traffic runner must never be able to change: a runner
// that can edit policy, NADs or bridge configuration is not least privilege, it is a second owner.
func forbiddenRunnerResources() []runnerPermission {
	return []runnerPermission{
		{Group: "k8s.cni.cncf.io", Resource: "network-attachments"},
		{Group: "sriovnetwork.openshift.io", Resource: "sriovnetworkpoolconfigs"},
		{Group: "sriovnetwork.openshift.io", Resource: "sriovnetworknodepolicies"},
		{Group: "sriovnetwork.openshift.io", Resource: "sriovnetworks"},
		{Group: "sriovnetwork.openshift.io", Resource: "ovsnetworks"},
	}
}

// forbiddenRunnerVerbs are the verbs that would let the runner change state.
func forbiddenRunnerVerbs() []string {
	return []string{"create", "update", "patch", "delete", "deletecollection"}
}
