package mpapi

import (
	"context"
	"fmt"
)

// Row is one matrix row with the probes that can run against the environment in hand.
type Row struct {
	Spec   RowSpec
	Probes map[Layer]ProbeFunc
}

// Run probes every layer the row has a probe for, then decides the verdict. Layers without a probe
// are recorded as not-run rather than assumed to pass.
func (row Row) Run(ctx context.Context, env *Env) RowResult {
	result := RowResult{
		Case: row.Spec.Case, ID: row.Spec.ID, Field: row.Spec.Field, Producer: row.Spec.Producer,
		Consumer: row.Spec.Consumer, Control: row.Spec.Control,
		Blocker: row.Spec.Tracker, FailSilentIssue: row.Spec.FailSilentIssue,
	}

	probed := make([]LayerResult, 0, len(row.Probes))

	for _, layer := range Layers {
		probe, found := row.Probes[layer]
		if !found {
			// Recorded for the evidence array only. A row that deliberately probes one layer is
			// not "partial": the verdict is decided on the layers the row set out to probe.
			result.Layers = append(result.Layers, LayerResult{
				Layer:  layer,
				Status: StatusNotRun,
				Detail: "no probe for this layer in this run",
			})

			continue
		}

		layerResult := probe(ctx, env)
		layerResult.Layer = layer
		result.Layers = append(result.Layers, layerResult)
		probed = append(probed, layerResult)
	}

	result.Verdict = Evaluate(probed)

	return result
}

// RunAll runs every row in order and returns the results as one array for the evidence file.
func RunAll(ctx context.Context, rows []Row, env *Env) []RowResult {
	results := make([]RowResult, 0, len(rows))

	for _, row := range rows {
		results = append(results, row.Run(ctx, env))
	}

	return results
}

// RowsWithSpecs pairs a catalog with a probe builder. It fails when the builder drops or invents a
// row, which is the offline guard against a matrix that quietly loses coverage.
func RowsWithSpecs(specs []RowSpec, build func(spec RowSpec) (map[Layer]ProbeFunc, error)) ([]Row, error) {
	rows := make([]Row, 0, len(specs))

	for _, spec := range specs {
		probes, err := build(spec)
		if err != nil {
			return nil, fmt.Errorf("cannot build probes for row %s: %w", spec.ID, err)
		}

		rows = append(rows, Row{Spec: spec, Probes: probes})
	}

	return rows, nil
}
