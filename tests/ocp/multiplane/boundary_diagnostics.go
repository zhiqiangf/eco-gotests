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

// TC-RH-040 collects one diagnosis bundle and then asks whether a reader could attribute a failure from
// it alone. The rows check the artifact, not the cluster, so a stored bundle can be re-checked months
// later: a bundle that cannot answer "which component broke" without a second collection is a folder of
// files, not a diagnosis.
var _ = Describe("Multiplane boundary: TC-RH-040 diagnosis bundle",
	Ordered,
	Label(tsparams.LabelBoundary, tsparams.LabelDiagnostics),
	func() {
		var (
			ctx            context.Context
			profilePath    string
			baselineSource *mpapi.BaselineSource
			baselineErr    error
			env            *mpapi.Env
			bundle         *mpapi.Bundle
			results        []mpapi.RowResult
		)

		BeforeAll(func() {
			Expect(APIClient).ToNot(BeNil(), "the diagnosis bundle needs a cluster client; set KUBECONFIG")

			var profileErr error

			profilePath, profileErr = MultiplaneOcpConfig.GetProfilePath()
			Expect(profileErr).ToNot(HaveOccurred(),
				"the topology profile is input: the bundle is collected for a deployment, not for a cluster")

			profile, err := mpapi.LoadProfile(profilePath)
			Expect(err).ToNot(HaveOccurred(), "cannot load the topology profile %q", profilePath)

			// Baselines resolve per profile: an explicit override wins, then a baselines/
			// directory next to the profile, then the embedded default. The origin is
			// recorded in the evidence so a verdict names the expectations it was diffed
			// against.
			baselineSource, baselineErr = mpapi.LoadBaselineWithOrigin(mpapi.CaseKeyDiagnosticsFamily,
				MultiplaneOcpConfig.BaselinePath, profilePath)
			Expect(baselineErr).ToNot(HaveOccurred(), "cannot resolve the baseline for this case")

			node, err := profile.DataNode(MultiplaneOcpConfig.Node)
			Expect(err).ToNot(HaveOccurred(), "cannot pick the node the bundle is collected from")

			ctx = context.Background()

			root := MultiplaneOcpConfig.DiagnosticBundlePath
			if root == "" {
				root = filepath.Join(MultiplaneOcpConfig.ReportsDirAbsPath, "tc-rh-040-bundle")
			}

			bundle, err = mpapi.NewBundle(root, profile.Profile, profile.Revision, node.Name)
			Expect(err).ToNot(HaveOccurred(), "cannot prepare the bundle directory %q", root)

			env = &mpapi.Env{
				Client:       APIClient,
				Profile:      profile,
				Host:         mpapi.NewHost(APIClient, node.Name),
				NodeOverride: MultiplaneOcpConfig.Node,
				Bundle:       bundle,
			}

			By(fmt.Sprintf("collecting the diagnosis bundle for profile %s on node %s", profile.Profile, node.Name))
		})

		It("collects every section of the bundle", reportxml.ID(tsparams.CaseDiagnosticsSeam), func() {
			Expect(mpapi.CollectDiagnosisBundle(ctx, env)).To(Succeed(),
				"cannot collect the diagnosis bundle into %q", bundle.Root)

			Expect(bundle.Finalize(MultiplaneOcpConfig.GetReportPath())).To(Succeed(),
				"cannot write the bundle manifest")

			AddReportEntry("tc-rh-040-bundle-index", fmt.Sprintf("%s: %d artifacts, %d bytes",
				bundle.Root, len(bundle.Manifest.Entries), bundle.TotalBytes()))

			rows, err := mpapi.BuildDiagnosticsRows(env)
			Expect(err).ToNot(HaveOccurred(), "cannot build the diagnostics rows")

			results = mpapi.RunAll(ctx, rows, env)
			AddReportEntry("tc-rh-040-row-verdicts", summarize(results))
		})

		It("writes the evidence array", func() {
			evidencePath := MultiplaneOcpConfig.DiagnosticsEvidencePath
			if evidencePath == "" {
				evidencePath = filepath.Join(MultiplaneOcpConfig.ReportsDirAbsPath, "tc-rh-040-evidence.json")
			}

			evidence := mpapi.NewEvidence(tsparams.CaseDiagnosticsSeam, env, results).WithBaseline(baselineSource)
			Expect(evidence.Write(evidencePath)).To(Succeed(),
				"cannot write the evidence array to %q", evidencePath)
		})

		It("answers every failure question from the bundle alone", func() {
			for _, result := range results {
				if result.ID != "C40.5" {
					continue
				}

				Expect(result.Verdict).To(Equal(mpapi.VerdictPass),
					"the bundle cannot attribute a failure without a second collection: %s", probedDetail(result))
			}
		})

		It("is safe to attach to a ticket", func() {
			for _, result := range results {
				if result.ID != "C40.6" {
					continue
				}

				Expect(result.Verdict).To(Equal(mpapi.VerdictPass),
					"the bundle is not safe to attach: %s", probedDetail(result))
			}
		})

		It("has no regressions against the committed baseline", func() {
			findings := baselineSource.Baseline.Compare(results)
			Expect(findings).To(BeEmpty(),
				"the run disagrees with the %s baseline (%s):\n%s",
				baselineSource.Origin, baselineSource.Path, describe(findings))
		})
	})
