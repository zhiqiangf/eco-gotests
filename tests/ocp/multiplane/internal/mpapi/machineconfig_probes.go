package mpapi

import (
	"context"
	"fmt"
	"path"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Group version resources for the Machine Config Operator's objects.
var (
	// GVRMachineConfig is the MachineConfig resource.
	GVRMachineConfig = schema.GroupVersionResource{
		Group: "machineconfiguration.openshift.io", Version: "v1", Resource: "machineconfigs",
	}
	// GVRMachineConfigPool is the MachineConfigPool resource.
	GVRMachineConfigPool = schema.GroupVersionResource{
		Group: "machineconfiguration.openshift.io", Version: "v1", Resource: "machineconfigpools",
	}
)

const (
	// modprobeDir is where module blacklists live on the node.
	modprobeDir = "/etc/modprobe.d"
	// hugepagesOneG is the sysfs path for 1 GiB huge page count.
	hugepagesOneG = "/sys/kernel/mm/hugepages/hugepages-1048576kB/nr_hugepages"
	// modulesFile lists loaded kernel modules on the node.
	modulesFile = "/proc/modules"
	// cmdlineFile is the running kernel command line.
	cmdlineFile = "/proc/cmdline"
)

// declaredConfig is what the pool's rendered MachineConfig asks the node to run.
type declaredConfig struct {
	// Name is the rendered MachineConfig the pool applies.
	Name string
	// KernelArguments are the arguments the MachineConfig adds to the kernel command line.
	KernelArguments []string
	// KernelModules are the modules the MachineConfig declares (for example irdma as absent).
	KernelModules []string
	// OSTreeOSImage is the OS image the pool renders, for the ABI comparison.
	OSTreeOSImage string
}

// readDeclaredConfig reads the MachineConfig the pool is currently on.
//
// It follows the pool's status.configuration.name rather than a label selector: the rendered
// MachineConfig carries no labels on this release, so a label query finds every custom config and none
// of the one the node actually applied.
func readDeclaredConfig(ctx context.Context, env *Env, mcpName string) (declaredConfig, error) {
	if mcpName == "" {
		return declaredConfig{}, fmt.Errorf("the profile declares no mcp for the data node")
	}

	name, err := poolRenderedName(ctx, env, mcpName)
	if err != nil {
		return declaredConfig{}, err
	}

	object, err := env.Client.Interface.Resource(GVRMachineConfig).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return declaredConfig{}, fmt.Errorf("cannot read machineconfig %s: %w", name, err)
	}

	declared := declaredConfig{Name: object.GetName()}

	arguments, _, _ := unstructured.NestedStringSlice(object.Object, "spec", "kernelArguments")
	declared.KernelArguments = arguments

	modules, _, _ := unstructured.NestedSlice(object.Object, "spec", "kernelModules")
	declared.KernelModules = moduleNames(modules)

	declared.OSTreeOSImage, _, _ = unstructured.NestedString(object.Object, "spec", "osImageURL")

	return declared, nil
}

// poolRenderedName returns the MachineConfig a pool currently renders.
func poolRenderedName(ctx context.Context, env *Env, mcpName string) (string, error) {
	pool, err := env.Client.Interface.Resource(GVRMachineConfigPool).Get(ctx, mcpName, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("cannot read machineconfigpool %s: %w", mcpName, err)
	}

	name, _, _ := unstructured.NestedString(pool.Object, "status", "configuration", "name")
	if name == "" {
		return "", fmt.Errorf("machineconfigpool %s reports no rendered configuration yet: %s",
			mcpName, describeConditions(poolConditions(pool.Object)))
	}

	return name, nil
}

// moduleNames returns the module names a MachineConfig declares.
func moduleNames(modules []any) []string {
	names := []string{}

	for _, entry := range modules {
		module, ok := entry.(map[string]any)
		if !ok {
			continue
		}

		name, _ := module["moduleName"].(string)
		names = appendUnique(names, name)
	}

	return names
}

