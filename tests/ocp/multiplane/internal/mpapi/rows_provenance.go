package mpapi

import "fmt"

// BuildProvenanceRows builds the runnable TC-RH-041 row set.
func BuildProvenanceRows(env *Env) ([]Row, error) {
	if env == nil || env.Profile == nil {
		return nil, fmt.Errorf("the provenance case needs a topology profile")
	}

	return RowsWithSpecs(ProvenanceCatalog(), provenanceRowProbes)
}

// provenanceRowProbes returns the probes for one provenance row.
func provenanceRowProbes(spec RowSpec) (map[Layer]ProbeFunc, error) {
	switch spec.ID {
	case "C41.1":
		return map[Layer]ProbeFunc{LayerConsumer: identityProbe()}, nil
	case "C41.2":
		return map[Layer]ProbeFunc{LayerConsumer: operatorProbe()}, nil
	case "C41.3":
		return map[Layer]ProbeFunc{LayerConsumer: digestProbe()}, nil
	case "C41.4":
		return map[Layer]ProbeFunc{LayerConsumer: schemaProbe()}, nil
	case "C41.5":
		return map[Layer]ProbeFunc{LayerConsumer: nodeProbe()}, nil
	case "C41.6":
		return map[Layer]ProbeFunc{LayerConsumer: driftProbe()}, nil
	}

	return nil, fmt.Errorf("no probe builder for row %s", spec.ID)
}
