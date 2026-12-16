package mpapi

const (
	// CasePlatformLifecycle is TC-RH-001: MachineConfig convergence.
	CasePlatformLifecycle = "TC-RH-001"
	// CasePlatformABI is TC-RH-002: worker OS to driver ABI.
	CasePlatformABI = "TC-RH-002"
	// CasePlatformReboot is TC-RH-003: reboot with hwplb state.
	CasePlatformReboot = "TC-RH-003"

	// CaseKeyPlatformFamily is the baseline key for the three lifecycle cases.
	CaseKeyPlatformFamily = "TC-RH-PLATFORM"
)

// PlatformCatalog is the committed TC-RH-001/002/003 row set.
//
// The read-only rows compare what the MachineConfig declares with what the node is running, and what
// the driver container claims with the kernel the node boots. The reboot rows are present and Blocked:
// they need a named approval, and a matrix that hides them behind a comment is how a lifecycle gap
// survives a release.
func PlatformCatalog() []RowSpec {
	return []RowSpec{
		{
			Case: CasePlatformLifecycle, ID: "C00.1",
			Field:    "kernel arguments the MachineConfig declares are live on the node",
			Producer: "Machine Config Operator", Consumer: "kernel command line on the node",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CasePlatformLifecycle, ID: "C00.2",
			Field:    "MachineConfigPool settled: rendered, updated, not degraded",
			Producer: "Machine Config Operator", Consumer: "the pool the node belongs to",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerAccepted: StatusPass},
		},
		{
			Case: CasePlatformLifecycle, ID: "C00.3",
			Field:    "1G hugepages and IOMMU in effect",
			Producer: "MachineConfig or tuned profile", Consumer: "kernel and sysfs on the node",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CasePlatformLifecycle, ID: "C00.4",
			Field:    "irdma blacklisted and ib_core netns_mode recorded",
			Producer: "MachineConfig", Consumer: "module loader and ib_core on the node",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CasePlatformLifecycle, ID: "C00.5",
			Field:    "the MachineConfig-derived set is unchanged after a reboot",
			Producer: "Machine Config Operator", Consumer: "kernel and module loader after a reboot",
			ExpectedVerdict: VerdictBlocked,
			Expected:        map[Layer]Status{LayerConsumer: StatusBlocked},
			Tracker:         "needs an approved reboot; not a read-only step",
		},
		{
			Case: CasePlatformABI, ID: "C00.6",
			Field:    "kernel NEVRA matches the DOCA driver container's build source",
			Producer: "NVIDIA network operator (driver container)", Consumer: "kernel module loader",
			ExpectedVerdict: VerdictBlocked,
			Expected:        map[Layer]Status{LayerConsumer: StatusBlocked},
			Tracker:         "needs a running DOCA driver container to compare against",
		},
		{
			Case: CasePlatformABI, ID: "C00.7",
			Field:    "mlx5_core and mlx5_fwctl resolve, and their build is recorded",
			Producer: "driver container or in-tree kernel", Consumer: "module loader on the node",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CasePlatformReboot, ID: "C00.8",
			Field:    "pre-reboot host facts: VFs, bridge, RDMA device and GID",
			Producer: "the node under test", Consumer: "the comparison a later reboot run makes",
			ExpectedVerdict: VerdictBlocked,
			Expected:        map[Layer]Status{LayerConsumer: StatusBlocked},
			Tracker:         "needs a profile whose PF exists on the data node",
		},
		{
			Case: CasePlatformReboot, ID: "C00.9",
			Field:    "post-reboot state matches the recorded pre-reboot facts",
			Producer: "the node under test", Consumer: "the comparison a later reboot run makes",
			ExpectedVerdict: VerdictBlocked,
			Expected:        map[Layer]Status{LayerConsumer: StatusBlocked},
			Tracker:         "needs a named approval, one plane drained at a time",
		},
	}
}

// PlatformRowSpecByID returns the catalog entry for a platform row id.
func PlatformRowSpecByID(id string) (RowSpec, bool) {
	for _, spec := range PlatformCatalog() {
		if spec.ID == id {
			return spec, true
		}
	}

	return RowSpec{}, false
}
