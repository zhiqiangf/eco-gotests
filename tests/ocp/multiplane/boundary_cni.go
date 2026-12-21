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

// These cases assert the CNI and IPAM seam, which is where a multiplane configuration most easily
// breaks the primary network and where a leaked address stays invisible until a node is replaced.
// Everything here is read-only: the two steps that need a cluster write are present as Blocked rows
// that name the missing step.
var _ = Describe("Multiplane boundary: TC-RH-020/021/022 CNI and IPAM",
	Ordered,
	Label(tsparams.LabelBoundary, tsparams.LabelReadOnly, tsparams.LabelCNI),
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
			Expect(APIClient).ToNot(BeNil(), "the CNI cases need a cluster client; set KUBECONFIG")

			var profileErr error

			profilePath, profileErr = MultiplaneOcpConfig.GetProfilePath()
			Expect(profileErr).ToNot(HaveOccurred(),
				"the topology profile is input: the suite never guesses a pool or namespace")

			profile, err := mpapi.LoadProfile(profilePath)
			Expect(err).ToNot(HaveOccurred(), "cannot load the topology profile %q", profilePath)

			// Baselines resolve per profile: an explicit override wins, then a baselines/
			// directory next to the profile, then the embedded default. The origin is
			// recorded in the evidence so a verdict names the expectations it was diffed
			// against.
			baselineSource, baselineErr = mpapi.LoadBaselineWithOrigin(mpapi.CaseKeyCNIFamily,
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

			rows, err = mpapi.BuildCNIRows(env, mpapi.CNIOptions{
				NVIPAMNamespace: profile.NNONamespace,
				NVIPAMDaemonSet: MultiplaneOcpConfig.NVIPAMDaemonSet,
				TFTArtifact:     MultiplaneOcpConfig.TFTArtifact,
			})
			Expect(err).ToNot(HaveOccurred(), "cannot build the CNI rows")

			By(fmt.Sprintf("verifying CNI seam of profile %s on node %s", profile.Profile, node.Name))
		})

		It("probes every CNI row", reportxml.ID(tsparams.CaseCNISeam), func() {
			results = mpapi.RunAll(ctx, rows, env)

			Expect(results).ToNot(BeEmpty(), "no row was probed, so this run proves nothing")
			AddReportEntry("tc-rh-cni-row-verdicts", summarize(results))
		})

		It("writes the evidence array", func() {
			evidencePath := MultiplaneOcpConfig.CNIEvidencePath
			if evidencePath == "" {
				evidencePath = filepath.Join(MultiplaneOcpConfig.ReportsDirAbsPath, "tc-rh-cni-evidence.json")
			}

			evidence := mpapi.NewEvidence(tsparams.CaseCNISeam, env, results).WithBaseline(baselineSource)
			Expect(evidence.Write(evidencePath)).To(Succeed(),
				"cannot write the evidence array to %q", evidencePath)
		})

		It("has no regressions against the committed baseline", func() {
			findings := baselineSource.Baseline.Compare(results)
			Expect(findings).To(BeEmpty(),
				"the run disagrees with the %s baseline (%s):\n%s",
				baselineSource.Origin, baselineSource.Path, describe(findings))
		})
	})
