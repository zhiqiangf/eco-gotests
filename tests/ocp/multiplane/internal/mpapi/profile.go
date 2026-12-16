package mpapi

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v2"
)

// PF is one physical function of a data-carrying NIC in the profile.
type PF struct {
	Name string `yaml:"name"`
	BDF  string `yaml:"bdf"`
}

// Node is one cluster node in the profile.
type Node struct {
	Name string `yaml:"name"`
	Role string `yaml:"role"`
	MCP  string `yaml:"mcp"`
	PFs  []PF   `yaml:"pfs"`
	// RailNames are the interface names the profile expects udev to present after a cold boot.
	RailNames []string `yaml:"railNames"`
}

// Plane is one multiplane plane in the profile.
type Plane struct {
	Name         string `yaml:"name"`
	Bridge       string `yaml:"bridge"`
	NAD          string `yaml:"nad"`
	ResourceName string `yaml:"resourceName"`
}

// Objects names the cluster objects the profile owns. Probes never invent these names.
type Objects struct {
	PoolConfigs         []string `yaml:"poolConfigs"`
	NodePolicies        []string `yaml:"nodePolicies"`
	RailPoolConfigs     []string `yaml:"railPoolConfigs"`
	NicClusterPolicy    string   `yaml:"nicClusterPolicy"`
	InterfaceNamePolicy string   `yaml:"interfaceNamePolicy"`
	ProfileConfigMap    string   `yaml:"profileConfigMap"`
}

// Profile is the frozen topology contract the suite verifies. It is input, never output: no probe
// writes it, and a probe that cannot find its input reports Blocked rather than guessing.
type Profile struct {
	SchemaVersion int     `yaml:"schemaVersion"`
	Profile       string  `yaml:"profile"`
	Revision      string  `yaml:"topologyContractRevision"`
	Nodes         []Node  `yaml:"nodes"`
	Planes        []Plane `yaml:"planes"`
	Objects       Objects `yaml:"objects"`
	// RdmaMode is the rdmaMode the profile declares: shared or exclusive.
	RdmaMode string `yaml:"rdmaMode"`
	// SriovNamespace is where the Red Hat SR-IOV operator's objects live.
	SriovNamespace string `yaml:"sriovNamespace"`
	// NNONamespace is where the NVIDIA network operator's objects live.
	NNONamespace string `yaml:"nnoNamespace"`
}

// LoadProfile reads the profile file the suite was pointed at.
func LoadProfile(path string) (*Profile, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read topology profile %q: %w", path, err)
	}

	var profile Profile

	err = yaml.Unmarshal(contents, &profile)
	if err != nil {
		return nil, fmt.Errorf("cannot parse topology profile %q: %w", path, err)
	}

	return &profile, profile.validate()
}

func (profile *Profile) validate() error {
	if profile.SchemaVersion != 1 {
		return fmt.Errorf("unsupported profile schemaVersion %d, want 1", profile.SchemaVersion)
	}

	if len(profile.Nodes) == 0 {
		return fmt.Errorf("profile %q lists no nodes", profile.Profile)
	}

	return nil
}

// DataNode returns the node host probes run on: the configured override, else the first worker.
func (profile *Profile) DataNode(override string) (Node, error) {
	if override != "" {
		for _, node := range profile.Nodes {
			if node.Name == override {
				return node, nil
			}
		}

		return Node{}, fmt.Errorf("configured node %q is not in profile %q", override, profile.Profile)
	}

	for _, node := range profile.Nodes {
		if node.Role == "worker" {
			return node, nil
		}
	}

	return Node{}, fmt.Errorf("profile %q has no node with role worker", profile.Profile)
}

// PlaneBridge returns the bridge name for the named plane, if the profile declares one.
func (profile *Profile) PlaneBridge(name string) (string, error) {
	for _, plane := range profile.Planes {
		if plane.Name == name {
			if plane.Bridge == "" {
				return "", fmt.Errorf("plane %q declares no bridge", name)
			}

			return plane.Bridge, nil
		}
	}

	return "", fmt.Errorf("profile %q declares no plane %q", profile.Profile, name)
}

// FirstPF returns the first physical function of the named node, if it declares one.
func (profile *Profile) FirstPF(nodeName string) (PF, error) {
	for _, node := range profile.Nodes {
		if node.Name != nodeName {
			continue
		}

		if len(node.PFs) == 0 {
			return PF{}, fmt.Errorf("node %q declares no pfs", nodeName)
		}

		return node.PFs[0], nil
	}

	return PF{}, fmt.Errorf("profile %q declares no node %q", profile.Profile, nodeName)
}
