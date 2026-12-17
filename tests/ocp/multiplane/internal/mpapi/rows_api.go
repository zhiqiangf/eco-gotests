package mpapi

import (
	"fmt"
)

// BuildFieldMatrixRows builds the runnable TC-RH-010 row set for the profile in hand.
func BuildFieldMatrixRows(env *Env) ([]Row, error) {
	if env == nil || env.Profile == nil {
		return nil, fmt.Errorf("the field matrix needs a topology profile")
	}

	inputs := newAPIInputs(env.Profile, env.NodeOverride)

	return RowsWithSpecs(FieldMatrixCatalog(), func(spec RowSpec) (map[Layer]ProbeFunc, error) {
		return rowProbes(spec, inputs)
	})
}

// rowProbes returns the probes that can run for one catalog row. An unknown row id is an error, so
// the catalog and the builders cannot drift apart silently.
func rowProbes(spec RowSpec, inputs apiInputs) (map[Layer]ProbeFunc, error) {
	switch spec.ID {
	case "R1":
		return probesOVSOffloadName(inputs), nil
	case "R2":
		return probesOVSOtherConfig(inputs), nil
	case "R3":
		return probesDevlinkParams(inputs), nil
	case "R4":
		return probesBridgeGrouping(inputs), nil
	case "R5":
		return probesRdmaCNI(inputs), nil
	case "R6":
		return probesRdmaMode(inputs), nil
	case "R7":
		return probesRailNaming(inputs), nil
	case "R8":
		return probesRailPoolResources(inputs), nil
	case "R9":
		return probesDriverInForce(inputs), nil
	case "R10":
		return probesProfileRevision(inputs), nil
	}

	return nil, fmt.Errorf("no probe builder for row %s", spec.ID)
}

// singleBlocked returns a row whose only probe reports why it could not be built.
func singleBlocked(err error) map[Layer]ProbeFunc {
	return map[Layer]ProbeFunc{LayerAPIType: blockedProbe(LayerAPIType, err.Error())}
}

func probesOVSOffloadName(inputs apiInputs) map[Layer]ProbeFunc {
	ref, err := inputs.poolConfigRef()
	if err != nil {
		return singleBlocked(err)
	}

	probes := map[Layer]ProbeFunc{
		LayerAPIType:    fieldDeclared(ref, []string{"spec", "ovsHardwareOffloadConfig", "name"}),
		LayerAccepted:   statusConditions(ref),
		LayerConsumer:   ovsOffloadConsumer(),
		LayerWatchScope: watchScope(ref, inputs.sriovNamespace, sriovOperatorDeployment),
	}

	if inputs.node.MCP != "" {
		probes[LayerCRDSchema] = dryRunPatch(ref, map[string]any{
			"spec": map[string]any{"ovsHardwareOffloadConfig": map[string]any{"name": inputs.node.MCP}},
		})
	}

	return probes
}

func ovsOffloadConsumer() ProbeFunc {
	return consumer(ConsumerProbe{Facts: []Fact{
		{
			// A missing OVS key is the verdict, not a probe error: ovs-vsctl exits 1 for an
			// absent key, and "absent" is exactly what "the field was not consumed" looks like.
			Artifact:     "Open_vSwitch.other_config:hw-offload",
			Command:      "ovs-vsctl get Open_vSwitch . other_config:hw-offload",
			AllowMissing: true,
			Expect:       MatchesRegexp(`^"?true"?$`),
		},
		{
			// hw-tc-offload is the enablement knob for the kernel (datapath_type=system)
			// datapath. A Spectrum-X / DOCA deployment runs its rail and xplane bridges with
			// datapath_type=netdev, where hw-offload=true is the enablement and this key is
			// absent by design (observed on ovs-doca-nhe2: hw-offload="true", no
			// hw-tc-offload key, PF ethtool hw-tc-offload=on). Recorded, not asserted, so a
			// netdev deployment is not failed for a key that only applies to system datapath.
			Artifact:      "Open_vSwitch.other_config:hw-tc-offload",
			Command:       "ovs-vsctl get Open_vSwitch . other_config:hw-tc-offload",
			AllowMissing:  true,
			Informational: true,
			Expect:        MatchesRegexp(`^"?on"?$`),
		},
	}})
}

