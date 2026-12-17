package mpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// patchDryRun sends a merge patch with dry-run and strict field validation, and returns the API server's
// answer. It persists nothing: a probe may only learn whether the input is refused, never create state.
func patchDryRun(ctx context.Context, env *Env, ref ObjRef, merge map[string]any) (bool, string, error) {
	patch, err := json.Marshal(merge)
	if err != nil {
		return false, "", fmt.Errorf("cannot render the patch: %w", err)
	}

	options := metav1.PatchOptions{
		DryRun:          []string{metav1.DryRunAll},
		FieldValidation: metav1.FieldValidationStrict,
	}

	_, err = env.Client.Interface.Resource(ref.GVR).Namespace(ref.Namespace).
		Patch(ctx, ref.Name, types.MergePatchType, patch, options)
	if err == nil {
		return false, "", nil
	}

	return true, err.Error(), nil
}

// unknownFieldProbe is the first half of TC-RH-042: an input the schema does not declare must be refused
// and named. An API server that accepts and prunes it is the mechanism by which a lab "configures" a
// field that does nothing.
func unknownFieldProbe(refs []ObjRef) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		if len(refs) == 0 {
			result.Status = StatusBlocked
			result.Detail = "the profile names no object to test an unsupported field against"

			return result
		}

		observed := []string{}
		accepted := []string{}

		for _, ref := range refs {
			rejected, message, err := patchDryRun(ctx, env, ref, map[string]any{
				"spec": map[string]any{unsupportedFieldName: "true"},
			})
			if err != nil {
				result.Status = StatusBlocked
				result.Detail = err.Error()

				return result
			}

			observed = append(observed, fmt.Sprintf("%s/%s rejected=%t", ref.GVR.Resource, ref.Name, rejected))

			if !rejected {
				accepted = append(accepted, ref.GVR.Resource+"/"+ref.Name)

				continue
			}

			if !strings.Contains(message, unsupportedFieldName) && !strings.Contains(message, "unknown field") {
				accepted = append(accepted, fmt.Sprintf("%s/%s (refused, but the error does not name the field: %s)",
					ref.GVR.Resource, ref.Name, firstLine(message)))
			}
		}

		result.HostArtifact = strings.Join(observed, "; ")

		if len(accepted) > 0 {
			result.Status = StatusFail
			result.Detail = "an input the schema does not declare was not refused by name: " +
				strings.Join(accepted, "; ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("%d objects refused an undeclared field and named it", len(refs))

		return result
	}
}

// unsupportedFieldName is a field no Red Hat CRD declares. It must never be accepted.
const unsupportedFieldName = "ecogotestsUnsupportedField"

// unsupportedKnownFieldProbe is the second half: a field that the plan documents as unsupported must be
// refused rather than accepted and ignored. Where the build does declare it, the row is Not Applicable -
// the field is supported there and belongs to the field matrix instead.
func unsupportedKnownFieldProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		ref, err := newAPIInputs(env.Profile, env.NodeOverride).poolConfigRef()
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		path := []string{"spec", "ovsHardwareOffloadConfig", "otherConfig"}

		schemaPaths, err := crdSchemaPaths(ctx, env.Client, ref.GVR)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		if containsPath(schemaPaths, path) {
			result.Status = StatusNotApplicable
			result.Detail = fmt.Sprintf("%s declares %s in this build, so it is supported here and belongs to "+
				"TC-RH-010", crdName(ref.GVR), strings.Join(path, "."))

			return result
		}

		rejected, message, err := patchDryRun(ctx, env, ref, map[string]any{
			"spec": map[string]any{"ovsHardwareOffloadConfig": map[string]any{
				"otherConfig": map[string]string{"doca-init": "true"},
			}},
		})
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		result.HostArtifact = fmt.Sprintf("dry-run patch of %s/%s with otherConfig rejected=%t: %s",
			ref.GVR.Resource, ref.Name, rejected, firstLine(message))

		if !rejected {
			result.Status = StatusFail
			result.Detail = "an unsupported field was accepted, so nothing downstream can tell it was ignored"

			return result
		}

		result.Status = StatusPass
		result.Detail = "the documented-unsupported field is refused by the API server, not silently ignored"

		return result
	}
}

