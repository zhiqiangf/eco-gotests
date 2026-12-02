// Package multiplaneenv loads and validates the multiplane profile: the
// non-secret contract that names the workers, planes, networks and resources the
// suite is allowed to verify.
//
// The suite never creates, patches or deletes anything named by the profile. A
// mismatch is reported as a blocker with an owner, not repaired.
package multiplaneenv

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// SchemaVersion is the only profile schema this suite understands.
const SchemaVersion = 1

// Requirement names a capability a case can declare it needs. The vocabulary
// matches the runner's case registry so a case reads the same in both homes.
const (
	RequirePhysicalPlanes = "physicalPlanes"
	RequireSpectrumX      = "spectrumX"
	RequireGPU            = "gpu"
	RequireXPlane         = "xplane"
	RequireNvIPAM         = "nvipam"
)

// IPAM modes accepted in a plane definition.
var validIPAMModes = map[string]struct{}{
	"static":        {},
	"whereabouts":   {},
	"host-local":    {},
	"nvipam-static": {},
	"nvipam-pool":   {},
}

// Capabilities describes what the environment under test can support. Cases are
// gated on these flags instead of being blocked by their location in a repository.
type Capabilities struct {
	Fabric         string `yaml:"fabric"`
	GPU            bool   `yaml:"gpu"`
	OvsDoca        bool   `yaml:"ovsDoca"`
	Dopx           bool   `yaml:"dopx"`
	XPlane         bool   `yaml:"xplane"`
	NvIPAM         bool   `yaml:"nvipam"`
	IPv6Underlay   bool   `yaml:"ipv6Underlay"`
	PhysicalPlanes int    `yaml:"physicalPlanes"`
}

// Node is a worker the suite may place workloads on.
type Node struct {
	Name string `yaml:"name"`
	Role string `yaml:"role"`
}

// IPAM describes how addresses on a plane are allocated. The suite reads this to
// know whether an address is expected to be deterministic per node.
type IPAM struct {
	Mode    string `yaml:"mode"`
	PoolRef string `yaml:"poolRef"`
}

// Plane is one physical or logical plane exposed as a secondary network.
type Plane struct {
	Name       string `yaml:"name"`
	VLAN       int    `yaml:"vlan"`
	Subnet     string `yaml:"subnet"`
	MTU        int    `yaml:"mtu"`
	NAD        string `yaml:"nad"`
	NADNs      string `yaml:"nadNamespace"`
	Resource   string `yaml:"resourceName"`
	IPAM       IPAM   `yaml:"ipam"`
	LinkRate   int    `yaml:"expectedLinkRateGbps"`
	TrafficCls int    `yaml:"trafficClass"`
}

// Profile is the parsed multiplane contract.
type Profile struct {
	SchemaVersion            int          `yaml:"schemaVersion"`
	Profile                  string       `yaml:"profile"`
	TopologyContractRevision string       `yaml:"topologyContractRevision"`
	Capabilities             Capabilities `yaml:"capabilities"`
	Nodes                    []Node       `yaml:"nodes"`
	Planes                   []Plane      `yaml:"planes"`
}

// Load reads and validates a profile file. Unknown YAML fields are rejected so a
// typo in a lab profile fails before a run instead of being silently ignored.
func Load(path string) (*Profile, error) {
	if path == "" {
		return nil, fmt.Errorf("no profile path given")
	}

	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("failed to read profile %q: %w", path, err)
	}

	profile := &Profile{}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)

	if err = decoder.Decode(profile); err != nil {
		return nil, fmt.Errorf("failed to parse profile %q: %w", path, err)
	}

	if err = profile.Validate(); err != nil {
		return nil, fmt.Errorf("invalid profile %q: %w", path, err)
	}

	return profile, nil
}

// Validate checks the fields the suite depends on. It does not contact a cluster.
func (profile *Profile) Validate() error {
	if profile.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported schemaVersion %d, want %d", profile.SchemaVersion, SchemaVersion)
	}

	if profile.Profile == "" {
		return fmt.Errorf("profile name is empty")
	}

	if profile.TopologyContractRevision == "" {
		return fmt.Errorf("topologyContractRevision is empty; a verdict cannot be attributed without it")
	}

	if len(profile.Nodes) < 2 {
		return fmt.Errorf("need at least 2 worker nodes, got %d", len(profile.Nodes))
	}

	if len(profile.Planes) < 1 {
		return fmt.Errorf("need at least 1 plane, got %d", len(profile.Planes))
	}

	seenNodes := map[string]struct{}{}

	for _, node := range profile.Nodes {
		if node.Name == "" {
			return fmt.Errorf("node entry with empty name")
		}

		if _, ok := seenNodes[node.Name]; ok {
			return fmt.Errorf("duplicate node %q", node.Name)
		}

		seenNodes[node.Name] = struct{}{}
	}

	seenPlanes := map[string]struct{}{}

	for _, plane := range profile.Planes {
		if plane.Name == "" {
			return fmt.Errorf("plane entry with empty name")
		}

		if _, ok := seenPlanes[plane.Name]; ok {
			return fmt.Errorf("duplicate plane %q", plane.Name)
		}

		seenPlanes[plane.Name] = struct{}{}

		if plane.NAD == "" || plane.NADNs == "" {
			return fmt.Errorf("plane %q: nad and nadNamespace are required", plane.Name)
		}

		if plane.Resource == "" {
			return fmt.Errorf("plane %q: resourceName is required", plane.Name)
		}

		if plane.MTU <= 0 {
			return fmt.Errorf("plane %q: mtu must be positive", plane.Name)
		}

		if _, ok := validIPAMModes[plane.IPAM.Mode]; !ok {
			return fmt.Errorf("plane %q: unsupported ipam mode %q", plane.Name, plane.IPAM.Mode)
		}
	}

	return nil
}

// Supports reports whether the profile satisfies every requirement, and which one
// it fails first. Requirements use the same names as the case registry.
func (profile *Profile) Supports(requirements ...string) (bool, string) {
	for _, requirement := range requirements {
		switch requirement {
		case RequirePhysicalPlanes:
			if len(profile.Planes) < 2 && profile.Capabilities.PhysicalPlanes < 2 {
				return false, "profile declares fewer than two planes"
			}
		case RequireSpectrumX:
			if profile.Capabilities.Fabric != "spectrum-x" {
				return false, fmt.Sprintf("fabric is %q, not spectrum-x", profile.Capabilities.Fabric)
			}
		case RequireGPU:
			if !profile.Capabilities.GPU {
				return false, "capabilities.gpu is false"
			}
		case RequireXPlane:
			if !profile.Capabilities.XPlane {
				return false, "capabilities.xplane is false"
			}
		case RequireNvIPAM:
			if !profile.Capabilities.NvIPAM {
				return false, "capabilities.nvipam is false"
			}
		default:
			return false, fmt.Sprintf("unknown requirement %q", requirement)
		}
	}

	return true, ""
}

// PlaneNames returns plane names in profile order, for reporting.
func (profile *Profile) PlaneNames() []string {
	names := make([]string, 0, len(profile.Planes))
	for _, plane := range profile.Planes {
		names = append(names, plane.Name)
	}

	return names
}