// kernelArgumentsLiveProbe compares what the MachineConfig declares with the running command line.
//
// The comparison normalises quoting and spacing: the rendered config writes `cgroup_no_v1="all"` while
// /proc/cmdline shows `cgroup_no_v1=all`, and a string compare would report a healthy node as broken.
func kernelArgumentsLiveProbe(mcpName string) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		declared, err := readDeclaredConfig(ctx, env, mcpName)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		live, err := env.Host.Read(ctx, "cat "+cmdlineFile)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		liveArguments := normalizeKernelArguments(live)
		missing := []string{}

		for _, argument := range declared.KernelArguments {
			if !containsString(liveArguments, normalizeKernelArgument(argument)) {
				missing = append(missing, argument)
			}
		}

		result.HostArtifact = fmt.Sprintf("%s declares %d arguments (%s); %s carries %d tokens",
			declared.Name, len(declared.KernelArguments), strings.Join(declared.KernelArguments, " "),
			cmdlineFile, len(liveArguments))

		if len(missing) > 0 {
			result.Status = StatusFail
			result.Detail = "declared but not live on the node: " + strings.Join(missing, ", ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("all %d declared kernel arguments are live", len(declared.KernelArguments))

		return result
	}
}

// normalizeKernelArgument strips the quoting the rendered config uses.
func normalizeKernelArgument(argument string) string {
	return strings.ReplaceAll(strings.TrimSpace(argument), `"`, "")
}

// normalizeKernelArguments splits a command line into normalised tokens.
func normalizeKernelArguments(cmdline string) []string {
	arguments := []string{}

	for _, token := range strings.Fields(cmdline) {
		arguments = append(arguments, normalizeKernelArgument(token))
	}

	return arguments
}

// poolSettledProbe asserts the pool the node belongs to has rendered and stopped moving: an unsettled
// pool means the node may still change under a test.
func poolSettledProbe(mcpName string) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerAccepted, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerAccepted}

		if mcpName == "" {
			result.Status = StatusBlocked
			result.Detail = "the profile declares no mcp for the data node"

			return result
		}

		pool, err := env.Client.Interface.Resource(GVRMachineConfigPool).Get(ctx, mcpName, metav1.GetOptions{})
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = fmt.Sprintf("cannot read machineconfigpool %s: %v", mcpName, err)

			return result
		}

		conditions, _, _ := unstructured.NestedSlice(pool.Object, "status", "conditions")
		updatedMachines, _, _ := unstructured.NestedInt64(pool.Object, "status", "updatedMachineCount")
		machineCount, _, _ := unstructured.NestedInt64(pool.Object, "status", "machineCount")
		degraded, _, _ := unstructured.NestedInt64(pool.Object, "status", "degradedMachineCount")
		updating, _, _ := unstructured.NestedInt64(pool.Object, "status", "updatingMachineCount")

		result.HostArtifact = fmt.Sprintf("machineconfigpool/%s: conditions=%s updated=%d/%d updating=%d degraded=%d",
			mcpName, describeConditions(conditions), updatedMachines, machineCount, updating, degraded)

		if failed := degradedCondition(conditions); failed != "" {
			result.Status = StatusFail
			result.Detail = failed

			return result
		}

		if updatedMachines != machineCount || updating != 0 || degraded != 0 {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("pool not settled: updated %d/%d, updating %d, degraded %d",
				updatedMachines, machineCount, updating, degraded)

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("pool %s updated %d/%d, nothing updating or degraded",
			mcpName, updatedMachines, machineCount)

		return result
	}
}

// describeConditions renders conditions for the evidence record.
func describeConditions(conditions []any) string {
	described := []string{}

	for _, entry := range conditions {
		condition, ok := entry.(map[string]any)
		if !ok {
			continue
		}

		kind, _ := condition["type"].(string)
		status, _ := condition["status"].(string)
		described = append(described, kind+"="+status)
	}

	return strings.Join(described, ",")
}