func probesOVSOtherConfig(inputs apiInputs) map[Layer]ProbeFunc {
	ref, err := inputs.poolConfigRef()
	if err != nil {
		return singleBlocked(err)
	}

	return map[Layer]ProbeFunc{
		LayerAPIType: fieldDeclared(ref, []string{"spec", "ovsHardwareOffloadConfig", "otherConfig"}),
		LayerCRDSchema: dryRunPatch(ref, map[string]any{
			"spec": map[string]any{"ovsHardwareOffloadConfig": map[string]any{
				"otherConfig": map[string]string{"doca-init": "true"},
			}},
		}),
		LayerAccepted: statusConditions(ref),
		LayerConsumer: consumer(ConsumerProbe{Silent: true, Facts: []Fact{{
			Artifact:     "Open_vSwitch.other_config:doca-init",
			Command:      "ovs-vsctl get Open_vSwitch . other_config:doca-init",
			AllowMissing: true,
			Expect:       NonEmpty(),
		}}}),
		LayerWatchScope: watchScope(ref, inputs.sriovNamespace, sriovOperatorDeployment),
	}
}

func probesDevlinkParams(inputs apiInputs) map[Layer]ProbeFunc {
	ref, err := inputs.nodePolicyRef()
	if err != nil {
		return singleBlocked(err)
	}

	probes := map[Layer]ProbeFunc{
		LayerAPIType: fieldDeclared(ref, []string{"spec", "devlinkParams"}),
		LayerCRDSchema: dryRunPatch(ref, map[string]any{
			"spec": map[string]any{"devlinkParams": map[string]any{}},
		}),
		LayerWatchScope: watchScope(ref, inputs.sriovNamespace, sriovOperatorDeployment),
	}

	bdf, err := inputs.hostBDF()
	if err != nil {
		probes[LayerConsumer] = blockedProbe(LayerConsumer, err.Error())

		return probes
	}

	probes[LayerConsumer] = consumer(ConsumerProbe{Facts: []Fact{{
		Artifact: "devlink pci/" + bdf + " param esw_multiport",
		Command:  "devlink dev param show pci/" + bdf,
		Expect:   Contains("esw_multiport"),
	}}})

	return probes
}

func probesBridgeGrouping(inputs apiInputs) map[Layer]ProbeFunc {
	ref, err := inputs.nodePolicyRef()
	if err != nil {
		return singleBlocked(err)
	}

	probes := map[Layer]ProbeFunc{
		LayerAPIType: fieldDeclared(ref, []string{"spec", "bridge", "groupingPolicy"}),
		LayerCRDSchema: dryRunPatch(ref, map[string]any{
			"spec": map[string]any{"bridge": map[string]any{"groupingPolicy": "perPF"}},
		}),
		LayerWatchScope: watchScope(ref, inputs.sriovNamespace, sriovOperatorDeployment),
	}

	bridge := firstPlaneBridge(inputs.profile)
	if bridge == "" {
		probes[LayerConsumer] = blockedProbe(LayerConsumer, "profile declares no plane bridge")

		return probes
	}

	probes[LayerConsumer] = consumer(ConsumerProbe{Facts: []Fact{
		{Artifact: "ovs-vsctl list-br", Command: "ovs-vsctl list-br", Expect: Contains(bridge)},
		{Artifact: "ovs-vsctl list-ports " + bridge, Command: "ovs-vsctl list-ports " + bridge, Expect: NonEmpty()},
	}})

	return probes
}

func firstPlaneBridge(profile *Profile) string {
	for _, plane := range profile.Planes {
		if plane.Bridge != "" {
			return plane.Bridge
		}
	}

	return ""
}

func probesRdmaCNI(inputs apiInputs) map[Layer]ProbeFunc {
	ref, err := inputs.nadRef()
	if err != nil {
		return singleBlocked(err)
	}

	probes := map[Layer]ProbeFunc{
		LayerAPIType:   nadConfigKeys(ref, []string{"rdmaQoS", "rdmaDeviceName"}),
		LayerCRDSchema: dryRunCurrent(ref, []string{"spec", "config"}),
		LayerWatchScope: notApplicable(LayerWatchScope,
			"a NAD is consumed by Multus at pod attach, not by a controller watch"),
	}
	probes[LayerConsumer] = blockedProbe(LayerConsumer,
		"probe TBD: the RDMA CNI QoS counter must be pinned on a CX-8 node before this row can be judged")

	return probes
}

func probesRdmaMode(inputs apiInputs) map[Layer]ProbeFunc {
	ref, err := inputs.poolConfigRef()
	if err != nil {
		return singleBlocked(err)
	}

	mode := inputs.profile.RdmaMode
	if mode == "" {
		return singleBlocked(fmt.Errorf("profile %q declares no rdmaMode", inputs.profile.Profile))
	}

	return map[Layer]ProbeFunc{
		LayerAPIType:    fieldDeclared(ref, []string{"spec", "rdmaMode"}),
		LayerCRDSchema:  dryRunPatch(ref, map[string]any{"spec": map[string]any{"rdmaMode": mode}}),
		LayerAccepted:   statusConditions(ref),
		LayerConsumer:   rdmaModeConsumer(mode),
		LayerWatchScope: watchScope(ref, inputs.sriovNamespace, sriovOperatorDeployment),
	}
}

