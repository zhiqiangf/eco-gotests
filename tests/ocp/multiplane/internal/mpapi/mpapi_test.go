//go:build unit_test

package mpapi

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
)

// verdictCases are the decision-order cases of the matrix.
var verdictCases = []struct {
	name    string
	results []LayerResult
	want    Verdict
}{
	{
		name: "every layer crosses",
		results: []LayerResult{
			{Layer: LayerAPIType, Status: StatusPass},
			{Layer: LayerCRDSchema, Status: StatusPass},
			{Layer: LayerAccepted, Status: StatusPass},
			{Layer: LayerConsumer, Status: StatusPass},
			{Layer: LayerWatchScope, Status: StatusPass},
		},
		want: VerdictPass,
	},
	{
		name: "field absent from the lineage is not a failure",
		results: []LayerResult{
			{Layer: LayerAPIType, Status: StatusNotApplicable},
			{Layer: LayerConsumer, Status: StatusPass},
		},
		want: VerdictNotApplicable,
	},
	{
		name: "schema rejection is a version gap, not a defect",
		results: []LayerResult{
			{Layer: LayerAPIType, Status: StatusPass},
			{Layer: LayerCRDSchema, Status: StatusFail},
			{Layer: LayerConsumer, Status: StatusPass},
		},
		want: VerdictBlocked,
	},
	{
		name: "accepted with no host effect is the silent class",
		results: []LayerResult{
			{Layer: LayerAPIType, Status: StatusPass},
			{Layer: LayerCRDSchema, Status: StatusPass},
			{Layer: LayerAccepted, Status: StatusPass},
			{Layer: LayerConsumer, Status: StatusFailSilent},
		},
		want: VerdictFailSilent,
	},
	{
		name: "controller error is loud",
		results: []LayerResult{
			{Layer: LayerAPIType, Status: StatusPass},
			{Layer: LayerCRDSchema, Status: StatusPass},
			{Layer: LayerAccepted, Status: StatusFail},
			{Layer: LayerConsumer, Status: StatusPass},
		},
		want: VerdictFail,
	},
	{
		name: "orphaned object is a failure",
		results: []LayerResult{
			{Layer: LayerAPIType, Status: StatusPass},
			{Layer: LayerCRDSchema, Status: StatusPass},
			{Layer: LayerAccepted, Status: StatusPass},
			{Layer: LayerConsumer, Status: StatusPass},
			{Layer: LayerWatchScope, Status: StatusFail},
		},
		want: VerdictFail,
	},
	{
		name: "consumer probe that cannot run is blocked, never pass",
		results: []LayerResult{
			{Layer: LayerAPIType, Status: StatusPass},
			{Layer: LayerCRDSchema, Status: StatusPass},
			{Layer: LayerAccepted, Status: StatusPass},
			{Layer: LayerConsumer, Status: StatusBlocked},
		},
		want: VerdictBlocked,
	},
	{
		name: "unprobed layer makes the verdict partial, not pass",
		results: []LayerResult{
			{Layer: LayerAPIType, Status: StatusPass},
			{Layer: LayerCRDSchema, Status: StatusPass},
			{Layer: LayerConsumer, Status: StatusNotRun},
		},
		want: VerdictPartial,
	},
	{
		name:    "no probe at all is not run",
		results: []LayerResult{{Layer: LayerAPIType, Status: StatusNotRun}},
		want:    VerdictNotRun,
	},
	{
		name:    "a layer that does not apply to this build is not applicable, not not-run",
		results: []LayerResult{{Layer: LayerConsumer, Status: StatusNotApplicable}},
		want:    VerdictNotApplicable,
	},
}

// TestEvaluateVerdicts pins the decision order of the matrix: a schema rejection is a version gap,
// an accepted field with no host effect is the silent class, and an unprobed layer is never a pass.
func TestEvaluateVerdicts(t *testing.T) {
	t.Parallel()

	for _, test := range verdictCases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			if got := Evaluate(test.results); got != test.want {
				t.Errorf("Evaluate() = %s, want %s", got, test.want)
			}
		})
	}
}

// TestKnownBadConfigurationReportsFail is the negative control: the assertion set must be able to
// report a failure, not only a pass.
func TestKnownBadConfigurationReportsFail(t *testing.T) {
	t.Parallel()

	knownBad := []LayerResult{
		{Layer: LayerAPIType, Status: StatusPass},
		{Layer: LayerCRDSchema, Status: StatusPass},
		{Layer: LayerAccepted, Status: StatusPass},
		{Layer: LayerConsumer, Status: StatusFail, Detail: "hw-offload is off"},
		{Layer: LayerWatchScope, Status: StatusPass},
	}

	if got := Evaluate(knownBad); got != VerdictFail {
		t.Fatalf("known-bad row reported %s, want Fail", got)
	}
}

// TestCalibrationError refuses to trust a run whose control rows did not pass.
func TestCalibrationError(t *testing.T) {
	t.Parallel()

	passing := []RowResult{
		{ID: "R1", Control: true, Verdict: VerdictPass},
		{ID: "R2", Verdict: VerdictFailSilent},
	}

	if err := CalibrationError(passing); err != nil {
		t.Fatalf("CalibrationError() = %v, want nil", err)
	}

	broken := []RowResult{{ID: "R6", Control: true, Verdict: VerdictBlocked}}

	err := CalibrationError(broken)
	if err == nil {
		t.Fatal("CalibrationError() = nil, want an error for a control row that did not pass")
	}
}

