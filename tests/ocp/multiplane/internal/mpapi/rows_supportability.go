package mpapi

import "fmt"

// BuildSupportabilityRows builds the runnable TC-RH-042 row set.
func BuildSupportabilityRows(env *Env) ([]Row, error) {
	if env == nil || env.Profile == nil {
		return nil, fmt.Errorf("the supportability case needs a topology profile")
	}

	refs := unsupportedTestObjects(env)

	return RowsWithSpecs(SupportabilityCatalog(), func(spec RowSpec) (map[Layer]ProbeFunc, error) {
		return supportabilityRowProbes(spec, refs)
	})
}

// unsupportedTestObjects returns the objects an undeclared field is attempted against.
func unsupportedTestObjects(env *Env) []ObjRef {
	inputs := newAPIInputs(env.Profile, env.NodeOverride)
	refs := []ObjRef{}

	for _, build := range []func() (ObjRef, error){inputs.poolConfigRef, inputs.nicClusterPolicyRef} {
		ref, err := build()
		if err != nil {
			continue
		}

		refs = append(refs, ref)
	}

	return refs
}

// supportabilityRowProbes returns the probes for one supportability row.
func supportabilityRowProbes(spec RowSpec, refs []ObjRef) (map[Layer]ProbeFunc, error) {
	switch spec.ID {
	case "C42.1":
		return map[Layer]ProbeFunc{LayerConsumer: unknownFieldProbe(refs)}, nil
	case "C42.2":
		return map[Layer]ProbeFunc{LayerConsumer: unsupportedKnownFieldProbe()}, nil
	case "C42.3":
		return map[Layer]ProbeFunc{LayerConsumer: invalidValueProbe()}, nil
	case "C42.4":
		return map[Layer]ProbeFunc{LayerConsumer: silentNoopTrackedProbe()}, nil
	case "C42.5":
		return map[Layer]ProbeFunc{LayerConsumer: absentInputProbe()}, nil
	}

	return nil, fmt.Errorf("no probe builder for row %s", spec.ID)
}