// invalidValueProbe requires a supported field to refuse a value outside its contract.
func invalidValueProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		ref, err := newAPIInputs(env.Profile, env.NodeOverride).poolConfigRef()
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		schemaPaths, err := crdSchemaPaths(ctx, env.Client, ref.GVR)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		if !containsPath(schemaPaths, []string{"spec", "rdmaMode"}) {
			result.Status = StatusNotApplicable
			result.Detail = fmt.Sprintf("%s declares no spec.rdmaMode in this build", crdName(ref.GVR))

			return result
		}

		rejected, message, err := patchDryRun(ctx, env, ref, map[string]any{
			"spec": map[string]any{"rdmaMode": "ecogotests-not-a-mode"},
		})
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		result.HostArtifact = fmt.Sprintf("dry-run patch of %s/%s with rdmaMode=ecogotests-not-a-mode rejected=%t: %s",
			ref.GVR.Resource, ref.Name, rejected, firstLine(message))

		if !rejected {
			result.Status = StatusFail
			result.Detail = "a value outside the field's contract was accepted"

			return result
		}

		result.Status = StatusPass
		result.Detail = "a value outside the field's contract is refused"

		return result
	}
}

// silentNoopTrackedProbe is the offline half: every field the suite has measured as accepted-and-ignored
// must name a public tracker, so the silent class cannot be recorded and forgotten.
func silentNoopTrackedProbe() ProbeFunc {
	return func(_ context.Context, _ *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}

		silent := silentRows(FieldMatrixCatalog())
		untracked := untrackedSilentRows(FieldMatrixCatalog())

		result.HostArtifact = "field matrix rows recorded as accepted-and-ignored: " + strings.Join(silent, ",")

		if len(silent) == 0 {
			result.Status = StatusNotApplicable
			result.Detail = "the field matrix records no silent no-op in this build"

			return result
		}

		if len(untracked) > 0 {
			result.Status = StatusFail
			result.Detail = "silent no-op with no public tracker, so nothing will fix it: " +
				strings.Join(untracked, ", ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("%d silent no-op row(s) each name a public tracker", len(silent))

		return result
	}
}

// silentRows returns the rows the field matrix records as accepted-and-ignored.
func silentRows(specs []RowSpec) []string {
	silent := []string{}

	for _, spec := range specs {
		if spec.ExpectedVerdict == VerdictFailSilent || spec.Expected[LayerConsumer] == StatusFailSilent {
			silent = append(silent, spec.ID)
		}
	}

	return silent
}

// untrackedSilentRows returns the silent rows that name no public tracker.
func untrackedSilentRows(specs []RowSpec) []string {
	untracked := []string{}

	for _, spec := range specs {
		if spec.ExpectedVerdict != VerdictFailSilent && spec.Expected[LayerConsumer] != StatusFailSilent {
			continue
		}

		if spec.FailSilentIssue == "" {
			untracked = append(untracked, spec.ID)
		}
	}

	return untracked
}

// absentInputProbe is the harness self-test: an input that is not there must be Blocked with its name,
// never a pass. A suite that turns absence into a pass is the same defect as a controller that ignores a
// field, one layer up.
func absentInputProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		inputs := newAPIInputs(env.Profile, env.NodeOverride)

		name := inputs.interfaceNamePolicy
		if name == "" {
			result.Status = StatusBlocked
			result.Detail = "the profile names no interface-name policy, so there is no absent object to read"

			return result
		}

		probe := fieldDeclared(
			ObjRef{GVR: GVRNicInterfaceNameTemplate, Namespace: inputs.nnoNamespace, Name: name}, []string{"spec"})
		seen := probe(ctx, env)

		result.HostArtifact = fmt.Sprintf("reading %s: %s", name, firstLine(seen.Detail))

		if seen.Status == StatusPass {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("an object that does not exist on this cluster was reported as present: %s",
				crdName(GVRNicInterfaceNameTemplate))

			return result
		}

		if seen.Status != StatusBlocked {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("an absent input produced %s instead of Blocked: %s", seen.Status, seen.Detail)

			return result
		}

		result.Status = StatusPass
		result.Detail = "an absent input is reported Blocked and names the object, not Pass"

		return result
	}
}

// firstLine keeps an API error readable in a one-line artifact.
func firstLine(message string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(message), "\n")

	if len(line) > 200 {
		return line[:200] + "..."
	}

	return line
}
