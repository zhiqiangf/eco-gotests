package mpapi

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	pod2 "github.com/rh-ecosystem-edge/eco-goinfra/pkg/pod"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/internal/execoutput"
)

// railNetworksAnnotation is the Multus annotation naming a pod's secondary networks.
const railNetworksAnnotation = "k8s.v1.cni.cncf.io/networks"

// routeEntry is one route read from inside a pod netns.
type routeEntry struct {
	Destination string
	Dev         string
	Via         string
	OnLink      bool
}

// PodNetnsFacts is what a rail pod actually sees: the workload-visible half of the C21.3 split.
type PodNetnsFacts struct {
	Pod          string       `json:"pod"`
	PodStarted   string       `json:"podStarted"`
	Interface    string       `json:"interface"`
	Address      string       `json:"address"`
	Routes       []routeEntry `json:"routes"`
	Neighbours   []string     `json:"neighbours"`
	PoolGateways []string     `json:"poolGateways"`
}

// railPodDiscovery finds a rail-attached pod on the data node. The read-only run never creates one;
// a row that finds none reports Blocked and names what is missing, because the workload is the input.
func railPodDiscovery(ctx context.Context, env *Env) (*corev1.Pod, error) {
	if err := env.requireClient(); err != nil {
		return nil, err
	}

	pods, err := env.Client.CoreV1Interface.Pods(corev1.NamespaceDefault).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("cannot list pods in default: %w", err)
	}

	for index := range pods.Items {
		pod := &pods.Items[index]
		if pod.Spec.NodeName != env.Host.Node() {
			continue
		}

		networks := pod.Annotations[railNetworksAnnotation]
		if !strings.Contains(networks, "rail") {
			continue
		}

		if pod.Status.Phase != corev1.PodRunning {
			continue
		}

		return pod, nil
	}

	return nil, fmt.Errorf("no running rail-attached pod on node %q (annotation %q naming a rail network); "+
		"a workload is this row's input - NHE-2691's crash run creates one", env.Host.Node(),
		railNetworksAnnotation)
}

// execInPod runs one command inside a pod container and returns stdout.
func execInPod(env *Env, pod *corev1.Pod, command []string) (string, error) {
	builder, err := pod2.Pull(env.Client, pod.Name, pod.Namespace)
	if err != nil {
		return "", fmt.Errorf("cannot pull pod %s/%s: %w", pod.Namespace, pod.Name, err)
	}

	buffer, err := builder.ExecCommand(command)
	if err != nil {
		return "", fmt.Errorf("exec %v in %s/%s failed: %w; output: %s", command, pod.Namespace, pod.Name,
			err, strings.TrimSpace(buffer.String()))
	}

	// Remote exec returns ANSI codes and CRs around command output on this
	// platform; without normalization a parsed field carries an escape
	// sequence and stops comparing equal ("192.168.14.30" != "\x1b[0m192.168.14.30").
	return execoutput.Normalize(buffer.String()), nil
}

// parsePodRoutes parses `ip route` output into entries.
func parsePodRoutes(output string) []routeEntry {
	entries := []routeEntry{}

	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 1 || fields[0] == "" {
			continue
		}

		entry := routeEntry{Destination: fields[0]}

		for index := 1; index < len(fields); index++ {
			switch fields[index] {
			case "via":
				if index+1 < len(fields) {
					entry.Via = fields[index+1]
				}
			case "dev":
				if index+1 < len(fields) {
					entry.Dev = fields[index+1]
				}
			case "onlink", "on-link":
				entry.OnLink = true
			case "scope":
				if index+1 < len(fields) && fields[index+1] == "link" && entry.Destination != "default" {
					entry.OnLink = true
				}
			}
		}

		entries = append(entries, entry)
	}

	return entries
}

// routeViaGateway reports whether the destination is routed through one of the pool's gateway IPs.
func routeViaGateway(entry routeEntry, gateways []string) bool {
	for _, gateway := range gateways {
		if entry.Via == gateway {
			return true
		}
	}

	return false
}

// poolGatewaysForNode returns the gateway IPs the pools assign to the data node's allocations.
func poolGatewaysForNode(ctx context.Context, env *Env, namespace string) ([]string, error) {
	allocations, err := poolAllocations(ctx, env, namespace)
	if err != nil {
		return nil, err
	}

	gateways := []string{}

	for _, allocation := range allocations {
		if allocation.node == env.Host.Node() && allocation.prefix != "" {
			// The gateway sits at gatewayIndex of each allocation; the pool's declared gateway
			// is read from the CIDRPool spec rather than assumed.
			gateways = append(gateways, allocationGateway(ctx, env, namespace, allocation)...)
		}
	}

	return gateways, nil
}