// TestBaselineMatchesCatalog is the offline coverage guard: dropping a row from the catalog, or
// changing a committed expectation, fails here without a cluster.
func TestBaselineMatchesCatalog(t *testing.T) {
	t.Parallel()

	baseline, err := LoadBaseline("")
	if err != nil {
		t.Fatalf("LoadBaseline() error = %v", err)
	}

	catalog := FieldMatrixCatalog()
	indexed := baseline.RowsByID()

	if len(catalog) != len(baseline.Rows) {
		t.Errorf("catalog has %d rows, baseline has %d", len(catalog), len(baseline.Rows))
	}

	for _, spec := range catalog {
		row, found := indexed[spec.ID]
		if !found {
			t.Errorf("baseline is missing row %s", spec.ID)

			continue
		}

		if row.Verdict != spec.ExpectedVerdict {
			t.Errorf("row %s baseline verdict %s disagrees with catalog %s",
				spec.ID, row.Verdict, spec.ExpectedVerdict)
		}

		if spec.FailSilentIssue == "" && spec.ExpectedVerdict == VerdictFailSilent {
			t.Errorf("row %s expects a silent no-op with no tracker", spec.ID)
		}
	}
}

// TestBuildFieldMatrixRowsCoversCatalog proves the probe builders cover every catalog row.
func TestBuildFieldMatrixRowsCoversCatalog(t *testing.T) {
	t.Parallel()

	profile := sampleProfile()

	rows, err := BuildFieldMatrixRows(&Env{Profile: profile})
	if err != nil {
		t.Fatalf("BuildFieldMatrixRows() error = %v", err)
	}

	if len(rows) != len(FieldMatrixCatalog()) {
		t.Fatalf("built %d rows, catalog has %d", len(rows), len(FieldMatrixCatalog()))
	}

	for _, row := range rows {
		if len(row.Probes) == 0 {
			t.Errorf("row %s built no probes", row.Spec.ID)
		}
	}
}

// TestMissingProfileInputsBlockRows checks that an incomplete profile reports Blocked instead of
// failing or, worse, passing on a guessed object name.
func TestMissingProfileInputsBlockRows(t *testing.T) {
	t.Parallel()

	profile := sampleProfile()
	profile.Objects.PoolConfigs = nil

	rows, err := BuildFieldMatrixRows(&Env{Profile: profile})
	if err != nil {
		t.Fatalf("BuildFieldMatrixRows() error = %v", err)
	}

	for _, row := range rows {
		if row.Spec.ID != "R1" && row.Spec.ID != "R2" && row.Spec.ID != "R6" {
			continue
		}

		result := row.Run(context.Background(), &Env{Profile: profile})

		if result.Verdict != VerdictBlocked {
			t.Errorf("row %s with no poolConfig reported %s, want Blocked", row.Spec.ID, result.Verdict)
		}
	}
}

// TestLoadProfileRejectsBadSchema keeps a wrong profile from being read as an empty one.
func TestLoadProfileRejectsBadSchema(t *testing.T) {
	t.Parallel()

	path := t.TempDir() + "/profile.yaml"

	err := os.WriteFile(path, []byte("schemaVersion: 2\nprofile: x\nnodes: [{name: a}]\n"), 0o600)
	if err != nil {
		t.Fatalf("cannot write temp profile: %v", err)
	}

	if _, err := LoadProfile(path); err == nil {
		t.Fatal("LoadProfile() = nil error, want a schemaVersion error")
	}
}

// sampleProfile is a minimal valid profile used by the offline tests.
func sampleProfile() *Profile {
	return &Profile{
		SchemaVersion:  1,
		Profile:        "unit-test",
		RdmaMode:       "exclusive",
		SriovNamespace: "openshift-sriov-network-operator",
		NNONamespace:   "nvidia-network-operator",
		Nodes: []Node{{
			Name: "worker-0", Role: "worker", MCP: "worker",
			PFs: []PF{{Name: "ens1f0np0", BDF: "0000:3b:00.0"}}, RailNames: []string{"ens1f0np0"},
		}},
		Planes: []Plane{{Name: "plane0", Bridge: "br-xplane", NAD: "ns/nad0", ResourceName: "openshift.io/rail0"}},
		Objects: Objects{
			PoolConfigs:         []string{"pool0"},
			NodePolicies:        []string{"policy0"},
			RailPoolConfigs:     []string{"railpool0"},
			NicClusterPolicy:    "nic-cluster-policy",
			InterfaceNamePolicy: "rail-names",
		},
	}
}

// TestCNIBaselineMatchesCatalog is the offline coverage guard for the CNI family.
func TestCNIBaselineMatchesCatalog(t *testing.T) {
	t.Parallel()

	baseline, err := LoadBaselineForCase(CaseKeyCNIFamily)
	if err != nil {
		t.Fatalf("LoadBaselineForCase(%q) error = %v", CaseKeyCNIFamily, err)
	}

	catalog := CNICatalog()
	indexed := baseline.RowsByID()

	if len(catalog) != len(baseline.Rows) {
		t.Errorf("CNI catalog has %d rows, baseline has %d", len(catalog), len(baseline.Rows))
	}

	for _, spec := range catalog {
		row, found := indexed[spec.ID]
		if !found {
			t.Errorf("CNI baseline is missing row %s", spec.ID)

			continue
		}

		if row.Verdict != spec.ExpectedVerdict {
			t.Errorf("row %s baseline verdict %s disagrees with catalog %s", spec.ID, row.Verdict, spec.ExpectedVerdict)
		}

		if spec.Case == "" {
			t.Errorf("row %s names no case", spec.ID)
		}
	}
}

