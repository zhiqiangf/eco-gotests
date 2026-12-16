package mpapi

import (
	"context"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Group version resources used by the field matrix. They are read dynamically: the suite must run
// against a build whose Go types it does not compile against.
var (
	// GVRPoolConfig is SriovNetworkPoolConfig.
	GVRPoolConfig = schema.GroupVersionResource{
		Group: "sriovnetwork.openshift.io", Version: "v1", Resource: "sriovnetworkpoolconfigs",
	}
	// GVRNodePolicy is SriovNetworkNodePolicy.
	GVRNodePolicy = schema.GroupVersionResource{
		Group: "sriovnetwork.openshift.io", Version: "v1", Resource: "sriovnetworknodepolicies",
	}
	// GVRNicClusterPolicy is NicClusterPolicy.
	GVRNicClusterPolicy = schema.GroupVersionResource{
		Group: "mellanox.com", Version: "v1alpha1", Resource: "nicclusterpolicies",
	}
	// GVRNicInterfaceNameTemplate is NicInterfaceNameTemplate, first shipped in 27.1.
	GVRNicInterfaceNameTemplate = schema.GroupVersionResource{
		Group: "mellanox.com", Version: "v1alpha1", Resource: "nicinterfacenametemplates",
	}
	// GVRSpectrumXRailPoolConfig is SpectrumXRailPoolConfig, first shipped in 27.1.
	GVRSpectrumXRailPoolConfig = schema.GroupVersionResource{
		Group: "mellanox.com", Version: "v1alpha1", Resource: "spectrumxrailpoolconfigs",
	}
	// GVRNAD is NetworkAttachmentDefinition.
	GVRNAD = schema.GroupVersionResource{
		Group: "k8s.cni.cncf.io", Version: "v1", Resource: "networkattachments",
	}
)

const (
	// sriovOperatorDeployment is the Red Hat SR-IOV operator deployment name.
	sriovOperatorDeployment = "sriov-network-operator"
	// nnoOperatorDeployment is the NVIDIA network operator deployment name.
	nnoOperatorDeployment = "network-operator"
)

// apiInputs is the profile-derived input every row builder needs. An empty field is a missing
// profile input, and the row that needs it reports Blocked naming the missing input.
type apiInputs struct {
	profile             *Profile
	node                Node
	poolConfigName      string
	nodePolicyName      string
	railPoolName        string
	nicClusterPolicy    string
	interfaceNamePolicy string
	nadNamespace        string
	nadName             string
	sriovNamespace      string
	nnoNamespace        string
}

// newAPIInputs derives the inputs from the profile without failing: a missing input must surface as
// a Blocked row that names it, not as a suite crash that hides the other nine rows.
func newAPIInputs(profile *Profile, nodeOverride string) apiInputs {
	inputs := apiInputs{
		profile:             profile,
		sriovNamespace:      profile.SriovNamespace,
		nnoNamespace:        profile.NNONamespace,
		nicClusterPolicy:    profile.Objects.NicClusterPolicy,
		interfaceNamePolicy: profile.Objects.InterfaceNamePolicy,
	}

	if inputs.sriovNamespace == "" {
		inputs.sriovNamespace = "openshift-sriov-network-operator"
	}

	if inputs.nnoNamespace == "" {
		inputs.nnoNamespace = "nvidia-network-operator"
	}

	inputs.poolConfigName = firstOrEmpty(profile.Objects.PoolConfigs)
	inputs.nodePolicyName = firstOrEmpty(profile.Objects.NodePolicies)
	inputs.railPoolName = firstOrEmpty(profile.Objects.RailPoolConfigs)

	inputs.nadNamespace, inputs.nadName = splitNamespaced(firstOrEmpty(planeNADs(profile)))

	if node, err := profile.DataNode(nodeOverride); err == nil {
		inputs.node = node
	}

	return inputs
}

// poolConfigRef returns the object reference, or an error naming the missing profile input.
func (inputs apiInputs) poolConfigRef() (ObjRef, error) {
	if inputs.poolConfigName == "" {
		return ObjRef{}, fmt.Errorf("profile %q lists no objects.poolConfigs entry", inputs.profile.Profile)
	}

	return ObjRef{GVR: GVRPoolConfig, Namespace: inputs.sriovNamespace, Name: inputs.poolConfigName}, nil
}

func (inputs apiInputs) nodePolicyRef() (ObjRef, error) {
	if inputs.nodePolicyName == "" {
		return ObjRef{}, fmt.Errorf("profile %q lists no objects.nodePolicies entry", inputs.profile.Profile)
	}

	return ObjRef{GVR: GVRNodePolicy, Namespace: inputs.sriovNamespace, Name: inputs.nodePolicyName}, nil
}

func (inputs apiInputs) railPoolRef() (ObjRef, error) {
	if inputs.railPoolName == "" {
		return ObjRef{}, fmt.Errorf("profile %q lists no objects.railPoolConfigs entry", inputs.profile.Profile)
	}

	return ObjRef{GVR: GVRSpectrumXRailPoolConfig, Namespace: inputs.nnoNamespace, Name: inputs.railPoolName}, nil
}

func (inputs apiInputs) nicClusterPolicyRef() (ObjRef, error) {
	if inputs.nicClusterPolicy == "" {
		return ObjRef{}, fmt.Errorf("profile %q lists no objects.nicClusterPolicy entry", inputs.profile.Profile)
	}

	return ObjRef{GVR: GVRNicClusterPolicy, Namespace: "", Name: inputs.nicClusterPolicy}, nil
}

func (inputs apiInputs) interfaceNameRef() (ObjRef, error) {
	if inputs.interfaceNamePolicy == "" {
		return ObjRef{}, fmt.Errorf("profile %q lists no objects.interfaceNamePolicy entry", inputs.profile.Profile)
	}

	return ObjRef{GVR: GVRNicInterfaceNameTemplate, Namespace: inputs.nnoNamespace,
		Name: inputs.interfaceNamePolicy}, nil
}

func (inputs apiInputs) nadRef() (ObjRef, error) {
	if inputs.nadName == "" || inputs.nadNamespace == "" {
		return ObjRef{}, fmt.Errorf("profile %q declares no plane nad in namespace/name form", inputs.profile.Profile)
	}

	return ObjRef{GVR: GVRNAD, Namespace: inputs.nadNamespace, Name: inputs.nadName}, nil
}

// hostBDF returns the first data PF's PCI address for devlink and mlxconfig reads.
func (inputs apiInputs) hostBDF() (string, error) {
	physicalFunction, err := inputs.profile.FirstPF(inputs.node.Name)
	if err != nil {
		return "", err
	}

	if physicalFunction.BDF == "" {
		return "", fmt.Errorf("node %q pf %q declares no bdf", inputs.node.Name, physicalFunction.Name)
	}

	return physicalFunction.BDF, nil
}

func firstOrEmpty(values []string) string {
	if len(values) == 0 {
		return ""
	}

	return values[0]
}

func planeNADs(profile *Profile) []string {
	nads := make([]string, 0, len(profile.Planes))

	for _, plane := range profile.Planes {
		nads = append(nads, plane.NAD)
	}

	return nads
}

func splitNamespaced(reference string) (string, string) {
	namespace, name, found := strings.Cut(reference, "/")
	if !found {
		return "", ""
	}

	return namespace, name
}

// blockedProbe returns a probe that reports Blocked with the reason it could not run.
func blockedProbe(layer Layer, reason string) ProbeFunc {
	return func(_ context.Context, _ *Env) LayerResult {
		return LayerResult{Layer: layer, Status: StatusBlocked, Detail: reason}
	}
}
