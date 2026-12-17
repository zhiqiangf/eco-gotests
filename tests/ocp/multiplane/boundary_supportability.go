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

// TC-RH-042 is the suite's own honesty check. The silent-ignore class has two mechanisms: a schema that
// accepts and prunes an undeclared field, and a declared field that nothing consumes. The first is
// refused here; the second must carry a public tracker. The last row turns the same rule on the suite,
// because a case that reports a missing input as a pass is the same defect one layer up.
var _ = Describe("Multiplane boundary: TC-RH-042 unsupported input fails loudly",
	Ordered,
	Label(tsparams.LabelBoundary, tsparams.LabelReadOnly, tsparams.LabelSupportability),
	func() {
		var (
			ctx     context.Context
			env     *mpapi.Env
			rows    []mpapi.Row
			results []mpapi.RowResult
		)

		BeforeAll(func() {
			Expect(APIClient).ToNot(BeNil(), "TC-RH-042 needs a cluster client; set KUBECONFIG")

			profilePath, err := MultiplaneOcpConfig.GetProfilePath()
			Expect(err).ToNot(HaveOccurred(),
				"the topology profile is input: the case never guesses an object to probe")

			profile, err := mpapi.LoadProfile(profilePath)
			Expect(err).ToNot(HaveOccurred(), "cannot load the topology profile %q", profilePath)

			node, err := profile.DataNode(MultiplaneOcpConfig.Node)
			Expect(err).ToNot(HaveOccurred(), "cannot pick the node host probes run on")

			env = &mpapi.Env{
				Client:       APIClient,
				Profile:      profile,
				Host:         mpapi.NewHost(APIClient, node.Name),
				NodeOverride: MultiplaneOcpConfig.Node,
			}
			ctx = context.Background()

			rows, err = mpapi.BuildSupportabilityRows(env)
			Expect(err).ToNot(HaveOccurred(), "cannot build the supportability rows")

			By(fmt.Sprintf("checking that unsupported and absent inputs fail loudly on profile %s",
				profile.Profile))
		})

		It("probes every supportability row", reportxml.ID(tsparams.CaseSupportabilitySeam), func() {
			results = mpapi.RunAll(ctx, rows, env)

			Expect(results).ToNot(BeEmpty(), "no row was probed, so this run proves nothing")
			AddReportEntry("tc-rh-042-row-verdicts", summarize(results))
		})

		It("writes the evidence array", func() {
			evidencePath := MultiplaneOcpConfig.SupportabilityEvidencePath
			if evidencePath == "" {
				evidencePath = filepath.Join(MultiplaneOcpConfig.ReportsDirAbsPath, "tc-rh-042-evidence.json")
			}

			evidence := mpapi.NewEvidence(tsparams.CaseSupportabilitySeam, env, results)
			Expect(evidence.Write(evidencePath)).To(Succeed(),
				"cannot write the evidence array to %q", evidencePath)
		})

		It("refuses to let a silent no-op stand without a tracker", func() {
			for _, result := range results {
				if result.ID != "C42.4" {
					continue
				}

				Expect(result.Verdict).To(Equal(mpapi.VerdictPass),
					"a field was accepted and ignored with nothing tracking it: %s", probedDetail(result))
			}
		})

		It("has no regressions against the committed baseline", func() {
			baseline, err := mpapi.LoadBaselineForCase(mpapi.CaseKeySupportabilityFamily)
			Expect(err).ToNot(HaveOccurred(), "cannot load the committed supportability baseline")

			findings := baseline.Compare(results)
			Expect(findings).To(BeEmpty(), "the run disagrees with the committed baseline:\n%s", describe(findings))
		})
	})
