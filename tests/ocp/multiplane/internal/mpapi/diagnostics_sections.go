package mpapi

import (
	"context"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// evidence Requirement is one artifact a reader needs to answer a question, and the question it answers.
type evidenceRequirement struct {
	// Section is the bundle section the artifact lives in.
	Section string
	// Name is the artifact file name.
	Name string
	// Question is what a reader can answer with it.
	Question string
}

// redHatRequirements are the artifacts that attribute a failure to a Red Hat component.
func redHatRequirements() []evidenceRequirement {
	return []evidenceRequirement{
		{"redhat", "sriov-networkpoolconfigs.json", "which OVS offload and rdma mode a pool declares"},
		{"redhat", "sriov-networknodepolicies.json", "which VF policy is in force per PF"},
		{"redhat", "sriov-networknodestates.json", "what the SR-IOV daemon thinks the node has"},
		{"redhat", "sriov-operatorconfig.json", "which operator behaviour is configured"},
		{"redhat", "clusteroperator-network.json", "whether the primary network is degraded"},
		{"redhat", "machineconfigpools.json", "which rendered configuration the node is on"},
		{"redhat", "nodes.json", "node readiness and allocatable device resources"},
	}
}

// nvidiaRequirements are the artifacts that attribute a failure to the NVIDIA components.
func nvidiaRequirements() []evidenceRequirement {
	return []evidenceRequirement{
		{"nvidia", "nicclusterpolicies.json", "which driver and spectrum-x profile is applied"},
		{"nvidia", "cidrpools.json", "which per-node prefixes are allocated"},
		{"nvidia", "nicinterfacenametemplates.json", "which rail naming is requested"},
		{"nvidia", "spectrumxrailpoolconfigs.json", "which rail pools exist"},
		{"nvidia", "operators.json", "which NVIDIA operator version is installed"},
	}
}

// hostRequirements are the artifacts that show the datapath on the node itself.
func hostRequirements() []evidenceRequirement {
	return []evidenceRequirement{
		{"host", "ovs-bridges.txt", "which OVS bridges exist and which ports they carry"},
		{"host", "ovs-dpif-show.txt", "which datapath is actually in use"},
		{"host", "rdma-link-show.txt", "which RDMA devices and links are up"},
		{"host", "kernel-cmdline.txt", "which kernel arguments the node booted with"},
		{"host", "mlx5-modinfo.txt", "which driver build and signer the node runs"},
		{"host", "sriov-numvfs.txt", "how many VFs the data PF exposes"},
		{"host", "node-events.txt", "what the node reported while it changed"},
	}
}

// AttributionDrill is the pair the completeness case actually turns on: a question a failure asks, and
// the artifacts that must be in the bundle for a reader to answer it without a second collection.
type AttributionDrill struct {
	// Question is the failure question, in the words a reviewer would use.
	Question string
	// Requirements are the artifacts that answer it.
	Requirements []evidenceRequirement
}

// AttributionDrills are the questions a diagnosis bundle must be able to answer.
func AttributionDrills() []AttributionDrill {
	return []AttributionDrill{
		{
			Question: "why did a pod not attach to its plane",
			Requirements: []evidenceRequirement{
				{"redhat", "nodes.json", "whether the device resource is advertised"},
				{"nvidia", "cidrpools.json", "whether an address was available for this node"},
				{"host", "sriov-numvfs.txt", "whether a VF existed to attach"},
			},
		},
		{
			Question: "why did the plane not come back after a maintenance action",
			Requirements: []evidenceRequirement{
				{"host", "ovs-bridges.txt", "whether the plane bridge was recreated"},
				{"host", "rdma-link-show.txt", "whether the RDMA device and link returned"},
				{"host", "sriov-numvfs.txt", "whether the VFs rebound"},
			},
		},
		{
			Question: "which side of the seam is at fault for a rejected field",
			Requirements: []evidenceRequirement{
				{"redhat", "sriov-networkpoolconfigs.json", "the CRD version in force, by its schema"},
				{"nvidia", "operators.json", "the NVIDIA build that writes the field"},
				{"provenance", "provenance.json", "both versions in one record"},
			},
		},
		{
			Question: "is the datapath the one the profile claims",
			Requirements: []evidenceRequirement{
				{"host", "ovs-dpif-show.txt", "which datapath is in use"},
				{"host", "kernel-cmdline.txt", "whether offload-required arguments are live"},
				{"nvidia", "nicclusterpolicies.json", "which profile revision is applied"},
			},
		},
	}
}

// CollectDiagnosisBundle collects every section of the diagnosis bundle into the bundle directory.
func CollectDiagnosisBundle(ctx context.Context, env *Env) error {
	bundle := env.Bundle
	if bundle == nil {
		return fmt.Errorf("no bundle is attached to the environment")
	}

	inputs := newAPIInputs(env.Profile, env.NodeOverride)

	sections := []func() error{
		func() error { return collectRedHatSection(ctx, env, bundle, inputs) },
		func() error { return collectNvidiaSection(ctx, env, bundle, inputs) },
		func() error { return collectHostSection(ctx, env, bundle, inputs) },
		func() error { return collectProvenanceSection(ctx, env, bundle) },
		func() error {
			return bundle.collectPodLogs(ctx, env, env.Profile.NNONamespace, "spectrum-x")
		},
		func() error {
			return bundle.collectPodLogs(ctx, env, env.Profile.NNONamespace, "network-operator")
		},
		func() error { return bundle.collectEventSummary(ctx, env, env.Profile.NNONamespace) },
	}

	for _, collect := range sections {
		err := collect()
		if err != nil {
			return err
		}
	}

	return nil
}

// collectRedHatSection writes the Red Hat half of the seam.
func collectRedHatSection(ctx context.Context, env *Env, bundle *Bundle, inputs apiInputs) error {
	lists := []struct {
		name  string
		gvr   runtimeGVR
		space string
	}{
		{"sriov-networkpoolconfigs.json", GVRPoolConfig, inputs.sriovNamespace},
		{"sriov-networknodepolicies.json", GVRNodePolicy, inputs.sriovNamespace},
		{"sriov-networknodestates.json", GVRNodeState, inputs.sriovNamespace},
		{"sriov-operatorconfig.json", GVROperatorConfig, inputs.sriovNamespace},
		{"machineconfigpools.json", GVRMachineConfigPool, ""},
	}

	for _, list := range lists {
		err := bundle.collectAPIList(ctx, env, "redhat", list.name, list.gvr, list.space)
		if err != nil {
			return err
		}
	}

	err := writeMachineConfigSummary(ctx, env, bundle)
	if err != nil {
		return err
	}

	return writeRedHatSingles(ctx, env, bundle)
}

// writeMachineConfigSummary records what the MachineConfigs declare, and never their ignition payload:
// that payload carries password hashes, and a bundle attached to a ticket must not carry credential
// material. Kernel arguments and module declarations are what a diagnosis needs.
func writeMachineConfigSummary(ctx context.Context, env *Env, bundle *Bundle) error {
	list, err := env.Client.Interface.Resource(GVRMachineConfig).List(ctx, metav1ListAll())
	if err != nil {
		return bundle.WriteEmpty("redhat", "machineconfigs.json", "GET machineconfigs", err.Error())
	}

	summaries := make([]map[string]any, 0, len(list.Items))

	for _, item := range list.Items {
		arguments, _, _ := unstructured.NestedStringSlice(item.Object, "spec", "kernelArguments")
		extensions, _, _ := unstructured.NestedStringSlice(item.Object, "spec", "extensions")
		osImage, _, _ := unstructured.NestedString(item.Object, "spec", "osImageURL")
		kernelType, _, _ := unstructured.NestedString(item.Object, "spec", "kernelType")
		fips, _, _ := unstructured.NestedBool(item.Object, "spec", "fips")
		modules, _, _ := unstructured.NestedSlice(item.Object, "spec", "kernelModules")

		summaries = append(summaries, map[string]any{
			"name":             item.GetName(),
			"kernelType":       kernelType,
			"fips":             fips,
			"kernelArguments":  arguments,
			"kernelModules":    moduleNames(modules),
			"extensions":       extensions,
			"osImageURL":       osImage,
			"ignitionRedacted": "the ignition payload is not collected: it holds credential material",
		})
	}

	return bundle.WriteJSON("redhat", "machineconfigs.json",
		"GET machineconfigs (spec summary; ignition payload redacted)", summaries)
}

// writeRedHatSingles writes the cluster-scoped single objects a reader needs.
func writeRedHatSingles(ctx context.Context, env *Env, bundle *Bundle) error {
	nodes, err := env.Client.CoreV1Interface.Nodes().List(ctx, metav1ListAll())
	if err != nil {
		_ = bundle.WriteEmpty("redhat", "nodes.json", "GET nodes", err.Error())
	} else {
		_ = bundle.WriteJSON("redhat", "nodes.json", "GET nodes", summarizeNodes(nodes.Items))
	}

	conditions, err := clusterOperatorConditions(ctx, env, networkOperatorCO)
	if err != nil {
		_ = bundle.WriteEmpty("redhat", "clusteroperator-network.json", "GET clusteroperators/network", err.Error())
	} else {
		_ = bundle.WriteJSON("redhat", "clusteroperator-network.json", "GET clusteroperators/network", conditions)
	}

	return nil
}

// collectNvidiaSection writes the NVIDIA half of the seam.
func collectNvidiaSection(ctx context.Context, env *Env, bundle *Bundle, inputs apiInputs) error {
	lists := []struct {
		name string
		gvr  runtimeGVR
	}{
		{"nicclusterpolicies.json", GVRNicClusterPolicy},
		{"cidrpools.json", GVRCIDRPool},
		{"nicinterfacenametemplates.json", GVRNicInterfaceNameTemplate},
		{"spectrumxrailpoolconfigs.json", GVRSpectrumXRailPoolConfig},
	}

	for _, list := range lists {
		err := bundle.collectAPIList(ctx, env, "nvidia", list.name, list.gvr, inputs.nnoNamespace)
		if err != nil {
			return err
		}
	}

	operators := collectOperatorIdentity(ctx, env)

	return bundle.WriteJSON("nvidia", "operators.json", "GET csv in "+inputs.sriovNamespace+
		", deployment "+nnoDeployment, operators)
}

// collectProvenanceSection writes the provenance record into the bundle.
func collectProvenanceSection(ctx context.Context, env *Env, bundle *Bundle) error {
	record, err := CollectProvenance(ctx, env)
	if err != nil {
		return bundle.WriteEmpty("provenance", "provenance.json", "provenance collection", err.Error())
	}

	return bundle.WriteJSON("provenance", "provenance.json", "provenance collection", record)
}

// firstMissing returns the requirements the bundle does not satisfy.
func firstMissing(bundle *Bundle, requirements []evidenceRequirement) []string {
	missing := []string{}

	for _, requirement := range requirements {
		if !bundle.Has(requirement.Section, requirement.Name) {
			missing = append(missing, fmt.Sprintf("%s/%s (answers: %s)",
				requirement.Section, requirement.Name, requirement.Question))
		}
	}

	return missing
}

// describeRequirements renders a requirement list for an artifact line.
func describeRequirements(requirements []evidenceRequirement) string {
	described := make([]string, 0, len(requirements))

	for _, requirement := range requirements {
		described = append(described, requirement.Section+"/"+requirement.Name)
	}

	return strings.Join(described, ", ")
}
