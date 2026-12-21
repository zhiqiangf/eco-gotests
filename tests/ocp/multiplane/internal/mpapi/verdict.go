// Package mpapi implementss the multiplane boundary probe API: rows, per-layer probes,
// verdict logic, evidence and baseline handling.
package mpapi

import "fmt"

// Layer identifies one of the five verification layers defined for a boundary row.
type Layer string

const (
	// LayerAPIType asks whether the shipped operator declares the field at all.
	LayerAPIType Layer = "L1"
	// LayerCRDSchema asks whether the API server accepts the field.
	LayerCRDSchema Layer = "L2"
	// LayerAccepted asks whether the object applies and the controller reports success.
	LayerAccepted Layer = "L3"
	// LayerConsumer asks whether a daemon acts on the field on the host.
	LayerConsumer Layer = "L4"
	// LayerWatchScope asks whether the object lands where the acting controller watches.
	LayerWatchScope Layer = "L5"
)

// Layers is the canonical layer order. Verdicts are decided in this order.
var Layers = []Layer{LayerAPIType, LayerCRDSchema, LayerAccepted, LayerConsumer, LayerWatchScope}

// Status is the result of one layer probe.
type Status string

const (
	// StatusPass means the layer was probed and the field crossed it.
	StatusPass Status = "pass"
	// StatusFail means the layer was probed and the field did not cross it loudly.
	StatusFail Status = "fail"
	// StatusFailSilent means the field was accepted and nothing acted on it on the host.
	StatusFailSilent Status = "fail-silent"
	// StatusBlocked means the layer cannot be probed in this build, with a named dependency.
	StatusBlocked Status = "blocked"
	// StatusNotRun means the layer was deliberately not probed in this run.
	StatusNotRun Status = "not-run"
	// StatusNotApplicable means the layer does not apply to this row.
	StatusNotApplicable Status = "n/a"
)

// Verdict is the row-level result, using the vocabulary of the multiplane test plan.
type Verdict string

const (
	// VerdictPass means every probed layer crossed.
	VerdictPass Verdict = "Pass"
	// VerdictFail means a loud failure was observed.
	VerdictFail Verdict = "Fail"
	// VerdictFailSilent means the configuration was accepted and had no host effect.
	VerdictFailSilent Verdict = "Fail (silent)"
	// VerdictPartial means evidence is incomplete for a reason that is not a defect.
	VerdictPartial Verdict = "Partial"
	// VerdictPassWorkaround means the behaviour under test is present but was supplied by a
	// per-pod workaround rather than by the platform, so it dies with the pod. The plan's
	// vocabulary: "Pass via workaround" - never to be reported as a plain Pass.
	VerdictPassWorkaround Verdict = "Pass (via workaround)"
	// VerdictBlocked means a named dependency prevents a verdict.
	VerdictBlocked Verdict = "Blocked"
	// VerdictNotApplicable means the field does not exist in this operator lineage.
	VerdictNotApplicable Verdict = "Not Applicable"
	// VerdictNotRun means no layer was probed.
	VerdictNotRun Verdict = "Not Run"
	// VerdictUntrusted means a control row failed, so no other verdict of this run may be believed.
	VerdictUntrusted Verdict = "Untrusted"
)

// LayerResult is one probed layer: its status, the host artifact it read and the exact commands run.
type LayerResult struct {
	Layer        Layer    `json:"layer"`
	Status       Status   `json:"status"`
	Detail       string   `json:"detail,omitempty"`
	HostArtifact string   `json:"hostArtifact,omitempty"`
	Commands     []string `json:"commands,omitempty"`
}

// RowResult is one row of the matrix: what was probed, what came out and who owns a failure.
type RowResult struct {
	Case            string        `json:"case,omitempty"`
	ID              string        `json:"id"`
	Field           string        `json:"field"`
	Producer        string        `json:"producer,omitempty"`
	Consumer        string        `json:"consumer,omitempty"`
	Control         bool          `json:"control,omitempty"`
	Layers          []LayerResult `json:"layers"`
	Verdict         Verdict       `json:"verdict"`
	Blocker         string        `json:"blocker,omitempty"`
	FailSilentIssue string        `json:"failSilentIssue,omitempty"`
}

