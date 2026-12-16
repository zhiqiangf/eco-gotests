package mpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// sccAnnotation is where the API server records the constraint a pod was admitted under.
	sccAnnotation = "openshift.io/scc"
	// nodePolicyFile is the trust policy CRI-O enforces on the node.
	nodePolicyFile = "/etc/containers/policy.json"
	// nodeRegistryScopeDir holds per-registry signature scope files.
	nodeRegistryScopeDir = "/etc/containers/registries.d"
)

// observeWorkloads reads the privilege each workload family actually holds, and reports families with
// no running pod.
func observeWorkloads(
	ctx context.Context, env *Env, baseline *PrivilegeBaseline,
) ([]observedPrivilege, []string, error) {
	observed := []observedPrivilege{}
	missing := []string{}

	for _, family := range baseline.Families {
		pods, err := env.Client.CoreV1Interface.Pods(family.Namespace).
			List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, nil, fmt.Errorf("cannot list pods in %s: %w", family.Namespace, err)
		}

		matched := false

		for index := range pods.Items {
			pod := pods.Items[index]
			if !strings.HasPrefix(pod.Name, family.NamePrefix) {
				continue
			}

			matched = true

			observed = append(observed, readPodPrivilege(family.Family, pod))
		}

		if !matched {
			missing = append(missing, family.Family)
		}
	}

	return observed, missing, nil
}

// readPodPrivilege extracts the privilege a pod holds from its spec and its admission annotation.
func readPodPrivilege(family string, pod corev1.Pod) observedPrivilege {
	privilege := observedPrivilege{
		Family: family,
		Pod:    pod.Name,
		SCC:    pod.Annotations[sccAnnotation],
	}

	if pod.Spec.HostNetwork {
		privilege.HostNamespaces = append(privilege.HostNamespaces, "network")
	}

	if pod.Spec.HostPID {
		privilege.HostNamespaces = append(privilege.HostNamespaces, "pid")
	}

	if pod.Spec.HostIPC {
		privilege.HostNamespaces = append(privilege.HostNamespaces, "ipc")
	}

	for _, volume := range pod.Spec.Volumes {
		if volume.HostPath != nil {
			privilege.HostPathMounts = appendUnique(privilege.HostPathMounts, volume.HostPath.Path)
		}
	}

	for _, container := range pod.Spec.Containers {
		context := container.SecurityContext
		if context == nil {
			continue
		}

		if context.Privileged != nil && *context.Privileged {
			privilege.Privileged = true
		}

		if context.Capabilities == nil {
			continue
		}

		for _, capability := range context.Capabilities.Add {
			privilege.Capabilities = appendUnique(privilege.Capabilities, string(capability))
		}
	}

	return privilege
}

// sccInForceProbe is the readable half of the privileged workload contract: which constraint each
// workload family is admitted under, on this cluster, right now.
func sccInForceProbe(baseline *PrivilegeBaseline) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		observed, missing, err := observeWorkloads(ctx, env, baseline)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		families := groupByFamily(observed)
		pairs := make([]string, 0, len(families))
		unexpected := []string{}

		for _, family := range sortedKeys(families) {
			pods := families[family]
			pairs = append(pairs, fmt.Sprintf("%s=%s (%d pods)", family, joinSCCs(pods), len(pods)))

			ceiling, known := baseline.Family(family)
			if !known || len(ceiling.SCCs) == 0 {
				continue
			}

			for _, scc := range distinctSCCs(pods) {
				if scc != "" && !containsString(ceiling.SCCs, scc) {
					unexpected = append(unexpected, fmt.Sprintf("%s admitted under %s", family, scc))
				}
			}
		}

		result.HostArtifact = "pod annotation " + sccAnnotation + ": " + strings.Join(pairs, ", ")

		result.Detail = coverage(len(families), missing)

		if len(families) == 0 {
			result.Status = StatusBlocked
			result.Detail = "no NVIDIA workload is running: " + coverage(0, missing)

			return result
		}

		if len(unexpected) > 0 {
			result.Status = StatusFail
			result.Detail = "constraint outside the written-down set: " + strings.Join(unexpected, "; ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("%d workload families inside their written-down constraint set; %s",
			len(families), coverage(len(families), missing))

		return result
	}
}

