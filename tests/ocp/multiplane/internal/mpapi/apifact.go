package mpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// allocatableProbe is the consumer-layer probe for advertised device resources. The host effect of
// a rail pool is the allocatable entry on the node, so that is what the probe reads.
func allocatableProbe(resourceNames []string) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		if len(resourceNames) == 0 {
			result.Status = StatusBlocked
			result.Detail = "profile declares no plane resourceName"

			return result
		}

		node, err := env.Client.CoreV1Interface.Nodes().Get(ctx, env.Host.Node(), metav1.GetOptions{})
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = fmt.Sprintf("cannot read node %q: %v", env.Host.Node(), err)

			return result
		}

		observed := make([]string, 0, len(resourceNames))
		missing := 0

		for _, resourceName := range resourceNames {
			quantity := node.Status.Allocatable[corev1ResourceName(resourceName)]
			value := quantity.String()

			if quantity.IsZero() {
				missing++
			}

			observed = append(observed, fmt.Sprintf("%s=%s", resourceName, value))
		}

		result.HostArtifact = "node.status.allocatable: " + strings.Join(observed, ", ")

		if missing > 0 {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("%d/%d profile resources are not advertised", missing, len(resourceNames))

			return result
		}

		result.Status = StatusPass
		result.Detail = "every profile resource is advertised with a non-zero count"

		return result
	}
}

func corev1ResourceName(resourceName string) corev1.ResourceName {
	return corev1.ResourceName(resourceName)
}

// nadConfigKeys is the producer-side probe for a NetworkAttachmentDefinition, whose configuration is
// an opaque JSON string rather than a typed schema.
func nadConfigKeys(ref ObjRef, keys []string) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerAPIType, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerAPIType}

		config, err := liveNADConfig(ctx, env, ref)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		var decoded map[string]any

		err = json.Unmarshal([]byte(config), &decoded)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = fmt.Sprintf("NAD %s/%s config is not JSON: %v", ref.Namespace, ref.Name, err)

			return result
		}

		found, absent := 0, []string{}

		for _, key := range keys {
			if jsonHasKey(decoded, key) {
				found++

				continue
			}

			absent = append(absent, key)
		}

		result.HostArtifact = fmt.Sprintf("NAD %s/%s config keys: %s", ref.Namespace, ref.Name, config)

		if len(absent) > 0 {
			result.Status = StatusFail
			result.Detail = "producer wrote no " + strings.Join(absent, ", ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("producer wrote %d/%d fields", found, len(keys))

		return result
	}
}

// jsonHasKey reports whether any object in the decoded NAD config carries the key, at any depth.
func jsonHasKey(value any, key string) bool {
	switch typed := value.(type) {
	case map[string]any:
		if _, found := typed[key]; found {
			return true
		}

		for _, child := range typed {
			if jsonHasKey(child, key) {
				return true
			}
		}
	case []any:
		for _, child := range typed {
			if jsonHasKey(child, key) {
				return true
			}
		}
	}

	return false
}

func liveNADConfig(ctx context.Context, env *Env, ref ObjRef) (string, error) {
	object, err := env.Client.Interface.Resource(ref.GVR).Namespace(ref.Namespace).
		Get(ctx, ref.Name, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("cannot read NAD %s/%s: %w", ref.Namespace, ref.Name, err)
	}

	config, _, err := unstructured.NestedString(object.Object, "spec", "config")
	if err != nil {
		return "", fmt.Errorf("NAD %s/%s carries no string spec.config: %w", ref.Namespace, ref.Name, err)
	}

	return config, nil
}

// dryRunCurrent is the schema probe for an object whose live value is already the value under test:
// re-applying it with dry-run proves the API server accepts what the producer wrote.
func dryRunCurrent(ref ObjRef, path []string) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerCRDSchema, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerCRDSchema}

		object, err := env.Client.Interface.Resource(ref.GVR).Namespace(ref.Namespace).
			Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = fmt.Sprintf("cannot read %s/%s: %v", ref.Namespace, ref.Name, err)

			return result
		}

		value, found, err := unstructured.NestedFieldNoCopy(object.Object, path...)
		if err != nil || !found {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("%s/%s declares no %s", ref.Namespace, ref.Name, strings.Join(path, "."))

			return result
		}

		merge := nestedMerge(path, value)

		return dryRunPatch(ref, merge)(ctx, env)
	}
}

// nestedMerge builds the merge patch envelope for a dotted path and value.
func nestedMerge(path []string, value any) map[string]any {
	if len(path) == 0 {
		return map[string]any{}
	}

	if len(path) == 1 {
		return map[string]any{path[0]: value}
	}

	return map[string]any{path[0]: nestedMerge(path[1:], value)}
}