// layerByLayer indexes results so the decision does not depend on probe completion order.
func layerByLayer(results []LayerResult) map[Layer]LayerResult {
	indexed := make(map[Layer]LayerResult, len(results))

	for _, result := range results {
		indexed[result.Layer] = result
	}

	return indexed
}

// Evaluate turns per-layer results into the row verdict, following the matrix decision order:
// an undeclared field is not applicable, a schema rejection is a version gap (Blocked), a
// reconcile failure is loud, and an accepted field with no host effect is the silent class.
func Evaluate(results []LayerResult) Verdict {
	indexed := layerByLayer(results)

	if verdict, decided := gateVerdict(indexed); decided {
		return verdict
	}

	if verdict, decided := acceptedVerdict(indexed); decided {
		return verdict
	}

	if verdict, decided := consumerVerdict(indexed); decided {
		return verdict
	}

	if result, found := indexed[LayerWatchScope]; found && result.Status == StatusFail {
		return VerdictFail
	}

	return residualVerdict(indexed)
}

// gateVerdict decides the two layers that answer "does this field exist in this build": an absent
// field is Not Applicable, a schema rejection is a version gap rather than a defect.
func gateVerdict(indexed map[Layer]LayerResult) (Verdict, bool) {
	for _, layer := range []Layer{LayerAPIType, LayerCRDSchema} {
		result, found := indexed[layer]
		if !found {
			continue
		}

		if result.Status == StatusNotApplicable {
			return VerdictNotApplicable, true
		}

		if result.Status == StatusFail || result.Status == StatusBlocked {
			return VerdictBlocked, true
		}
	}

	return "", false
}

// acceptedVerdict decides the layer that answers "did the controller accept it".
func acceptedVerdict(indexed map[Layer]LayerResult) (Verdict, bool) {
	result, found := indexed[LayerAccepted]
	if !found || result.Status != StatusFail {
		return "", false
	}

	return VerdictFail, true
}

// consumerVerdict decides the layer that answers "did anything act on it on the host". This is the
// layer the matrix exists for: accepted, green reconcile, no host effect.
func consumerVerdict(indexed map[Layer]LayerResult) (Verdict, bool) {
	result, found := indexed[LayerConsumer]
	if !found {
		return "", false
	}

	if result.Status == StatusFailSilent {
		return VerdictFailSilent, true
	}

	if result.Status == StatusFail {
		return VerdictFail, true
	}

	if result.Status == StatusBlocked {
		return VerdictBlocked, true
	}

	return "", false
}

// residualVerdict decides the verdict when no layer rejected the field. It counts only the layers the
// row actually probed: a row that sets out to check one layer is not partial because the other four
// do not apply to it.
func residualVerdict(indexed map[Layer]LayerResult) Verdict {
	probed, missing, notApplicable := 0, 0, 0

	for _, result := range indexed {
		if result.Status == StatusNotRun {
			missing++

			continue
		}

		if result.Status == StatusNotApplicable {
			notApplicable++

			continue
		}

		probed++
	}

	if probed == 0 {
		// A row whose only probed layer does not apply to this build is Not Applicable, not Not Run:
		// "this field is supported here, so the negative check is unnecessary" is a verdict, and
		// reporting it as Not Run makes a complete run look incomplete.
		if notApplicable > 0 {
			return VerdictNotApplicable
		}

		return VerdictNotRun
	}

	if missing > 0 {
		return VerdictPartial
	}

	return VerdictPass
}

// CalibrationError reports which control rows did not pass, so the caller can refuse to trust
// every other verdict of the run.
func CalibrationError(results []RowResult) error {
	for _, result := range results {
		if !result.Control {
			continue
		}

		if result.Verdict != VerdictPass {
			return fmt.Errorf("control row %s (%s) reported %s, not Pass: the probe method itself is unproven",
				result.ID, result.Field, result.Verdict)
		}
	}

	return nil
}
