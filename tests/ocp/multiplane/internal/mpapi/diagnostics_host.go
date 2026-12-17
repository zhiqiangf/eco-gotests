package mpapi

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// runtimeGVR is an alias so the section lists read as a table.
type runtimeGVR = schema.GroupVersionResource

// Additional group version resources the bundle collects.
var (
	// GVRNodeState is SriovNetworkNodeState.
	GVRNodeState = schema.GroupVersionResource{
		Group: "sriovnetwork.openshift.io", Version: "v1", Resource: "sriovnetworknodestates",
	}
	// GVROperatorConfig is SriovOperatorConfig.
	GVROperatorConfig = schema.GroupVersionResource{
		Group: "sriovnetwork.openshift.io", Version: "v1", Resource: "sriovoperatorconfigs",
	}
)

// hostCommands are the read-only host artifacts a diagnosis bundle needs.
var hostCommands = []struct {
	name    string
	command string
}{
	{"ovs-bridges.txt", "ovs-vsctl show"},
	{"ovs-dpif-show.txt", "ovs-appctl dpif/show"},
	{"rdma-link-show.txt", "rdma link show"},
	{"rdma-system-show.txt", "rdma system show"},
	{"kernel-cmdline.txt", "cat /proc/cmdline"},
	{"mlx5-modinfo.txt", "modinfo mlx5_core"},
	{"loaded-modules.txt", "cat /proc/modules"},
	{"infiniband-devices.txt", "ls /sys/class/infiniband"},
	{"ip-link-brief.txt", "ip -br link"},
	{"ip-route.txt", "ip route show"},
}

// collectHostSection writes the node-side artifacts, including the per-PF VF count from the profile.
func collectHostSection(ctx context.Context, env *Env, bundle *Bundle, inputs apiInputs) error {
	for _, entry := range hostCommands {
		contents, err := env.Host.Read(ctx, entry.command)
		if err != nil {
			_ = bundle.WriteEmpty("host", entry.name, entry.command, err.Error())

			continue
		}

		_ = bundle.WriteText("host", entry.name, entry.command, contents)
	}

	return writeHostProfileFacts(ctx, env, bundle, inputs)
}

// writeHostProfileFacts writes the artifacts that depend on the profile rather than on a fixed command.
func writeHostProfileFacts(ctx context.Context, env *Env, bundle *Bundle, inputs apiInputs) error {
	physicalFunction, err := inputs.profile.FirstPF(inputs.node.Name)
	if err == nil {
		command := "cat /sys/class/net/" + physicalFunction.Name + "/device/sriov_numvfs"

		contents, readErr := env.Host.Read(ctx, command)
		if readErr != nil {
			_ = bundle.WriteEmpty("host", "sriov-numvfs.txt", command, readErr.Error())
		} else {
			_ = bundle.WriteText("host", "sriov-numvfs.txt", command, physicalFunction.Name+"="+contents)
		}
	}

	firmware := firmwareVersions(ctx, env)

	return bundle.WriteJSON("host", "nic-firmware.json", "cat /sys/class/infiniband/*/fw_ver", firmware)
}

// summarizeNodes reduces node objects to what attributes a failure: readiness, the device resources it
// advertises, and its kernel.
func summarizeNodes(nodes []corev1.Node) []map[string]any {
	summaries := make([]map[string]any, 0, len(nodes))

	for _, node := range nodes {
		ready := "unknown"

		for _, condition := range node.Status.Conditions {
			if condition.Type == corev1.NodeReady {
				ready = string(condition.Status)
			}
		}

		resources := map[string]string{}

		for name, quantity := range node.Status.Allocatable {
			if strings.Contains(string(name), "openshift.io/") {
				resources[string(name)] = quantity.String()
			}
		}

		summaries = append(summaries, map[string]any{
			"name":               node.Name,
			"ready":              ready,
			"kernel":             node.Status.NodeInfo.KernelVersion,
			"osImage":            node.Status.NodeInfo.OSImage,
			"deviceResources":    resources,
			"unschedulable":      node.Spec.Unschedulable,
			"machineConfigLabel": node.Labels["machineconfiguration.openshift.io/currentConfig"],
		})
	}

	return summaries
}

// metav1ListAll is the empty list options value, named so call sites read clearly.
func metav1ListAll() metav1.ListOptions {
	return metav1.ListOptions{}
}

// collectEventSummary writes the events of the namespaces that own the seam.
func (bundle *Bundle) collectEventSummary(ctx context.Context, env *Env, namespace string) error {
	events, err := env.Client.CoreV1Interface.Events(namespace).List(ctx, metav1.ListOptions{Limit: 200})
	if err != nil {
		return bundle.WriteEmpty("host", "node-events.txt", "GET events/"+namespace, err.Error())
	}

	lines := make([]string, 0, len(events.Items))

	for _, event := range events.Items {
		lines = append(lines, fmt.Sprintf("%s %s %s/%s %s: %s",
			event.LastTimestamp.UTC().Format("2006-01-02T15:04:05Z"), event.Type, event.InvolvedObject.Kind,
			event.InvolvedObject.Name, event.Reason, event.Message))
	}

	return bundle.WriteText("host", "node-events.txt", "GET events/"+namespace, strings.Join(lines, "\n"))
}