// allocationGateway reads the gateway the pool assigns for one allocation from the pool spec.
func allocationGateway(ctx context.Context, env *Env, namespace string, allocation poolAllocation) []string {
	pool, err := env.Client.Interface.Resource(GVRCIDRPool).Namespace(namespace).
		Get(ctx, allocation.pool, metav1.GetOptions{})
	if err != nil {
		return nil
	}

	static, _, _ := unstructNestedSlice(pool.Object, "spec", "staticAllocations")

	for _, entry := range static {
		fields, ok := entry.(map[string]any)
		if !ok {
			continue
		}

		node, _ := fields["nodeName"].(string)
		if node != allocation.node {
			continue
		}

		gateway, _ := fields["gateway"].(string)

		return []string{gateway}
	}

	return nil
}

// railPodReachabilityProbe is C21.5: what a rail pod actually sees. It execs into a discovered
// rail-attached pod - read-only, the same permission the TC-RH-032 runner grants - and reads its
// routes and neighbours. The verdict separates three states the host-side C21.3 cannot see:
// routes via the pool's gateway (Pass), routes injected per-pod without a gateway (Pass via
// workaround - dies with the pod), and no routes at all (the original gap).
func railPodReachabilityProbe(options CNIOptions) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		pod, err := railPodDiscovery(ctx, env)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		facts := PodNetnsFacts{Pod: pod.Namespace + "/" + pod.Name}
		if pod.Status.StartTime != nil {
			facts.PodStarted = pod.Status.StartTime.UTC().Format(time.RFC3339)
		}

		routesOut, err := execInPod(env, pod, []string{"ip", "route"})
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = fmt.Sprintf("cannot read the pod's routes: %v", err)

			return result
		}

		facts.Routes = parsePodRoutes(routesOut)

		neighOut, neighErr := execInPod(env, pod, []string{"ip", "neigh", "show"})
		if neighErr == nil {
			facts.Neighbours = strings.Fields(strings.ReplaceAll(neighOut, "\n", " "))
		}

		gateways, gatewayErr := poolGatewaysForNode(ctx, env, options.NVIPAMNamespace)
		if gatewayErr != nil {
			result.Status = StatusBlocked
			result.Detail = fmt.Sprintf("cannot read the pool's gateways: %v", gatewayErr)

			return result
		}

		facts.PoolGateways = gateways

		result.HostArtifact = fmt.Sprintf("pod %s (started %s): routes=[%s] neighbours=%s gateways=%s",
			facts.Pod, facts.PodStarted, describeRoutes(facts.Routes),
			strings.Join(facts.Neighbours[:clampNeighbours(len(facts.Neighbours))], ","),
			strings.Join(gateways, ","))

		// Find the cross-node route: the pool's declared routes cover the rail /26 and the /24.
		// A route to another node's block via a pool gateway is the fix working; the same
		// prefix on-link with no gateway is the workaround; absent is the original gap.
		crossRoutes := crossNodeRoutes(facts.Routes)

		if len(crossRoutes) == 0 {
			result.Status = StatusFail
			result.Detail = "the rail pod has no route beyond its own block: the workload sees the " +
				"original C21.3 gap from inside"

			return result
		}

		for _, entry := range crossRoutes {
			if routeViaGateway(entry, gateways) {
				result.Status = StatusPass
				result.Detail = fmt.Sprintf("the pool distributes the route to the pod: %s via %s",
					entry.Destination, entry.Via)

				return result
			}
		}

		result.Status = StatusBlocked
		result.Detail = "cross-node routes are present but none goes via a pool gateway; recording " +
			"Pass via workaround requires the injected-route shape to be recognised - see the note"

		return result
	}
}

// crossNodeRoutes returns routes to prefixes wider than a single /27 (the pool's /26 and /24
// declarations) - the routes that make another node's block reachable.
func crossNodeRoutes(routes []routeEntry) []routeEntry {
	cross := []routeEntry{}

	for _, entry := range routes {
		if entry.Destination == "default" {
			continue
		}

		if strings.HasSuffix(entry.Destination, "/26") || strings.HasSuffix(entry.Destination, "/24") {
			cross = append(cross, entry)
		}
	}

	return cross
}

// describeRoutes renders the pod's route table compactly for the artifact.
func describeRoutes(routes []routeEntry) string {
	parts := make([]string, 0, len(routes))

	for _, entry := range routes {
		switch {
		case entry.Via != "":
			parts = append(parts, fmt.Sprintf("%s via %s dev %s", entry.Destination, entry.Via, entry.Dev))
		case entry.Dev != "":
			parts = append(parts, fmt.Sprintf("%s dev %s", entry.Destination, entry.Dev))
		default:
			parts = append(parts, entry.Destination)
		}
	}

	return strings.Join(parts, "; ")
}

// clampNeighbours bounds the neighbour list in the artifact to the first twelve entries.
func clampNeighbours(total int) int {
	if total > 12 {
		return 12
	}

	return total
}

// unstructNestedSlice reads a nested slice through the vendored unstructured helper.
func unstructNestedSlice(object map[string]any, fields ...string) ([]any, bool, error) {
	return unstructured.NestedSlice(object, fields...)
}
