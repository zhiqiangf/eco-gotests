package mpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/clients"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

// Env is everything a probe may read: the cluster client, the frozen profile and the host reader.
type Env struct {
	Client  *clients.Settings
	Profile *Profile
	Host    *Host
	// NodeOverride is the node the operator asked for, if any; empty picks the profile's first worker.
	NodeOverride string
	// Bundle is the diagnosis bundle a collection case produced; nil for cases that collect nothing.
	Bundle *Bundle
	// ProfilePath is the topology profile file the run was pointed at. Baselines and the
	// provenance contract resolve relative to its directory.
	ProfilePath string
}

// ObjRef names one object the profile owns, with the GVR needed to read it dynamically.
type ObjRef struct {
	GVR       schema.GroupVersionResource
	Namespace string
	Name      string
}

// ProbeFunc probes one layer and returns its result. It must never write to the cluster.
type ProbeFunc func(ctx context.Context, env *Env) LayerResult

// requireClient fails fast when a probe has no cluster client, so an offline or dry run reports
// Blocked for an API probe instead of panicking.
func (env *Env) requireClient() error {
	if env == nil || env.Client == nil {
		return fmt.Errorf("no cluster client: this probe reads the API server")
	}

	return nil
}

// notApplicable returns a probe that records why a layer does not apply to a row.
func notApplicable(layer Layer, reason string) ProbeFunc {
	return func(_ context.Context, _ *Env) LayerResult {
		return LayerResult{Layer: layer, Status: StatusNotApplicable, Detail: reason}
	}
}

// fieldDeclared is the L1 probe: is the field present in the schema the shipped operator installed?
//
// The operator's Go type is not inspectable at run time, so the installed CRD schema stands in for
// it. That is a proxy, and the row records the operator version next to the verdict so a CSV and
// CRD that disagree are visible rather than silent.
func fieldDeclared(ref ObjRef, path []string) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerAPIType, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerAPIType}

		schemaPaths, err := crdSchemaPaths(ctx, env.Client, ref.GVR)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		result.Detail = fmt.Sprintf("CRD %s declares: %s", crdName(ref.GVR), strings.Join(schemaPaths, ", "))

		if containsPath(schemaPaths, path) {
			result.Status = StatusPass

			return result
		}

		result.Status = StatusFail

		return result
	}
}

// crdSchemaPaths returns the dotted property paths reachable from the served version's spec.
func crdSchemaPaths(
	ctx context.Context, apiClient *clients.Settings, gvr schema.GroupVersionResource,
) ([]string, error) {
	crd, err := apiClient.Interface.Resource(crdGVR).Get(ctx, crdName(gvr), metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("cannot read CRD %s: %w", crdName(gvr), err)
	}

	versions, _, err := unstructured.NestedSlice(crd.Object, "spec", "versions")
	if err != nil {
		return nil, fmt.Errorf("CRD %s has no readable versions: %w", crdName(gvr), err)
	}

	for _, version := range versions {
		versionMap, ok := version.(map[string]any)
		if !ok || versionMap["name"] != gvr.Version {
			continue
		}

		root, _, err := unstructured.NestedMap(versionMap, "schema", "openAPIV3Schema")
		if err != nil {
			return nil, fmt.Errorf("CRD %s version %s has no schema: %w", crdName(gvr), gvr.Version, err)
		}

		var paths []string

		collectPaths(root, "", &paths)

		return paths, nil
	}

	return nil, fmt.Errorf("CRD %s does not serve version %s", crdName(gvr), gvr.Version)
}

// collectPaths walks a structural schema and records dotted property paths, stopping at "type".
func collectPaths(schema map[string]any, prefix string, paths *[]string) {
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		return
	}

	for name, raw := range properties {
		child, ok := raw.(map[string]any)
		if !ok {
			continue
		}

		path := name
		if prefix != "" {
			path = prefix + "." + name
		}

		*paths = append(*paths, path)
		collectPaths(child, path, paths)
	}
}

func containsPath(paths []string, path []string) bool {
	wanted := strings.Join(path, ".")

	for _, candidate := range paths {
		if candidate == wanted {
			return true
		}
	}

	return false
}

func crdName(gvr schema.GroupVersionResource) string {
	return gvr.Resource + "." + gvr.Group
}

// crdGVR is the apiextensions v1 customresourcedefinitions resource.
var crdGVR = schema.GroupVersionResource{
	Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions",
}