// TestBuildCNIRowsCoversCatalog proves every CNI catalog row has probes.
func TestBuildCNIRowsCoversCatalog(t *testing.T) {
	t.Parallel()

	profile := sampleProfile()

	rows, err := BuildCNIRows(&Env{Profile: profile}, CNIOptions{})
	if err != nil {
		t.Fatalf("BuildCNIRows() error = %v", err)
	}

	if len(rows) != len(CNICatalog()) {
		t.Fatalf("built %d rows, catalog has %d", len(rows), len(CNICatalog()))
	}

	for _, row := range rows {
		if len(row.Probes) == 0 {
			t.Errorf("row %s built no probes", row.Spec.ID)
		}
	}
}

// TestCNIRowsRecordTheirCase keeps the evidence array groupable by case.
func TestCNIRowsRecordTheirCase(t *testing.T) {
	t.Parallel()

	profile := sampleProfile()

	rows, err := BuildCNIRows(&Env{Profile: profile}, CNIOptions{})
	if err != nil {
		t.Fatalf("BuildCNIRows() error = %v", err)
	}

	for _, row := range rows {
		result := row.Run(context.Background(), &Env{Profile: profile})

		if result.Case == "" {
			t.Errorf("row %s produced a result with no case", row.Spec.ID)
		}
	}
}

// TestParseRuntimeNetworkSection pins the parser that decides which CNI directories the runtime uses.
func TestParseRuntimeNetworkSection(t *testing.T) {
	t.Parallel()

	// The shape that matters: OCP 5.0 moved the configuration directory away from /etc/cni/net.d.
	contents := `[crio.network]
network_dir = "/etc/kubernetes/cni/net.d/"
plugin_dirs = [
    "/var/lib/cni/bin",
    "/opt/cni/bin",
]

[crio.metrics]
enable_metrics = true
`

	confDir, pluginDirs := parseRuntimeNetworkSection(contents)

	if confDir != "/etc/kubernetes/cni/net.d/" {
		t.Errorf("network_dir = %q, want /etc/kubernetes/cni/net.d/", confDir)
	}

	if len(pluginDirs) != 2 || pluginDirs[0] != "/var/lib/cni/bin" || pluginDirs[1] != "/opt/cni/bin" {
		t.Errorf("plugin_dirs = %v, want [/var/lib/cni/bin /opt/cni/bin]", pluginDirs)
	}
}

// TestSecurityBaselineMatchesCatalog is the offline coverage guard for the security family.
func TestSecurityBaselineMatchesCatalog(t *testing.T) {
	t.Parallel()

	baseline, err := LoadBaselineForCase(CaseKeySecurityFamily)
	if err != nil {
		t.Fatalf("LoadBaselineForCase(%q) error = %v", CaseKeySecurityFamily, err)
	}

	catalog := SecurityCatalog()
	indexed := baseline.RowsByID()

	if len(catalog) != len(baseline.Rows) {
		t.Errorf("security catalog has %d rows, baseline has %d", len(catalog), len(baseline.Rows))
	}

	for _, spec := range catalog {
		row, found := indexed[spec.ID]
		if !found {
			t.Errorf("security baseline is missing row %s", spec.ID)

			continue
		}

		if row.Verdict != spec.ExpectedVerdict {
			t.Errorf("row %s baseline verdict %s disagrees with catalog %s", spec.ID, row.Verdict, spec.ExpectedVerdict)
		}
	}
}

// TestBuildSecurityRowsCoversCatalog proves every security catalog row has probes.
func TestBuildSecurityRowsCoversCatalog(t *testing.T) {
	t.Parallel()

	profile := sampleProfile()

	rows, err := BuildSecurityRows(&Env{Profile: profile}, DefaultTrafficRunner("multiplane-boundary-tests"))
	if err != nil {
		t.Fatalf("BuildSecurityRows() error = %v", err)
	}

	if len(rows) != len(SecurityCatalog()) {
		t.Fatalf("built %d rows, catalog has %d", len(rows), len(SecurityCatalog()))
	}

	for _, row := range rows {
		if len(row.Probes) == 0 {
			t.Errorf("row %s built no probes", row.Spec.ID)
		}
	}
}

// TestPrivilegeBaselineIsUsable is the enforcement half of "written down": the file must parse and
// describe every family the cases look for.
func TestPrivilegeBaselineIsUsable(t *testing.T) {
	t.Parallel()

	baseline, err := LoadPrivilegeBaseline()
	if err != nil {
		t.Fatalf("LoadPrivilegeBaseline() error = %v", err)
	}

	for _, family := range baseline.Families {
		if family.Family == "" || family.Namespace == "" || family.NamePrefix == "" {
			t.Errorf("family %+v is not selectable", family)
		}
	}

	if _, found := baseline.Family("nv-ipam-node"); !found {
		t.Error("the privilege baseline does not cover nv-ipam-node")
	}
}

// TestPrivilegeGrowthIsDetected proves the ceiling fails in the growth direction, not just the happy one.
func TestPrivilegeGrowthIsDetected(t *testing.T) {
	t.Parallel()

	baseline, err := LoadPrivilegeBaseline()
	if err != nil {
		t.Fatalf("LoadPrivilegeBaseline() error = %v", err)
	}

	ceiling, found := baseline.Family("nv-ipam-controller")
	if !found {
		t.Fatal("the privilege baseline does not cover nv-ipam-controller")
	}

	atCeiling := observedPrivilege{Family: ceiling.Family, SCC: "restricted-v2"}
	if growth := atCeiling.growth(ceiling); len(growth) != 0 {
		t.Errorf("a workload at the ceiling reported growth: %v", growth)
	}

	grown := observedPrivilege{
		Family:         ceiling.Family,
		SCC:            "privileged",
		Privileged:     true,
		Capabilities:   []string{"SYS_ADMIN"},
		HostPathMounts: []string{"/etc/kubernetes"},
	}
	growth := grown.growth(ceiling)

	if len(growth) < 3 {
		t.Fatalf("growth = %v, want privileged, capability and hostPath findings", growth)
	}
}

