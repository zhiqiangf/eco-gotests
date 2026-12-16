package mpapi

import (
	"context"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// poolAllocation is one per-node prefix an NV-IPAM pool handed out.
type poolAllocation struct {
	pool   string
	node   string
	prefix string
}

// poolAllocations reads every allocation of every CIDRPool in the namespace.
func poolAllocations(ctx context.Context, env *Env, namespace string) ([]poolAllocation, error) {
	list, err := env.Client.Interface.Resource(GVRCIDRPool).Namespace(namespace).
		List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("cannot list cidrpools in %s: %w", namespace, err)
	}

	allocations := []poolAllocation{}

	for _, item := range list.Items {
		entries, _, _ := unstructured.NestedSlice(item.Object, "status", "allocations")

		for _, entry := range entries {
			allocation, ok := entry.(map[string]any)
			if !ok {
				continue
			}

			node, _ := allocation["nodeName"].(string)
			prefix, _ := allocation["prefix"].(string)

			allocations = append(allocations, poolAllocation{
				pool: item.GetName(), node: node, prefix: prefix,
			})
		}
	}

	return allocations, nil
}

// poolNodeProbe asserts every pool allocation names a node that still exists: an allocation for a
// node that is gone is the node-level form of a leaked address.
func poolNodeProbe(namespace string) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		allocations, err := poolAllocations(ctx, env, namespace)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		if len(allocations) == 0 {
			result.Status = StatusBlocked
			result.Detail = fmt.Sprintf("no CIDRPool allocation in %s: nothing to check", namespace)

			return result
		}

		nodeNames, err := clusterNodeNames(ctx, env)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		dangling := []string{}
		observed := make([]string, 0, len(allocations))

		for _, allocation := range allocations {
			observed = append(observed, fmt.Sprintf("%s@%s=%s", allocation.pool, allocation.node, allocation.prefix))

			if _, found := nodeNames[allocation.node]; !found {
				dangling = append(dangling, allocation.node)
			}
		}

		result.HostArtifact = "cidrpool allocations: " + strings.Join(observed, ", ")

		if len(dangling) > 0 {
			result.Status = StatusFail
			result.Detail = "allocation for node(s) that no longer exist: " + strings.Join(dangling, ", ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("%d allocations, every one names a live node", len(allocations))

		return result
	}
}

// clusterNodeNames returns the set of node names in the cluster.
func clusterNodeNames(ctx context.Context, env *Env) (map[string]struct{}, error) {
	nodes, err := env.Client.CoreV1Interface.Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("cannot list nodes: %w", err)
	}

	names := make(map[string]struct{}, len(nodes.Items))

	for _, node := range nodes.Items {
		names[node.Name] = struct{}{}
	}

	return names, nil
}

// planeRouteProbe asserts the node carries the per-node prefix route each pool handed it. Without
// the route the address exists on paper and not on the wire.
func planeRouteProbe(namespace string) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		allocations, err := poolAllocations(ctx, env, namespace)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		expected := []string{}

		for _, allocation := range allocations {
			if allocation.node == env.Host.Node() && allocation.prefix != "" {
				expected = append(expected, allocation.prefix)
			}
		}

		if len(expected) == 0 {
			result.Status = StatusBlocked
			result.Detail = fmt.Sprintf("no CIDRPool allocation names node %q", env.Host.Node())

			return result
		}

		routes, err := env.Host.Read(ctx, "ip route show")
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		missing := []string{}

		for _, prefix := range expected {
			if !strings.Contains(routes, prefix) {
				missing = append(missing, prefix)
			}
		}

		result.HostArtifact = "expected prefixes on " + env.Host.Node() + ": " + strings.Join(expected, ", ")

		if len(missing) > 0 {
			result.Status = StatusFail
			result.Detail = "no route for allocated prefix(es): " + strings.Join(missing, ", ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("%d allocated prefix(es) routed on the node", len(expected))

		return result
	}
}
