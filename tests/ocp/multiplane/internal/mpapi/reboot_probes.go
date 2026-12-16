package mpapi

import (
	"context"
	"fmt"
	"strings"
)

// rebootFacts are the host facts a reboot must preserve. They are recorded before the window and
// compared after it, so a loss names the artifact that changed instead of "the plane did not come back".
type rebootFacts struct {
	// PF is the physical function the facts were read from.
	PF string
	// VFCount is the number of VFs the PF exposes.
	VFCount string
	// Bridges are the OVS bridges present on the node.
	Bridges string
	// RDMAInterfaces are the RDMA devices the node exposes.
	RDMAInterfaces string
	// GIDCount is the number of GIDs on the first RDMA port.
	GIDCount string
	// PlaneBridge is the bridge the profile declares for the plane under test.
	PlaneBridge string
}

// String renders the facts for the evidence record, one line per artifact.
func (facts rebootFacts) String() string {
	return fmt.Sprintf("pf=%s sriov_numvfs=%s; ovs bridges=%s (plane bridge %s present=%t); rdma devices=%s; "+
		"gids on first port=%s", facts.PF, facts.VFCount, facts.Bridges, facts.PlaneBridge,
		bridgePresent(facts.Bridges, facts.PlaneBridge), facts.RDMAInterfaces, facts.GIDCount)
}

// bridgePresent reports whether the plane bridge is in the bridge list.
func bridgePresent(bridges, bridge string) bool {
	if bridge == "" {
		return false
	}

	for _, name := range strings.Fields(bridges) {
		if name == bridge {
			return true
		}
	}

	return false
}

// rebootFactsProbe records the pre-reboot facts. Recording is the pass condition: the facts describe
// the environment, and a zero VF count is a fact, not a failure of this row.
func rebootFactsProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		facts, err := recordRebootFacts(ctx, env)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		result.HostArtifact = facts.String()
		result.Status = StatusPass
		result.Detail = "pre-reboot facts recorded; run this row before the approved window and compare after it"

		return result
	}
}

// recordRebootFacts reads the facts a reboot must preserve.
func recordRebootFacts(ctx context.Context, env *Env) (rebootFacts, error) {
	facts := rebootFacts{}

	physicalFunction, err := env.Profile.FirstPF(env.Host.Node())
	if err != nil {
		return facts, fmt.Errorf("%w; the profile must name the data PF to snapshot", err)
	}

	facts.PF = physicalFunction.Name

	interfacesOnNode, err := env.Host.Read(ctx, "ls /sys/class/net")
	if err != nil {
		return facts, fmt.Errorf("cannot list the node's interfaces: %w", err)
	}

	if !containsString(strings.Fields(interfacesOnNode), facts.PF) {
		return facts, fmt.Errorf("the profile names PF %q, which is not on node %q (interfaces: %s): "+
			"the profile does not describe this node", facts.PF, env.Host.Node(),
			strings.Join(strings.Fields(interfacesOnNode), ","))
	}

	facts.VFCount, err = env.Host.Read(ctx, "cat /sys/class/net/"+facts.PF+"/device/sriov_numvfs")
	if err != nil {
		return facts, fmt.Errorf("cannot read the VF count of %s: %w", facts.PF, err)
	}

	facts.Bridges, err = env.Host.Read(ctx, "ovs-vsctl list-br")
	if err != nil {
		return facts, fmt.Errorf("cannot list OVS bridges: %w", err)
	}

	facts.PlaneBridge = firstPlaneBridge(env.Profile)

	interfaces, err := env.Host.Read(ctx, "ls /sys/class/infiniband")
	if err != nil {
		// No RDMA device is a recorded fact, not a probe error: the pre-reboot value is "none".
		interfaces = ""
	}

	facts.RDMAInterfaces = strings.Join(strings.Fields(interfaces), ",")

	facts.GIDCount = "no rdma device"

	if first := firstField(interfaces); first != "" {
		gids, gidErr := env.Host.Read(ctx, "ls /sys/class/infiniband/"+first+"/ports/1/gids")
		if gidErr == nil {
			facts.GIDCount = fmt.Sprintf("%s:%d", first, len(strings.Fields(gids)))
		}
	}

	return facts, nil
}

// postRebootProbe is the comparison half of TC-RH-003. It is Blocked until an approved window runs the
// same rows again, and it names the artifacts it will compare so the window has a defined check.
func postRebootProbe() ProbeFunc {
	return func(_ context.Context, _ *Env) LayerResult {
		return LayerResult{
			Layer:  LayerConsumer,
			Status: StatusBlocked,
			Detail: "needs a named approval and one plane drained at a time; after the reboot this row compares " +
				"sriov_numvfs, the OVS bridge set, the RDMA device list and the GID count with the values C00.8 " +
				"recorded, and the surviving plane is checked before the drained one returns",
		}
	}
}