// TestRunnerRoleIsLeastPrivilege proves the role the suite creates cannot change configuration.
func TestRunnerRoleIsLeastPrivilege(t *testing.T) {
	t.Parallel()

	for _, rule := range runnerRoleRules() {
		for _, resource := range rule.Resources {
			if excess := forbiddenByRule(rule, resource); len(excess) > 0 {
				t.Errorf("runner role grants %v on %s", excess, resource)
			}
		}
	}

	// And the check must fail for a role that does grant the write, or it proves nothing.
	bad := rbacv1RuleForTest()
	if excess := forbiddenByRule(bad, "network-attachments"); len(excess) == 0 {
		t.Error("forbiddenByRule() found nothing in a rule that grants create on network-attachments")
	}
}

// rbacv1RuleForTest is a deliberately over-privileged rule for the negative case above.
func rbacv1RuleForTest() rbacv1.PolicyRule {
	return rbacv1.PolicyRule{
		APIGroups: []string{"k8s.cni.cncf.io"},
		Resources: []string{"network-attachments"},
		Verbs:     []string{"create", "update"},
	}
}

// TestParseContainerPolicy pins the reader for the trust policy the node enforces.
func TestParseContainerPolicy(t *testing.T) {
	t.Parallel()

	insecure := `{"default":[{"type":"insecureAcceptAnything"}],` +
		`"transports":{"docker-daemon":{"":[{"type":"insecureAcceptAnything"}]}}}`
	if policy, err := parseContainerPolicy(insecure); err != nil || policy != "insecureAcceptAnything" {
		t.Errorf("parseContainerPolicy(insecure) = %q, %v", policy, err)
	}

	signed := `{"default":[{"type":"reject"},{"keyType":"signedBy",` +
		`"keyPath":"/etc/pki/rpm-gpg/RPM-GPG-KEY-redhat-release"}]}`
	if policy, err := parseContainerPolicy(signed); err != nil || policy != "reject" {
		t.Errorf("parseContainerPolicy(signed) = %q, %v", policy, err)
	}
}

// TestPlatformBaselineMatchesCatalog is the offline coverage guard for the lifecycle family.
func TestPlatformBaselineMatchesCatalog(t *testing.T) {
	t.Parallel()

	baseline, err := LoadBaselineForCase(CaseKeyPlatformFamily)
	if err != nil {
		t.Fatalf("LoadBaselineForCase(%q) error = %v", CaseKeyPlatformFamily, err)
	}

	catalog := PlatformCatalog()
	indexed := baseline.RowsByID()

	if len(catalog) != len(baseline.Rows) {
		t.Errorf("platform catalog has %d rows, baseline has %d", len(catalog), len(baseline.Rows))
	}

	for _, spec := range catalog {
		row, found := indexed[spec.ID]
		if !found {
			t.Errorf("platform baseline is missing row %s", spec.ID)

			continue
		}

		if row.Verdict != spec.ExpectedVerdict {
			t.Errorf("row %s baseline verdict %s disagrees with catalog %s", spec.ID, row.Verdict, spec.ExpectedVerdict)
		}
	}
}

// TestBuildPlatformRowsCoversCatalog proves every lifecycle catalog row has probes.
func TestBuildPlatformRowsCoversCatalog(t *testing.T) {
	t.Parallel()

	profile := sampleProfile()

	rows, err := BuildPlatformRows(&Env{Profile: profile})
	if err != nil {
		t.Fatalf("BuildPlatformRows() error = %v", err)
	}

	if len(rows) != len(PlatformCatalog()) {
		t.Fatalf("built %d rows, catalog has %d", len(rows), len(PlatformCatalog()))
	}

	for _, row := range rows {
		if len(row.Probes) == 0 {
			t.Errorf("row %s built no probes", row.Spec.ID)
		}
	}
}

// TestKernelArgumentNormalisation pins the comparison that decides whether a declared kernel argument is
// live: the rendered config quotes values and /proc/cmdline does not, and a raw compare would report a
// healthy node as broken.
func TestKernelArgumentNormalisation(t *testing.T) {
	t.Parallel()

	live := normalizeKernelArguments("BOOT_IMAGE=/vmlinuz-6.12.0 rw cgroup_no_v1=all systemd.unified_cgroup_hierarchy=1")

	for _, declared := range []string{`cgroup_no_v1="all"`, "systemd.unified_cgroup_hierarchy=1"} {
		if !containsString(live, normalizeKernelArgument(declared)) {
			t.Errorf("declared argument %q was not matched against the live command line", declared)
		}
	}

	if containsString(live, normalizeKernelArgument("hugepagesz=1G")) {
		t.Error("an argument that is not live was reported as live")
	}
}

// TestIOMMUDetection covers the values a data node may legitimately use.
func TestIOMMUDetection(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"rw intel_iommu=on iommu=pt": "intel_iommu=on",
		"rw amd_iommu=on":            "amd_iommu=on",
		"rw quiet":                   "not enabled",
	}

	for cmdline, want := range cases {
		if got := iommuMode(cmdline); got != want {
			t.Errorf("iommuMode(%q) = %q, want %q", cmdline, got, want)
		}
	}
}

// TestIRDMALoadedDetection keeps "not loaded" from being read as "blacklisted".
func TestIRDMALoadedDetection(t *testing.T) {
	t.Parallel()

	modules := "mlx5_core 1234 5 - Live 0x0000\nirdma 5678 0 - Live 0x0000\n"
	if !moduleLoaded(modules, "irdma") {
		t.Error("moduleLoaded() did not see irdma")
	}

	if moduleLoaded("mlx5_core 1234 5 - Live 0x0000\n", "irdma") {
		t.Error("moduleLoaded() saw irdma in a list without it")
	}
}

