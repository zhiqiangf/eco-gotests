package mpapi

import "fmt"

// BuildPlatformRows builds the runnable TC-RH-001/002/003 row set.
func BuildPlatformRows(env *Env) ([]Row, error) {
	if env == nil || env.Profile == nil {
		return nil, fmt.Errorf("the platform cases need a topology profile")
	}

	node, err := env.Profile.DataNode(env.NodeOverride)
	if err != nil {
		return nil, err
	}

	return RowsWithSpecs(PlatformCatalog(), func(spec RowSpec) (map[Layer]ProbeFunc, error) {
		return platformRowProbes(spec, env, node.MCP)
	})
}

// platformRowProbes returns the probes for one platform row.
func platformRowProbes(spec RowSpec, env *Env, mcpName string) (map[Layer]ProbeFunc, error) {
	switch spec.ID {
	case "C00.1":
		return map[Layer]ProbeFunc{LayerConsumer: kernelArgumentsLiveProbe(mcpName)}, nil
	case "C00.2":
		return map[Layer]ProbeFunc{LayerAccepted: poolSettledProbe(mcpName)}, nil
	case "C00.3":
		return map[Layer]ProbeFunc{LayerConsumer: hugepagesIOMMUProbe()}, nil
	case "C00.4":
		return map[Layer]ProbeFunc{LayerConsumer: irdmaBlacklistProbe()}, nil
	case "C00.5":
		return map[Layer]ProbeFunc{LayerConsumer: blockedProbe(LayerConsumer,
			"needs an approved node reboot to show the MachineConfig-derived set is re-applied unchanged; "+
				"not a read-only step")}, nil
	case "C00.6":
		return map[Layer]ProbeFunc{LayerConsumer: abiProbe(env.Profile.NNONamespace)}, nil
	case "C00.7":
		return map[Layer]ProbeFunc{LayerConsumer: moduleBuildProbe()}, nil
	case "C00.8":
		return map[Layer]ProbeFunc{LayerConsumer: rebootFactsProbe()}, nil
	case "C00.9":
		return map[Layer]ProbeFunc{LayerConsumer: postRebootProbe()}, nil
	}

	return nil, fmt.Errorf("no probe builder for row %s", spec.ID)
}