// degradedCondition returns the first degraded or updating condition that is true.
func degradedCondition(conditions []any) string {
	for _, entry := range conditions {
		condition, ok := entry.(map[string]any)
		if !ok {
			continue
		}

		kind, _ := condition["type"].(string)
		status, _ := condition["status"].(string)

		switch kind {
		case "Degraded", "RenderDegraded", "NodeDegraded":
			if status == "True" {
				reason, _ := condition["reason"].(string)
				message, _ := condition["message"].(string)

				return fmt.Sprintf("pool reports %s=True (%s): %s", kind, reason, message)
			}
		}
	}

	return ""
}

// hugepagesIOMMUProbe asserts the two settings a multiplane data path needs are actually in force.
func hugepagesIOMMUProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		hugepages, hugeErr := env.Host.Read(ctx, "cat "+hugepagesOneG)
		if hugeErr != nil {
			result.Status = StatusBlocked
			result.Detail = hugeErr.Error()

			return result
		}

		cmdline, err := env.Host.Read(ctx, "cat "+cmdlineFile)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		iommu := iommuMode(cmdline)
		result.HostArtifact = fmt.Sprintf("%s=%s; iommu=%s",
			hugepagesOneG, strings.TrimSpace(hugepages), iommu)

		findings := []string{}

		if strings.TrimSpace(hugepages) == "0" {
			findings = append(findings, "1G hugepages: none reserved")
		}

		if iommu == "not enabled" {
			findings = append(findings, "IOMMU: not enabled on the kernel command line")
		}

		if len(findings) > 0 {
			result.Status = StatusFail
			result.Detail = strings.Join(findings, "; ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("%s 1G hugepages reserved; IOMMU %s",
			strings.TrimSpace(hugepages), iommu)

		return result
	}
}

// iommuMode reports how the running kernel was told to handle IOMMU.
func iommuMode(cmdline string) string {
	for _, token := range normalizeKernelArguments(cmdline) {
		for _, enabled := range []string{"intel_iommu=on", "amd_iommu=on", "iommu=pt", "iommu=on"} {
			if token == enabled {
				return enabled
			}
		}
	}

	return "not enabled"
}

// irdmaBlacklistProbe asserts the conflicting RDMA driver is declared absent and is not loaded.
func irdmaBlacklistProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		modules, err := env.Host.Read(ctx, "cat "+modulesFile)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		loaded := moduleLoaded(modules, "irdma")

		entries, err := env.Host.Read(ctx, "ls "+modprobeDir)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		blacklistedIn := []string{}

		for _, name := range strings.Fields(entries) {
			file := path.Join(modprobeDir, name)

			contents, readErr := env.Host.Read(ctx, "cat "+file)
			if readErr != nil {
				continue
			}

			if strings.Contains(contents, "blacklist irdma") {
				blacklistedIn = append(blacklistedIn, name)
			}
		}

		netnsMode, netnsErr := env.Host.Read(ctx, "cat /sys/module/ib_core/parameters/netns_mode")
		if netnsErr != nil {
			netnsMode = "unreadable (ib_core not loaded)"
		}

		result.HostArtifact = fmt.Sprintf("%s: irdma loaded=%t; %s blacklist files=%s; ib_core.netns_mode=%s",
			modulesFile, loaded, modprobeDir, strings.Join(blacklistedIn, ","), netnsMode)

		if loaded {
			result.Status = StatusFail
			result.Detail = "irdma is loaded on the node: it conflicts with the mlx5 stack"

			return result
		}

		if len(blacklistedIn) == 0 {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("irdma is not loaded, but nothing in %s blacklists it: it can return on the "+
				"next boot", modprobeDir)

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("irdma is blacklisted in %s and not loaded", strings.Join(blacklistedIn, ", "))

		return result
	}
}

// moduleLoaded reports whether a module appears in /proc/modules.
func moduleLoaded(modules, name string) bool {
	for _, line := range strings.Split(modules, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), name+" ") {
			return true
		}
	}

	return false
}

// poolConditions returns the conditions slice of a pool object.
func poolConditions(object map[string]any) []any {
	conditions, _, _ := unstructured.NestedSlice(object, "status", "conditions")

	return conditions
}
