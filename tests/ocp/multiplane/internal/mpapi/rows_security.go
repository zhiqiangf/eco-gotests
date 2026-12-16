package mpapi

import "fmt"

// BuildSecurityRows builds the runnable TC-RH-030/031/032 row set.
func BuildSecurityRows(env *Env, runner TrafficRunner) ([]Row, error) {
	if env == nil || env.Profile == nil {
		return nil, fmt.Errorf("the security cases need a topology profile")
	}

	privileges, err := LoadPrivilegeBaseline()
	if err != nil {
		return nil, err
	}

	return RowsWithSpecs(SecurityCatalog(), func(spec RowSpec) (map[Layer]ProbeFunc, error) {
		return securityRowProbes(spec, env, privileges, runner)
	})
}

// securityRowProbes returns the probes for one security row.
func securityRowProbes(
	spec RowSpec, env *Env, privileges *PrivilegeBaseline, runner TrafficRunner,
) (map[Layer]ProbeFunc, error) {
	switch spec.ID {
	case "C30.1":
		return map[Layer]ProbeFunc{LayerConsumer: sccInForceProbe(privileges)}, nil
	case "C30.2":
		return map[Layer]ProbeFunc{LayerConsumer: privilegeGrowthProbe(privileges)}, nil
	case "C30.3":
		return map[Layer]ProbeFunc{LayerConsumer: blockedProbe(LayerConsumer,
			"needs an approved node reboot to show the privilege set and SCC are re-applied unchanged; "+
				"not a read-only step")}, nil
	case "C30.4":
		return map[Layer]ProbeFunc{LayerConsumer: privilegedSCCProbe(runner)}, nil
	case "C31.1":
		return map[Layer]ProbeFunc{LayerConsumer: trustPolicyProbe(env.Profile.NNONamespace)}, nil
	case "C31.2":
		return map[Layer]ProbeFunc{LayerConsumer: secureBootProbe()}, nil
	case "C32.1":
		return map[Layer]ProbeFunc{LayerConsumer: runnerRoleProbe(runner)}, nil
	case "C32.2":
		return map[Layer]ProbeFunc{LayerConsumer: forbiddenWriteProbe(runner)}, nil
	case "C32.3":
		return map[Layer]ProbeFunc{LayerConsumer: allowedActionProbe(runner)}, nil
	}

	return nil, fmt.Errorf("no probe builder for row %s", spec.ID)
}
