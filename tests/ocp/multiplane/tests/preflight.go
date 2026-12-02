package tests

import (
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/clusteroperator"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/nad"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/nodes"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/reportxml"
	corev1 "k8s.io/api/core/v1"

	"github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/multiplaneenv"
	. "github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/ocpmultiplaneinittools"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/tsparams"
)

// clusterOperatorsToCheck are the platform operators a secondary-network
// attachment and a SR-IOV policy rollout depend on. A missing or degraded one
// makes every later verdict meaningless.
var clusterOperatorsToCheck = []string{
	"dns",
	"network",
	"machine-config",
	"operator-lifecycle-manager",
}

var _ = Describe("Multiplane preflight", Ordered, Label(tsparams.LabelPreflight, tsparams.LabelReadOnly), func() {
	var profile *multiplaneenv.Profile

	BeforeAll(func() {
		profilePath := MultiplaneOcpConfig.OcpMultiplaneProfilePath
		Expect(profilePath).ToNot(BeEmpty(),
			"ECO_OCP_MULTIPLANE_PROFILE must name the profile to verify")

		var err error
		profile, err = multiplaneenv.Load(profilePath)
		Expect(err).ToNot(HaveOccurred(), "profile %q must load and validate", profilePath)

		AddReportEntry("multiplane-profile", fmt.Sprintf(
			"profile=%s topologyContractRevision=%s nodes=%d planes=%s fabric=%s",
			profile.Profile, profile.TopologyContractRevision, len(profile.Nodes),
			strings.Join(profile.PlaneNames(), ","), profile.Capabilities.Fabric))
	})

	It("verifies the platform and operator health gate (TC-ETH-015)",
		Label(tsparams.LabelRHBoundary), reportxml.ID("TC-ETH-015"), func() {
			By("Verifying selected ClusterOperators are available and not degraded")

			for _, name := range clusterOperatorsToCheck {
				operator, err := clusteroperator.Pull(APIClient, name)
				Expect(err).ToNot(HaveOccurred(), "failed to pull ClusterOperator %q", name)
				Expect(operator.IsAvailable()).To(BeTrue(), "ClusterOperator %q is not Available", name)
				Expect(operator.IsDegraded()).To(BeFalse(), "ClusterOperator %q is Degraded: %s",
					name, operator.GetConditionReason("Degraded"))
			}

			By("Verifying the profile's workers exist and are Ready")

			for _, node := range profile.Nodes {
				builder, err := nodes.Pull(APIClient, node.Name)
				Expect(err).ToNot(HaveOccurred(),
					"profile node %q is not in the cluster; fix the profile or the node selector", node.Name)

				ready, err := builder.IsReady()
				Expect(err).ToNot(HaveOccurred(), "failed to read readiness of node %q", node.Name)
				Expect(ready).To(BeTrue(), "profile node %q is not Ready", node.Name)
			}

			AddReportEntry("checked-clusteroperators", strings.Join(clusterOperatorsToCheck, ","))
			AddReportEntry("checked-nodes", fmt.Sprintf("%d profile nodes Ready", len(profile.Nodes)))
		})

	It("verifies secondary-network and resource readiness from the profile (TC-ETH-001)",
		reportxml.ID("TC-ETH-001"), func() {
			for _, plane := range profile.Planes {
				By(fmt.Sprintf("Verifying NAD %s/%s exists", plane.NADNs, plane.NAD))

				builder, err := nad.Pull(APIClient, plane.NAD, plane.NADNs)
				Expect(err).ToNot(HaveOccurred(),
					"plane %q: NAD %s/%s not found; the profile describes a configuration that is not applied",
					plane.Name, plane.NADNs, plane.NAD)
				Expect(builder.Exists()).To(BeTrue(), "plane %q: NAD %s/%s does not exist",
					plane.Name, plane.NADNs, plane.NAD)

				By(fmt.Sprintf("Verifying resource %s is advertised", plane.Resource))

				resourceName := normalizeResourceName(plane.Resource)
				advertised := 0

				for _, node := range profile.Nodes {
					builder, err := nodes.Pull(APIClient, node.Name)
					Expect(err).ToNot(HaveOccurred(), "failed to pull node %q", node.Name)

					quantity, found := builder.Object.Status.Allocatable[corev1.ResourceName(resourceName)]
					if found && quantity.Value() > 0 {
						advertised++
					}
				}

				Expect(advertised).To(BeNumerically(">", 0),
					"plane %q: resource %s is not advertised on any profile node; "+
						"the SR-IOV policy or its device plugin is not reconciled",
					plane.Name, resourceName)
			}

			AddReportEntry("planes-verified", strings.Join(profile.PlaneNames(), ","))
			AddReportEntry("profile-revision", profile.TopologyContractRevision)
		})
})

// normalizeResourceName accepts either "openshift.io/mlx_plane0" or the bare
// "mlx_plane0" and returns the fully qualified device-plugin resource name.
func normalizeResourceName(name string) string {
	if strings.Contains(name, "/") {
		return name
	}

	return tsparams.ResourceNamePrefix + name
}