// TestImageNamesKernel covers the driver-container build comparison.
func TestImageNamesKernel(t *testing.T) {
	t.Parallel()

	kernel := "6.12.0-211.73.1.el10_2.x86_64"

	matching := []string{"nvcr.io/nvidia/doca/doca-driver:26.07-6.12.0-211.73.1.el10_2"}
	if !imageNamesKernel(matching, kernel) {
		t.Error("a driver image naming the kernel was not matched")
	}

	other := []string{"nvcr.io/nvidia/doca/doca-driver:26.07-5.14.0-427.el9"}
	if imageNamesKernel(other, kernel) {
		t.Error("a driver image built for another kernel was matched")
	}
}

// TestProvenanceBaselineMatchesCatalog is the offline coverage guard for the provenance case.
func TestProvenanceBaselineMatchesCatalog(t *testing.T) {
	t.Parallel()

	baseline, err := LoadBaselineForCase(CaseKeyProvenanceFamily)
	if err != nil {
		t.Fatalf("LoadBaselineForCase(%q) error = %v", CaseKeyProvenanceFamily, err)
	}

	catalog := ProvenanceCatalog()
	indexed := baseline.RowsByID()

	if len(catalog) != len(baseline.Rows) {
		t.Errorf("provenance catalog has %d rows, baseline has %d", len(catalog), len(baseline.Rows))
	}

	for _, spec := range catalog {
		row, found := indexed[spec.ID]
		if !found {
			t.Errorf("provenance baseline is missing row %s", spec.ID)

			continue
		}

		if row.Verdict != spec.ExpectedVerdict {
			t.Errorf("row %s baseline verdict %s disagrees with catalog %s", spec.ID, row.Verdict, spec.ExpectedVerdict)
		}
	}
}

// TestBuildProvenanceRowsCoversCatalog proves every provenance row has probes.
func TestBuildProvenanceRowsCoversCatalog(t *testing.T) {
	t.Parallel()

	profile := sampleProfile()

	rows, err := BuildProvenanceRows(&Env{Profile: profile})
	if err != nil {
		t.Fatalf("BuildProvenanceRows() error = %v", err)
	}

	if len(rows) != len(ProvenanceCatalog()) {
		t.Fatalf("built %d rows, catalog has %d", len(rows), len(ProvenanceCatalog()))
	}

	for _, row := range rows {
		if len(row.Probes) == 0 {
			t.Errorf("row %s built no probes", row.Spec.ID)
		}
	}
}

// TestCommittedProvenanceRecordIsAContract keeps the committed record to the contract, and keeps lab
// identity out of a public repository: node names, firmware and image digests belong to a run artifact.
func TestCommittedProvenanceRecordIsAContract(t *testing.T) {
	t.Parallel()

	record, err := loadProvenanceRecord("")
	if err != nil {
		t.Fatalf("loadProvenanceRecord() error = %v", err)
	}

	if record.Profile.Name == "" || record.Profile.Revision == "" {
		t.Error("the committed record does not name the profile it belongs to")
	}

	if record.Cluster.OCPVersion == "" || record.Operators.SriovVersion == "" {
		t.Error("the committed record does not name the platform build and operator set")
	}

	if len(record.Schemas) == 0 {
		t.Error("the committed record carries no CRD schema fingerprints")
	}

	if record.Node.Name != "" || record.Node.Kernel != "" || len(record.Node.Firmware) != 0 {
		t.Error("the committed record carries node identity: that is a per-run observation, and a lab hostname " +
			"does not belong in this repository")
	}

	if len(record.Images) != 0 {
		t.Error("the committed record carries image digests: those are per-run observations")
	}
}

// TestDriftDetection covers the failure direction: a moved platform, operator or schema must be named.
func TestDriftDetection(t *testing.T) {
	t.Parallel()

	committed, err := loadProvenanceRecord("")
	if err != nil {
		t.Fatalf("loadProvenanceRecord() error = %v", err)
	}

	if drift := committed.CompareDrift(committed); len(drift) != 0 {
		t.Fatalf("a record drifted from itself: %v", drift)
	}

	// Deep-copy the fingerprint map: a shallow copy shares it, and mutating one record would
	// silently mutate the other this test compares against.
	moved := committed
	moved.Schemas = make(map[string]string, len(committed.Schemas))

	for name, hash := range committed.Schemas {
		moved.Schemas[name] = hash
	}

	moved.Cluster.OCPVersion = "5.1.0"
	moved.Operators.SriovVersion = "5.1.0-202701010101"

	for name := range moved.Schemas {
		moved.Schemas[name] = "0"

		break
	}

	drift := moved.CompareDrift(committed)
	if len(drift) != 3 {
		t.Fatalf("drift = %d findings, want 3 (platform build, operator version, one schema): %v", len(drift), drift)
	}

	fields := map[string]bool{}
	for _, finding := range drift {
		fields[finding.Field] = true
	}

	for _, want := range []string{"cluster.ocpVersion", "operators.sriovVersion"} {
		if !fields[want] {
			t.Errorf("drift did not name %s: %v", want, drift)
		}
	}
}

