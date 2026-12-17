package mpapi

import "fmt"

// BuildDiagnosticsRows builds the runnable TC-RH-040 row set. The bundle must already be collected: these
// rows read it, never the cluster, so a stored bundle can be re-checked later.
func BuildDiagnosticsRows(env *Env) ([]Row, error) {
	if env == nil || env.Bundle == nil {
		return nil, fmt.Errorf("the diagnostics case needs a collected bundle")
	}

	return RowsWithSpecs(DiagnosticsCatalog(), diagnosticsRowProbes)
}

// diagnosticsRowProbes returns the probes for one diagnostics row.
func diagnosticsRowProbes(spec RowSpec) (map[Layer]ProbeFunc, error) {
	switch spec.ID {
	case "C40.1":
		return map[Layer]ProbeFunc{LayerConsumer: bundleIndexProbe()}, nil
	case "C40.2":
		return map[Layer]ProbeFunc{LayerConsumer: evidenceProbe(redHatRequirements(), "Red Hat")}, nil
	case "C40.3":
		return map[Layer]ProbeFunc{LayerConsumer: evidenceProbe(nvidiaRequirements(), "NVIDIA")}, nil
	case "C40.4":
		return map[Layer]ProbeFunc{LayerConsumer: evidenceProbe(hostRequirements(), "host")}, nil
	case "C40.5":
		return map[Layer]ProbeFunc{LayerConsumer: attributionProbe()}, nil
	case "C40.6":
		return map[Layer]ProbeFunc{LayerConsumer: bundleSafetyProbe()}, nil
	}

	return nil, fmt.Errorf("no probe builder for row %s", spec.ID)
}