func rdmaModeConsumer(mode string) ProbeFunc {
	netnsMode := map[string]string{"exclusive": "0", "shared": "1"}[mode]

	facts := []Fact{{
		Artifact: "rdma system show",
		Command:  "rdma system show",
		Expect:   Contains("netns " + mode),
	}}

	if netnsMode != "" {
		// Recorded, not asserted: the module parameter's rendering is kernel-build specific
		// (an integer on some builds, Y/N on others), while "rdma system show" is the artifact
		// the plan names and the value an operator can read back anywhere.
		facts = append(facts, Fact{
			Artifact:      "ib_core.netns_mode (recorded, not asserted)",
			Command:       "cat /sys/module/ib_core/parameters/netns_mode",
			AllowMissing:  true,
			Informational: true,
			Expect:        Equals(netnsMode),
		})
	}

	return consumer(ConsumerProbe{Facts: facts})
}

func probesRailNaming(inputs apiInputs) map[Layer]ProbeFunc {
	ref, err := inputs.interfaceNameRef()
	if err != nil {
		return singleBlocked(err)
	}

	probes := map[Layer]ProbeFunc{
		LayerAPIType:    fieldDeclared(ref, []string{"spec"}),
		LayerWatchScope: watchScope(ref, inputs.nnoNamespace, nnoOperatorDeployment),
	}

	if len(inputs.node.RailNames) == 0 {
		probes[LayerConsumer] = blockedProbe(LayerConsumer,
			fmt.Sprintf("profile declares no railNames for node %q", inputs.node.Name))

		return probes
	}

	facts := make([]Fact, 0, len(inputs.node.RailNames))
	for _, railName := range inputs.node.RailNames {
		facts = append(facts, Fact{
			Artifact: "ip -br link " + railName,
			Command:  "ip -br link show " + railName,
			Expect:   NonEmpty(),
		})
	}

	probes[LayerConsumer] = consumer(ConsumerProbe{Facts: facts})

	return probes
}

func probesRailPoolResources(inputs apiInputs) map[Layer]ProbeFunc {
	ref, err := inputs.railPoolRef()
	if err != nil {
		return singleBlocked(err)
	}

	return map[Layer]ProbeFunc{
		LayerAPIType:    fieldDeclared(ref, []string{"spec"}),
		LayerAccepted:   statusConditions(ref),
		LayerConsumer:   allocatableProbe(planeResourceNames(inputs.profile)),
		LayerWatchScope: watchScope(ref, inputs.nnoNamespace, nnoOperatorDeployment),
	}
}

func planeResourceNames(profile *Profile) []string {
	names := make([]string, 0, len(profile.Planes))

	for _, plane := range profile.Planes {
		if plane.ResourceName != "" {
			names = append(names, plane.ResourceName)
		}
	}

	return names
}

func probesDriverInForce(inputs apiInputs) map[Layer]ProbeFunc {
	ref, err := inputs.nicClusterPolicyRef()
	if err != nil {
		return singleBlocked(err)
	}

	return map[Layer]ProbeFunc{
		LayerAPIType:    fieldDeclared(ref, []string{"spec", "ofedDriver"}),
		LayerAccepted:   statusConditions(ref),
		LayerConsumer:   driverConsumer(),
		LayerWatchScope: watchScope(ref, inputs.nnoNamespace, nnoOperatorDeployment),
	}
}

func probesProfileRevision(inputs apiInputs) map[Layer]ProbeFunc {
	ref, err := inputs.nicClusterPolicyRef()
	if err != nil {
		return singleBlocked(err)
	}

	probes := map[Layer]ProbeFunc{
		LayerAPIType:    fieldDeclared(ref, []string{"spec", "spectrumXOptimized"}),
		LayerAccepted:   statusConditions(ref),
		LayerWatchScope: watchScope(ref, inputs.nnoNamespace, nnoOperatorDeployment),
	}

	bdf, err := inputs.hostBDF()
	if err != nil {
		probes[LayerConsumer] = blockedProbe(LayerConsumer, err.Error())

		return probes
	}

	probes[LayerConsumer] = consumer(ConsumerProbe{Facts: []Fact{{
		Artifact: "mlxconfig -d " + bdf + " q",
		Command:  "mlxconfig -d " + bdf + " q",
		Expect:   Contains("Device #"),
	}}})

	return probes
}
