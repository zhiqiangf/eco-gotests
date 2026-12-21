package multiplane

import (
	"context"
	"fmt"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/reportxml"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/mpapi"
	. "github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/ocpmultiplaneinittools"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/tsparams"
)

// The host layer has to survive a reboot and an upgrade, and the driver the node runs has to be the one
// the bundle claims. These rows compare what the MachineConfig declares with what the node is running,
// and record the facts a reboot must preserve before any disruptive window is approved.
var _ = Describe("Multiplane boundary: TC-RH-001/002/003 platform lifecycle",
	Ordered,
	Label(tsparams.LabelBoundary, tsparams.LabelReadOnly, tsparams.LabelPlatform),
	func() {
		var (
			ctx            context.Context
			profilePath    string
			baselineSource *mpapi.BaselineSource
			baselineErr    error
			env            *mpapi.Env
			rows           []mpapi.Row
			results        []mpapi.RowResult
		)

		BeforeAll(func() {
			Expect(APIClient).ToNot(BeNil(), "the platform cases need a cluster client; set KUBECONFIG")

			var profileErr error

			profilePath, profileErr = MultiplaneOcpConfig.GetProfilePath()
			Expect(profileErr).ToNot(HaveOccurred(),
				"the topology profile is input: the suite never guesses a pool or a PF")

			profile, err := mpapi.LoadProfile(profilePath)
			Expect(err).ToNot(HaveOccurred(), "cannot load the topology profile %q", profilePath)

			// Baselines resolve per profile: an explicit override wins, then a baselines/
			// directory next to the profile, then the embedded default. The origin is
			// recorded in the evidence so a verdict names the expectations it was diffed
			// against.
			baselineSource, baselineErr = mpapi.LoadBaselineWithOrigin(mpapi.CaseKeyPlatformFamily,
				MultiplaneOcpConfig.BaselinePath, profilePath)
			Expect(baselineErr).ToNot(HaveOccurred(), "cannot resolve the baseline for this case")

			node, err := profile.DataNode(MultiplaneOcpConfig.Node)
			Expect(err).ToNot(HaveOccurred(), "cannot pick the node host probes run on")

			env = &mpapi.Env{
				Client:       APIClient,
				Profile:      profile,
				Host:         mpapi.NewHost(APIClient, node.Name),
				NodeOverride: MultiplaneOcpConfig.Node,
			}
			ctx = context.Background()

			rows, err = mpapi.BuildPlatformRows(env)
			Expect(err).ToNot(HaveOccurred(), "cannot build the platform rows")

			By(fmt.Sprintf("verifying platform lifecycle of profile %s on node %s (mcp %s)",
				profile.Profile, node.Name, node.MCP))
		})

		It("probes every platform row", reportxml.ID(tsparams.CasePlatformSeam), func() {
			results = mpapi.RunAll(ctx, rows, env)

			Expect(results).ToNot(BeEmpty(), "no row was probed, so this run proves nothing")
			AddReportEntry("tc-rh-001-002-003-row-verdicts", summarize(results))
		})

		It("writes the evidence array", func() {
			evidencePath := MultiplaneOcpConfig.PlatformEvidencePath
			if evidencePath == "" {
				evidencePath = filepath.Join(MultiplaneOcpConfig.ReportsDirAbsPath, "tc-rh-platform-evidence.json")
			}

			evidence := mpapi.NewEvidence(tsparams.CasePlatformSeam, env, results).WithBaseline(baselineSource)
			Expect(evidence.Write(evidencePath)).To(Succeed(),
				"cannot write the evidence array to %q", evidencePath)
		})

		It("records pre-reboot facts before any disruptive window is approved", func() {
			for _, result := range results {
				if result.ID != "C00.8" {
					continue
				}

				// Blocked is the honest answer when the profile does not describe this node (a PF that
				// is not there); Fail means the facts were unreadable on a node the profile covers,
				// which would leave an approved reboot with nothing to compare against.
				Expect(result.Verdict).ToNot(Equal(mpapi.VerdictFail),
					"the pre-reboot facts could not be recorded: %s", probedDetail(result))
			}
		})

		It("has no regressions against the committed baseline", func() {
			findings := baselineSource.Baseline.Compare(results)
			Expect(findings).To(BeEmpty(),
				"the run disagrees with the %s baseline (%s):\n%s",
				baselineSource.Origin, baselineSource.Path, describe(findings))
		})
	})