// TestFingerprintIsDeterministic pins the schema hash: the same schema must hash the same on every run,
// including across map iteration order.
func TestFingerprintIsDeterministic(t *testing.T) {
	t.Parallel()

	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"spec": map[string]any{
				"type":       "object",
				"properties": map[string]any{"rdmaMode": map[string]any{"type": "string"}},
			},
			"status": map[string]any{"type": "object"},
		},
	}

	first := fingerprint(schema)
	for attempt := 0; attempt < 5; attempt++ {
		if got := fingerprint(schema); got != first {
			t.Fatalf("fingerprint changed between calls: %s then %s", first, got)
		}
	}

	changed := map[string]any{"type": "object", "properties": map[string]any{"spec": map[string]any{"type": "object"}}}
	if fingerprint(changed) == first {
		t.Error("a different schema produced the same fingerprint")
	}
}

// TestSupportabilityBaselineMatchesCatalog is the offline coverage guard for the supportability case.
func TestSupportabilityBaselineMatchesCatalog(t *testing.T) {
	t.Parallel()

	baseline, err := LoadBaselineForCase(CaseKeySupportabilityFamily)
	if err != nil {
		t.Fatalf("LoadBaselineForCase(%q) error = %v", CaseKeySupportabilityFamily, err)
	}

	catalog := SupportabilityCatalog()
	indexed := baseline.RowsByID()

	if len(catalog) != len(baseline.Rows) {
		t.Errorf("supportability catalog has %d rows, baseline has %d", len(catalog), len(baseline.Rows))
	}

	for _, spec := range catalog {
		row, found := indexed[spec.ID]
		if !found {
			t.Errorf("supportability baseline is missing row %s", spec.ID)

			continue
		}

		if row.Verdict != spec.ExpectedVerdict {
			t.Errorf("row %s baseline verdict %s disagrees with catalog %s", spec.ID, row.Verdict, spec.ExpectedVerdict)
		}
	}
}

// TestBuildSupportabilityRowsCoversCatalog proves every supportability row has probes.
func TestBuildSupportabilityRowsCoversCatalog(t *testing.T) {
	t.Parallel()

	profile := sampleProfile()

	rows, err := BuildSupportabilityRows(&Env{Profile: profile})
	if err != nil {
		t.Fatalf("BuildSupportabilityRows() error = %v", err)
	}

	if len(rows) != len(SupportabilityCatalog()) {
		t.Fatalf("built %d rows, catalog has %d", len(rows), len(SupportabilityCatalog()))
	}

	for _, row := range rows {
		if len(row.Probes) == 0 {
			t.Errorf("row %s built no probes", row.Spec.ID)
		}
	}
}

// TestSilentNoopTracking covers both directions: the catalog's silent rows are tracked, and a silent row
// without a tracker is reported rather than ignored.
func TestSilentNoopTracking(t *testing.T) {
	t.Parallel()

	catalog := FieldMatrixCatalog()

	if len(silentRows(catalog)) == 0 {
		t.Fatal("the field matrix records no silent no-op: this test would prove nothing")
	}

	if untracked := untrackedSilentRows(catalog); len(untracked) != 0 {
		t.Errorf("silent rows with no public tracker: %v", untracked)
	}

	untracked := []RowSpec{
		{ID: "X1", ExpectedVerdict: VerdictFailSilent},
		{ID: "X2", Expected: map[Layer]Status{LayerConsumer: StatusFailSilent}},
		{ID: "X3", ExpectedVerdict: VerdictFailSilent, FailSilentIssue: "OCPBUGS-1"},
	}

	if got := untrackedSilentRows(untracked); len(got) != 2 {
		t.Errorf("untrackedSilentRows() = %v, want X1 and X2", got)
	}
}

// TestDiagnosticsBaselineMatchesCatalog is the offline coverage guard for the diagnosis case.
func TestDiagnosticsBaselineMatchesCatalog(t *testing.T) {
	t.Parallel()

	baseline, err := LoadBaselineForCase(CaseKeyDiagnosticsFamily)
	if err != nil {
		t.Fatalf("LoadBaselineForCase(%q) error = %v", CaseKeyDiagnosticsFamily, err)
	}

	catalog := DiagnosticsCatalog()
	indexed := baseline.RowsByID()

	if len(catalog) != len(baseline.Rows) {
		t.Errorf("diagnostics catalog has %d rows, baseline has %d", len(catalog), len(baseline.Rows))
	}

	for _, spec := range catalog {
		row, found := indexed[spec.ID]
		if !found {
			t.Errorf("diagnostics baseline is missing row %s", spec.ID)

			continue
		}

		if row.Verdict != spec.ExpectedVerdict {
			t.Errorf("row %s baseline verdict %s disagrees with catalog %s", spec.ID, row.Verdict, spec.ExpectedVerdict)
		}
	}
}

