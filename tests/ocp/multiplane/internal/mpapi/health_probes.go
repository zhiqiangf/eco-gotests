package mpapi

import (
	"context"
	"fmt"
	"os"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// clusterOperatorGVR is the OpenShift cluster operator resource.
var clusterOperatorGVR = schema.GroupVersionResource{
	Group: "config.openshift.io", Version: "v1", Resource: "clusteroperators",
}

// primaryNetworkProbe asserts the cluster's primary network is healthy and every node is Ready. It is
// the L3 check for the isolation case: if the primary path is already degraded, a plane fault cannot
// be attributed to the plane.
func primaryNetworkProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerAccepted, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerAccepted}

		conditions, err := clusterOperatorConditions(ctx, env, networkOperatorCO)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		failing, observed := evaluateOperatorConditions(conditions)

		notReady, total, nodeErr := nodeReadiness(ctx, env)
		if nodeErr != nil {
			result.Status = StatusBlocked
			result.Detail = nodeErr.Error()

			return result
		}

		result.HostArtifact = fmt.Sprintf("clusteroperator/%s: %s; nodes=%d notReady=%d",
			networkOperatorCO, strings.Join(observed, ","), total, len(notReady))

		if len(failing) > 0 {
			result.Status = StatusFail
			result.Detail = "primary network degraded before any plane action: " + strings.Join(failing, ", ")

			return result
		}

		if len(notReady) > 0 {
			result.Status = StatusFail
			result.Detail = "node(s) not Ready: " + strings.Join(notReady, ", ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("network operator Available, not degraded or progressing; %d/%d nodes Ready",
			total-len(notReady), total)

		return result
	}
}

// evaluateOperatorConditions returns the failing conditions and the full list for the artifact.
func evaluateOperatorConditions(conditions []condition) ([]string, []string) {
	failing := []string{}
	observed := make([]string, 0, len(conditions))

	for _, condition := range conditions {
		observed = append(observed, condition.Type+"="+condition.Status)

		switch condition.Type {
		case "Available":
			if condition.Status != "True" {
				failing = append(failing, "Available="+condition.Status)
			}
		case "Degraded", "Progressing":
			if condition.Status == "True" {
				failing = append(failing, condition.Type+"=True")
			}
		}
	}

	return failing, observed
}

// nodeReadiness returns the nodes whose Ready condition is not True, and the total node count.
func nodeReadiness(ctx context.Context, env *Env) ([]string, int, error) {
	nodes, err := env.Client.CoreV1Interface.Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, 0, fmt.Errorf("cannot list nodes: %w", err)
	}

	notReady := []string{}

	for _, node := range nodes.Items {
		for _, condition := range node.Status.Conditions {
			if condition.Type == "Ready" && condition.Status != "True" {
				notReady = append(notReady, node.Name)
			}
		}
	}

	return notReady, len(nodes.Items), nil
}

// condition is the type and status of one operator condition.
type condition struct {
	Type   string
	Status string
}

// clusterOperatorConditions reads the conditions of an OpenShift cluster operator.
func clusterOperatorConditions(ctx context.Context, env *Env, name string) ([]condition, error) {
	object, err := env.Client.Interface.Resource(clusterOperatorGVR).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("cannot read clusteroperator %s: %w", name, err)
	}

	raw, _, err := unstructured.NestedSlice(object.Object, "status", "conditions")
	if err != nil {
		return nil, fmt.Errorf("clusteroperator %s has no readable conditions: %w", name, err)
	}

	conditions := make([]condition, 0, len(raw))

	for _, entry := range raw {
		fields, ok := entry.(map[string]any)
		if !ok {
			continue
		}

		kind, _ := fields["type"].(string)
		status, _ := fields["status"].(string)
		conditions = append(conditions, condition{Type: kind, Status: status})
	}

	return conditions, nil
}

// tftLaneProbe records the tft-ovnk lane result as evidence for the isolation case. Its absence is
// never a failure: the case records Partial and names the missing lane, so a target-lane gap cannot
// masquerade as a multiplane defect.
func tftLaneProbe(artifactPath string) ProbeFunc {
	return func(_ context.Context, _ *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}

		if artifactPath == "" {
			result.Status = StatusNotRun
			result.Detail = "no " + tftLaneName + " artifact configured; the isolation case records Partial until " +
				"the lane produces one for this profile revision"

			return result
		}

		if _, err := os.Stat(artifactPath); err != nil {
			result.Status = StatusNotRun
			result.Detail = fmt.Sprintf("no %s artifact at %q; recording Partial rather than failing for its absence",
				tftLaneName, artifactPath)

			return result
		}

		result.Status = StatusPass
		result.HostArtifact = fmt.Sprintf("%s artifact: %s", tftLaneName, artifactPath)
		result.Detail = "the isolation lane produced an artifact for this run; its verdict is recorded by the lane job"

		return result
	}
}