// privilegeGrowthProbe is the enforcement of the written-down minimum: any privilege above the ceiling
// is a failure, so the set cannot grow without the baseline being edited on purpose.
func privilegeGrowthProbe(baseline *PrivilegeBaseline) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		observed, missing, err := observeWorkloads(ctx, env, baseline)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		growth := []string{}
		described := make([]string, 0, len(observed))

		for _, workload := range observed {
			ceiling, known := baseline.Family(workload.Family)
			if !known {
				continue
			}

			described = append(described, workload.describe())

			for _, finding := range workload.growth(ceiling) {
				growth = append(growth, workload.Family+" "+finding)
			}
		}

		result.HostArtifact = strings.Join(described, "; ")

		if len(described) == 0 {
			result.Status = StatusBlocked
			result.Detail = "no NVIDIA workload is running, so no ceiling can be enforced: " + coverage(0, missing)

			return result
		}

		if len(growth) > 0 {
			result.Status = StatusFail
			result.Detail = "privilege above the written-down minimum: " + strings.Join(growth, "; ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("%d workload pods across %d families hold no privilege above the "+
			"written-down set; %s", len(described), len(groupByFamily(observed)),
			coverage(len(groupByFamily(observed)), missing))

		return result
	}
}

// describe renders one workload for the evidence record.
func (observed observedPrivilege) describe() string {
	hostNamespaces := "none"
	if len(observed.HostNamespaces) > 0 {
		hostNamespaces = strings.Join(observed.HostNamespaces, ".")
	}

	return fmt.Sprintf("%s: scc=%s privileged=%t hostNS=%s caps=%s hostPath=%d",
		observed.Family, observed.SCC, observed.Privileged, hostNamespaces,
		strings.Join(observed.Capabilities, "."), len(observed.HostPathMounts))
}

// trustPolicyProbe records what the node enforces about image signatures, next to the digest of every
// NVIDIA image in use. A claim about signing that does not name a digest and a policy is not evidence.
func trustPolicyProbe(namespace string) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		policyJSON, err := env.Host.Read(ctx, "cat "+nodePolicyFile)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		policy, err := parseContainerPolicy(policyJSON)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		digests, digestErr := imageDigests(ctx, env, namespace)
		if digestErr != nil {
			result.Status = StatusBlocked
			result.Detail = digestErr.Error()

			return result
		}

		scope, scopeErr := env.Host.Read(ctx, "ls "+nodeRegistryScopeDir)

		scopes := "none"
		if scopeErr == nil && strings.TrimSpace(scope) != "" {
			scopes = strings.Join(strings.Fields(scope), ",")
		}

		result.HostArtifact = fmt.Sprintf("%s default=%s; %s scope files=%s; images: %s",
			nodePolicyFile, policy, nodeRegistryScopeDir, scopes, strings.Join(digests, ", "))

		if policy == "insecureAcceptAnything" {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("the node accepts every image reference without verifying a signature, and no "+
				"policy names a digest for the %d images in use", len(digests))

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("the node enforces %s; %d images recorded by digest", policy, len(digests))

		return result
	}
}

// parseContainerPolicy returns the default policy type from a containers-policy.json document.
func parseContainerPolicy(document string) (string, error) {
	parsed := struct {
		Default []struct {
			Type string `json:"type"`
		} `json:"default"`
	}{}

	err := json.Unmarshal([]byte(document), &parsed)
	if err != nil {
		return "", fmt.Errorf("%s is not valid JSON: %w", nodePolicyFile, err)
	}

	if len(parsed.Default) == 0 {
		return "unset", nil
	}

	return parsed.Default[0].Type, nil
}