// TestDiagnosticsRowsCheckTheBundle runs the completeness rows against a synthetic bundle: no cluster, no
// collection, which is the point - a stored bundle is re-checkable months later.
func TestDiagnosticsRowsCheckTheBundle(t *testing.T) {
	t.Parallel()

	bundle, err := NewBundle(t.TempDir(), "unit-test", "rev-1", "worker-0")
	if err != nil {
		t.Fatalf("NewBundle() error = %v", err)
	}

	// An empty bundle must fail the index and the section rows, not pass them.
	emptyEnv := &Env{Profile: sampleProfile(), Bundle: bundle}

	rows, err := BuildDiagnosticsRows(emptyEnv)
	if err != nil {
		t.Fatalf("BuildDiagnosticsRows() error = %v", err)
	}

	for _, row := range rows {
		result := row.Run(context.Background(), emptyEnv)

		if row.Spec.ID == "C40.1" || row.Spec.ID == "C40.2" || row.Spec.ID == "C40.3" || row.Spec.ID == "C40.4" ||
			row.Spec.ID == "C40.5" {
			if result.Verdict == VerdictPass {
				t.Errorf("row %s passed an empty bundle: nothing proves completeness", row.Spec.ID)
			}
		}
	}

	// Now fill every requirement and the same rows must pass.
	for _, requirement := range append(append(redHatRequirements(), nvidiaRequirements()...), hostRequirements()...) {
		writeErr := bundle.WriteText(requirement.Section, requirement.Name, "unit test", requirement.Question+"\n")
		if writeErr != nil {
			t.Fatalf("cannot write %s/%s: %v", requirement.Section, requirement.Name, writeErr)
		}
	}

	// The attribution drill for a rejected field needs the provenance record, which the collector writes
	// as its own section.
	provenanceErr := bundle.WriteJSON("provenance", "provenance.json", "provenance collection",
		map[string]string{"profile": "unit-test"})
	if provenanceErr != nil {
		t.Fatalf("cannot write the provenance artifact: %v", provenanceErr)
	}

	extraWrites := 0

	for extraWrites < minBundleEntries {
		writeErr := bundle.WriteText("host", fmt.Sprintf("filler-%d.txt", extraWrites), "unit test", "filler\n")
		if writeErr != nil {
			t.Fatalf("cannot write filler artifact: %v", writeErr)
		}

		extraWrites++
	}

	if finalizeErr := bundle.Finalize("5.0.1"); finalizeErr != nil {
		t.Fatalf("Finalize() error = %v", finalizeErr)
	}

	populated := &Env{Profile: sampleProfile(), Bundle: bundle}

	rows, err = BuildDiagnosticsRows(populated)
	if err != nil {
		t.Fatalf("BuildDiagnosticsRows() error = %v", err)
	}

	for _, row := range rows {
		result := row.Run(context.Background(), populated)
		if result.Verdict != VerdictPass {
			t.Errorf("row %s reported %s on a complete bundle: %+v", row.Spec.ID, result.Verdict, result.Layers)
		}
	}
}

// TestBundleRefusesCredentialMaterial is the safety check's failure direction: a bundle carrying a
// credential must be refused, and the words that catch it are checked here deliberately.
func TestBundleRefusesCredentialMaterial(t *testing.T) {
	t.Parallel()

	bundle, err := NewBundle(t.TempDir(), "unit-test", "rev-1", "worker-0")
	if err != nil {
		t.Fatalf("NewBundle() error = %v", err)
	}

	if offenders, scanErr := bundle.ScanForCredentials(); scanErr != nil || len(offenders) != 0 {
		t.Fatalf("a fresh bundle reported offenders: %v %v", offenders, scanErr)
	}

	// A kubeconfig-shaped document must be caught by the word scan.
	err = bundle.WriteText("host", "leak.txt", "unit test", "client-key-data: LS0tLS1CRUdJTi...")
	if err != nil {
		t.Fatalf("cannot write the test artifact: %v", err)
	}

	if offenders, _ := bundle.ScanForCredentials(); len(offenders) == 0 {
		t.Error("ScanForCredentials() did not catch a kubeconfig-shaped artifact")
	}

	// And a value-shaped token must be caught by the value scan.
	err = bundle.WriteText("host", "token.txt", "unit test", `{"token": "abcdefghijklmnopqrstuvwxyz012345"}`)
	if err != nil {
		t.Fatalf("cannot write the test artifact: %v", err)
	}

	if offenders, _ := bundle.ScanForCredentialValues(); len(offenders) == 0 {
		t.Error("ScanForCredentialValues() did not catch a token-shaped artifact")
	}
}

// TestEmptyArtifactRecordsWhy keeps "the command returned nothing" distinguishable from "never collected".
func TestEmptyArtifactRecordsWhy(t *testing.T) {
	t.Parallel()

	bundle, err := NewBundle(t.TempDir(), "unit-test", "rev-1", "worker-0")
	if err != nil {
		t.Fatalf("NewBundle() error = %v", err)
	}

	err = bundle.WriteText("host", "no-device.txt", "ls /sys/class/infiniband", "")
	if err != nil {
		t.Fatalf("WriteText() error = %v", err)
	}

	if !bundle.Has("host", "no-device.txt") {
		t.Fatal("an artifact whose source returned nothing was recorded as missing")
	}

	contents, err := bundle.Read("host", "no-device.txt")
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}

	if !strings.Contains(contents, "no output") {
		t.Errorf("artifact contents %q do not say why it is empty", contents)
	}
}