// dryRunPatch is the L2 probe: will the API server accept the field, on this object, in this build?
//
// The patch is written against the object the profile already applied and is always sent with
// dry-run, so the probe proves schema and admission without persisting anything.
func dryRunPatch(ref ObjRef, merge map[string]any) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerCRDSchema, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerCRDSchema}

		patch, err := json.Marshal(merge)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		options := metav1.PatchOptions{
			DryRun:          []string{metav1.DryRunAll},
			FieldValidation: metav1.FieldValidationStrict,
		}

		_, err = env.Client.Interface.Resource(ref.GVR).Namespace(ref.Namespace).
			Patch(ctx, ref.Name, types.MergePatchType, patch, options)
		if err != nil {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("dry-run patch of %s/%s rejected: %v", ref.Namespace, ref.Name, err)

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("dry-run patch of %s/%s accepted with %s", ref.Namespace, ref.Name, string(patch))

		return result
	}
}

// statusConditions is the L3 probe: did the owner accept the object and report success?
func statusConditions(ref ObjRef) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerAccepted, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerAccepted}

		object, err := env.Client.Interface.Resource(ref.GVR).Namespace(ref.Namespace).
			Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("cannot read %s/%s: %v", ref.Namespace, ref.Name, err)

			return result
		}

		conditions, _, err := unstructured.NestedSlice(object.Object, "status", "conditions")
		if err != nil || len(conditions) == 0 {
			// Two different facts look the same here. If the served schema declares no
			// status.conditions at all, this layer has nothing to read on any cluster and must
			// not make the row Partial forever; if it does declare them, an empty list means the
			// controller has reported nothing yet and the layer really was not run.
			declared, declaredErr := crdSchemaPaths(ctx, env.Client, ref.GVR)
			if declaredErr == nil && !containsPath(declared, []string{"status", "conditions"}) {
				result.Status = StatusNotApplicable
				result.Detail = fmt.Sprintf(
					"CRD %s declares no status.conditions; this layer has nothing to read", crdName(ref.GVR))

				return result
			}

			result.Status = StatusNotRun
			result.Detail = fmt.Sprintf("%s/%s reports no status conditions", ref.Namespace, ref.Name)

			return result
		}

		result.Status, result.Detail = evaluateConditions(conditions)

		return result
	}
}

func evaluateConditions(conditions []any) (Status, string) {
	var summary []string

	failed := false

	for _, raw := range conditions {
		condition, ok := raw.(map[string]any)
		if !ok {
			continue
		}

		kind, _ := condition["type"].(string)
		value, _ := condition["status"].(string)
		reason, _ := condition["reason"].(string)
		message, _ := condition["message"].(string)

		summary = append(summary, fmt.Sprintf("%s=%s(%s)", kind, value, reason))

		if value == "False" && kind != "Available" {
			failed = true
		}

		if strings.EqualFold(reason, "Failed") || strings.EqualFold(reason, "Error") {
			failed = true
		}

		if failed && message != "" {
			return StatusFail, fmt.Sprintf("%s; %s", strings.Join(summary, ","), message)
		}
	}

	if failed {
		return StatusFail, strings.Join(summary, ",")
	}

	return StatusPass, strings.Join(summary, ",")
}

// watchScope is the L5 probe: does the object sit in a namespace the owning operator watches?
func watchScope(ref ObjRef, operatorNamespace, operatorDeployment string) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerWatchScope, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerWatchScope}

		deployment, err := env.Client.AppsV1Interface.Deployments(operatorNamespace).
			Get(ctx, operatorDeployment, metav1.GetOptions{})
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = fmt.Sprintf("cannot read deployment %s/%s: %v", operatorNamespace, operatorDeployment, err)

			return result
		}

		scope := watchedNamespaces(deployment)

		watched := scope
		if watched == "" {
			watched = "all namespaces"
		}

		result.Detail = fmt.Sprintf("operator %s/%s watches %s; object namespace %q",
			operatorNamespace, operatorDeployment, watched, ref.Namespace)

		if scope == "" || scope == "all" || scope == ref.Namespace {
			result.Status = StatusPass

			return result
		}

		result.Status = StatusFail

		return result
	}
}

// watchedNamespaces reads the operator's watch scope from its environment and arguments.
func watchedNamespaces(deployment *appsv1.Deployment) string {
	for _, container := range deployment.Spec.Template.Spec.Containers {
		for _, envVar := range container.Env {
			if envVar.Name == "WATCH_NAMESPACE" && envVar.Value != "" {
				return envVar.Value
			}
		}

		for _, argument := range container.Args {
			if value, found := strings.CutPrefix(argument, "--namespace="); found {
				return value
			}
		}
	}

	return ""
}