// imageDigests returns "<name>@<digest>" for every container image running in the namespace.
func imageDigests(ctx context.Context, env *Env, namespace string) ([]string, error) {
	if err := env.requireClient(); err != nil {
		return nil, err
	}

	pods, err := env.Client.CoreV1Interface.Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("cannot list pods in %s: %w", namespace, err)
	}

	digests := []string{}

	for _, pod := range pods.Items {
		for _, status := range pod.Status.ContainerStatuses {
			if status.ImageID == "" {
				continue
			}

			digests = appendUnique(digests, status.ImageID)
		}
	}

	sortStrings(digests)

	return digests, nil
}

// secureBootProbe compares the Secure Boot state with the signature on the driver module.
func secureBootProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		// mokutil reports "this system doesn't support Secure Boot" with a non-zero exit, so the
		// output is the fact and the exit code is not a probe failure.
		bootState, bootErr := env.Host.ReadTolerant(ctx, "mokutil --sb-state")
		if bootErr != nil && bootState == "" {
			result.Status = StatusBlocked
			result.Detail = bootErr.Error()

			return result
		}

		lockdown, lockdownErr := env.Host.Read(ctx, "cat /sys/kernel/security/lockdown")

		signer, signerErr := env.Host.Read(ctx, "modinfo -F signer mlx5_core")
		signer = strings.TrimSpace(signer)

		artifact := fmt.Sprintf("mokutil --sb-state=%q; lockdown=%q",
			strings.TrimSpace(bootState), strings.TrimSpace(lockdown))
		if signerErr == nil {
			artifact += fmt.Sprintf("; mlx5_core signer=%q", signer)
		}

		result.HostArtifact = artifact

		secureBoot := strings.Contains(strings.ToLower(bootState), "secureboot enabled")

		if signerErr != nil && secureBoot {
			result.Status = StatusFail
			result.Detail = "Secure Boot is enabled and the driver module reports no signer"

			return result
		}

		if secureBoot && signer == "" {
			result.Status = StatusFail
			result.Detail = "Secure Boot is enabled and mlx5_core carries no signing key"

			return result
		}

		if lockdownErr != nil && secureBoot {
			result.Status = StatusFail
			result.Detail = "Secure Boot is enabled and the lockdown state cannot be read"

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("Secure Boot %s; module signer recorded",
			map[bool]string{true: "enabled", false: "not enforcing on this node"}[secureBoot])

		return result
	}
}

// sortStrings sorts in place; kept local so the evidence arrays are stable between runs.
func sortStrings(values []string) {
	for index := 1; index < len(values); index++ {
		for inner := index; inner > 0 && values[inner] < values[inner-1]; inner-- {
			values[inner], values[inner-1] = values[inner-1], values[inner]
		}
	}
}

// groupByFamily indexes observed workloads by family.
func groupByFamily(observed []observedPrivilege) map[string][]observedPrivilege {
	families := make(map[string][]observedPrivilege, len(observed))

	for _, workload := range observed {
		families[workload.Family] = append(families[workload.Family], workload)
	}

	return families
}

// distinctSCCs returns the constraints a family's pods were admitted under.
func distinctSCCs(pods []observedPrivilege) []string {
	sccs := []string{}

	for _, pod := range pods {
		sccs = appendUnique(sccs, pod.SCC)
	}

	return sccs
}

// joinSCCs renders the distinct constraints of a family for the artifact.
func joinSCCs(pods []observedPrivilege) string {
	return strings.Join(distinctSCCs(pods), "|")
}

// sortedKeys returns the family names in a stable order, so the evidence array diffs between runs.
func sortedKeys[value any](indexed map[string]value) []string {
	names := make([]string, 0, len(indexed))

	for name := range indexed {
		names = append(names, name)
	}

	sortStrings(names)

	return names
}

// coverage describes how much of the privilege baseline the run could observe. A family that is not
// running cannot hold too much privilege, so it is named rather than treated as a failure: the detail
// is what keeps a reader from reading a pass as full coverage.
func coverage(observed int, missing []string) string {
	if len(missing) == 0 {
		return "every workload family in the baseline was observed"
	}

	return fmt.Sprintf("not running, so not evaluated: %s (%d of %d observed)",
		strings.Join(missing, ", "), observed, observed+len(missing))
}