// TestBaselineResolutionOrder pins the priority: override wins, then the profile directory,
// then the embedded default, and the origin is reported so a verdict is attributable.
func TestBaselineResolutionOrder(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	profilePath := filepath.Join(dir, "profiles", "lab-x", "profile.yaml")
	baselineDir := filepath.Join(dir, "profiles", "lab-x", "baselines")

	if err := os.MkdirAll(baselineDir, 0o750); err != nil {
		t.Fatalf("cannot create the profile baseline dir: %v", err)
	}

	// A profile-scoped baseline with a recognizable row.
	profileBaseline := []byte(`{
	  "case": "TC-RH-010",
	  "recorded": "unit-test",
	  "rows": [
	    {"id": "R1", "field": "profile-scoped", "verdict": "Pass"}
	  ]
	}`)
	if err := os.WriteFile(filepath.Join(baselineDir, "tc-rh-010.json"), profileBaseline, 0o600); err != nil {
		t.Fatalf("cannot write the profile baseline: %v", err)
	}

	// With no override: the profile directory wins.
	src, err := LoadBaselineWithOrigin(CaseKeyFieldMatrix, "", profilePath)
	if err != nil {
		t.Fatalf("LoadBaselineWithOrigin(profile) error = %v", err)
	}

	if src.Origin != BaselineOriginProfile {
		t.Errorf("origin = %s, want profile", src.Origin)
	}

	if len(src.Baseline.Rows) != 1 || src.Baseline.Rows[0].Field != "profile-scoped" {
		t.Errorf("profile baseline not loaded: %+v", src.Baseline.Rows)
	}

	// An override wins over the profile directory.
	override := filepath.Join(dir, "override.json")
	overrideJSON := `{"case":"TC-RH-010","rows":[{"id":"R9","field":"override","verdict":"Pass"}]}`

	if err := os.WriteFile(override, []byte(overrideJSON), 0o600); err != nil {
		t.Fatalf("cannot write the override: %v", err)
	}

	src, err = LoadBaselineWithOrigin(CaseKeyFieldMatrix, override, profilePath)
	if err != nil {
		t.Fatalf("LoadBaselineWithOrigin(override) error = %v", err)
	}

	if src.Origin != BaselineOriginOverride ||
		len(src.Baseline.Rows) != 1 || src.Baseline.Rows[0].ID != "R9" {
		t.Errorf("override not honoured: %+v", src)
	}

	// A profile directory with no baselines falls back to the embedded default.
	emptyProfile := filepath.Join(dir, "profiles", "lab-empty", "profile.yaml")
	if err := os.MkdirAll(filepath.Dir(emptyProfile), 0o750); err != nil {
		t.Fatalf("cannot create the empty profile dir: %v", err)
	}

	src, err = LoadBaselineWithOrigin(CaseKeyFieldMatrix, "", emptyProfile)
	if err != nil {
		t.Fatalf("LoadBaselineWithOrigin(empty) error = %v", err)
	}

	if src.Origin != BaselineOriginEmbedded {
		t.Errorf("origin = %s, want embedded", src.Origin)
	}

	if len(src.Baseline.Rows) != len(FieldMatrixCatalog()) {
		t.Errorf("embedded baseline not loaded: got %d rows", len(src.Baseline.Rows))
	}

	// A missing override path is an error, not a silent fallback.
	if _, err := LoadBaselineWithOrigin(CaseKeyFieldMatrix, filepath.Join(dir, "nope.json"), profilePath); err == nil {
		t.Error("a missing override path silently fell back; it must fail")
	}
}

// TestParsePodRoutes pins the C21.5 classifier: pool-distributed, workaround and absent.
func TestParsePodRoutes(t *testing.T) {
	t.Parallel()

	routes := parsePodRoutes(`default via 10.130.0.1 dev eth0
192.168.14.0/27 dev net1 proto kernel scope link src 192.168.14.12
192.168.14.0/26 via 192.168.14.30 dev net1
192.168.14.0/24 via 192.168.14.30 dev net1
10.128.0.0/14 via 10.130.0.1 dev eth0`)

	if len(routes) != 5 {
		t.Fatalf("parsed %d routes, want 5", len(routes))
	}

	// The cross-node /26 is via a pool gateway -> the fix working.
	cross := crossNodeRoutes(routes)
	if len(cross) != 2 {
		t.Fatalf("crossNodeRoutes = %d, want the /26 and the /24", len(cross))
	}

	if !routeViaGateway(cross[0], []string{"192.168.14.30"}) {
		t.Errorf("the /26 route should be via the pool gateway, got %+v", cross[0])
	}

	// The workaround shape: same prefix on-link, no gateway.
	workaround := parsePodRoutes(`192.168.14.0/27 dev net1 proto kernel scope link src 192.168.14.12
192.168.14.0/26 dev net1 onlink`)
	crossW := crossNodeRoutes(workaround)

	if len(crossW) != 1 || routeViaGateway(crossW[0], []string{"192.168.14.30"}) {
		t.Errorf("on-link /26 should be classified as not-via-gateway, got %+v", crossW)
	}

	// The original gap: only the own-block route exists.
	gap := parsePodRoutes(`192.168.14.0/27 dev net1 proto kernel scope link src 192.168.14.12`)
	if len(crossNodeRoutes(gap)) != 0 {
		t.Error("an own-block-only table should have no cross-node routes")
	}
}

// TestProvenanceContractResolutionOrder pins the provenance contract's priority:
// profile-scoped wins over the embedded default, absent falls through cleanly.
func TestProvenanceContractResolutionOrder(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	profilePath := filepath.Join(dir, "profiles", "lab-x", "profile.yaml")

	if err := os.MkdirAll(filepath.Join(dir, "profiles", "lab-x", "baselines"), 0o750); err != nil {
		t.Fatalf("cannot create the profile baseline dir: %v", err)
	}

	// Profile-scoped record wins.
	scoped := []byte(`{"schemaVersion":1,"recorded":"unit","profile":{"name":"lab-x","revision":"r1"}}`)
	scopedPath := filepath.Join(dir, "profiles", "lab-x", "baselines", "tc-rh-041-provenance.json")

	if err := os.WriteFile(scopedPath, scoped, 0o600); err != nil {
		t.Fatalf("cannot write the scoped record: %v", err)
	}

	record, err := loadProvenanceRecord(profilePath)
	if err != nil {
		t.Fatalf("loadProvenanceRecord(scoped) error = %v", err)
	}

	if record.Profile.Name != "lab-x" {
		t.Errorf("profile-scoped record not loaded: %+v", record.Profile)
	}

	// An empty profile path falls back to the embedded default.
	fallback, err := loadProvenanceRecord("")
	if err != nil {
		t.Fatalf("loadProvenanceRecord(embedded) error = %v", err)
	}

	if fallback.Profile.Name == "lab-x" {
		t.Error("the embedded fallback was not used for an empty profile path")
	}
}
