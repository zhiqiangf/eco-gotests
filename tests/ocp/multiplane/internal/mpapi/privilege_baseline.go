package mpapi

import (
	"embed"
	"encoding/json"
	"fmt"
	"strings"
)

// privilegeBaselineFS embeds the written-down privilege minimum, so the enforcement test needs no
// cluster to know what "no growth" means.
//
//go:embed baselines/tc-rh-030-privileges.json
var privilegeBaselineFS embed.FS

// WorkloadPrivilege is the maximum privilege one workload family may hold. It is a ceiling: a pod may
// hold less, and any value above it is a finding.
type WorkloadPrivilege struct {
	// Family names the workload in reports, e.g. "nv-ipam-node".
	Family string `json:"family"`
	// Namespace and NamePrefix select the pods that belong to the family.
	Namespace  string `json:"namespace"`
	NamePrefix string `json:"namePrefix"`
	// SCCs are the security context constraints this family may be admitted under.
	SCCs []string `json:"sccs"`
	// Privileged is true only where the workload genuinely needs it.
	Privileged bool `json:"privileged"`
	// HostNamespaces are the host namespaces the family may share: network, pid, ipc.
	HostNamespaces []string `json:"hostNamespaces"`
	// Capabilities is the ceiling on added Linux capabilities.
	Capabilities []string `json:"capabilities"`
	// HostPathMounts is the ceiling on host paths the family may mount.
	HostPathMounts []string `json:"hostPathMounts"`
}

// PrivilegeBaseline is the written-down minimum privilege set for the NVIDIA stack.
type PrivilegeBaseline struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Recorded      string              `json:"recorded"`
	Note          string              `json:"note"`
	Families      []WorkloadPrivilege `json:"families"`
}

// LoadPrivilegeBaseline reads the embedded privilege minimum.
func LoadPrivilegeBaseline() (*PrivilegeBaseline, error) {
	data, err := privilegeBaselineFS.ReadFile("baselines/tc-rh-030-privileges.json")
	if err != nil {
		return nil, fmt.Errorf("cannot read the embedded privilege baseline: %w", err)
	}

	var baseline PrivilegeBaseline

	err = json.Unmarshal(data, &baseline)
	if err != nil {
		return nil, fmt.Errorf("cannot parse the privilege baseline: %w", err)
	}

	if baseline.SchemaVersion != 1 {
		return nil, fmt.Errorf("unsupported privilege baseline schemaVersion %d, want 1", baseline.SchemaVersion)
	}

	if len(baseline.Families) == 0 {
		return nil, fmt.Errorf("privilege baseline lists no workload families")
	}

	return &baseline, nil
}

// Family returns the ceiling for a workload family.
func (baseline *PrivilegeBaseline) Family(name string) (WorkloadPrivilege, bool) {
	for _, family := range baseline.Families {
		if family.Family == name {
			return family, true
		}
	}

	return WorkloadPrivilege{}, false
}

// observedPrivilege is what one running workload actually holds.
type observedPrivilege struct {
	// Family is the ceiling this workload was matched against.
	Family string
	// Pod names the pod the values were read from.
	Pod string
	// SCC is the constraint the pod was admitted under.
	SCC string
	// Privileged reports whether any container is privileged.
	Privileged bool
	// HostNamespaces are the host namespaces the pod shares.
	HostNamespaces []string
	// Capabilities are every capability added by any container.
	Capabilities []string
	// HostPathMounts are the host paths the pod mounts.
	HostPathMounts []string
}

// growth returns the ways the observed privilege exceeds the ceiling.
func (observed observedPrivilege) growth(ceiling WorkloadPrivilege) []string {
	findings := []string{}

	if observed.Privileged && !ceiling.Privileged {
		findings = append(findings, "privileged=true")
	}

	for _, namespace := range observed.HostNamespaces {
		if !containsString(ceiling.HostNamespaces, namespace) {
			findings = append(findings, "host"+namespace+"=true")
		}
	}

	for _, capability := range observed.Capabilities {
		if !containsString(ceiling.Capabilities, capability) {
			findings = append(findings, "capability added: "+capability)
		}
	}

	for _, path := range observed.HostPathMounts {
		if !containsString(ceiling.HostPathMounts, path) && !matchesAnyPrefix(ceiling.HostPathMounts, path) {
			findings = append(findings, "hostPath mounted: "+path)
		}
	}

	if observed.SCC != "" && len(ceiling.SCCs) > 0 && !containsString(ceiling.SCCs, observed.SCC) {
		findings = append(findings, "admitted under SCC "+observed.SCC)
	}

	return findings
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

// matchesAnyPrefix reports whether path is inside one of the allowed prefixes.
func matchesAnyPrefix(prefixes []string, path string) bool {
	for _, prefix := range prefixes {
		if prefix != "" && strings.HasPrefix(path, strings.TrimSuffix(prefix, "*")) {
			return true
		}
	}

	return false
}
