package multiplane

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/reportxml"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/mpapi"
	. "github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/ocpmultiplaneinittools"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/tsparams"
)

// TC-RH-041 answers a question every other verdict depends on: what exactly is this deployment? The
// record it produces is the artifact a verdict is attributed to, and drift against the committed record
// is a failure, because a result measured across a version move describes neither version.
var _ = Describe("Multiplane boundary: TC-RH-041 version and provenance",
	Ordered,
	Label(tsparams.LabelBoundary, tsparams.LabelReadOnly, tsparams.LabelProvenance),
	func() {
		var (
			ctx            context.Context
			profilePath    string
			baselineSource *mpapi.BaselineSource
			baselineErr    error
			env            *mpapi.Env
			rows           []mpapi.Row
			results        []mpapi.RowResult
			record         mpapi.Provenance
			path           string
		)

		BeforeAll(func() {
			Expect(APIClient).ToNot(BeNil(), "the provenance case needs a cluster client; set KUBECONFIG")

			var profileErr error

			profilePath, profileErr = MultiplaneOcpConfig.GetProfilePath()
			Expect(profileErr).ToNot(HaveOccurred(),
				"the topology profile is input: the record belongs to a deployment, not to a cluster")

			profile, err := mpapi.LoadProfile(profilePath)
			Expect(err).ToNot(HaveOccurred(), "cannot load the topology profile %q", profilePath)

			// Baselines resolve per profile: an explicit override wins, then a baselines/
			// directory next to the profile, then the embedded default. The origin is
			// recorded in the evidence so a verdict names the expectations it was diffed
			// against.
			baselineSource, baselineErr = mpapi.LoadBaselineWithOrigin(mpapi.CaseKeyProvenanceFamily,
				MultiplaneOcpConfig.BaselinePath, profilePath)
			Expect(baselineErr).ToNot(HaveOccurred(), "cannot resolve the baseline for this case")

			node, err := profile.DataNode(MultiplaneOcpConfig.Node)
			Expect(err).ToNot(HaveOccurred(), "cannot pick the node the record is taken on")

			env = &mpapi.Env{
				Client:       APIClient,
				Profile:      profile,
				Host:         mpapi.NewHost(APIClient, node.Name),
				NodeOverride: MultiplaneOcpConfig.Node,
				ProfilePath:  profilePath,
			}
			ctx = context.Background()

			rows, err = mpapi.BuildProvenanceRows(env)
			Expect(err).ToNot(HaveOccurred(), "cannot build the provenance rows")

			path = MultiplaneOcpConfig.ProvenancePath
			if path == "" {
				path = filepath.Join(MultiplaneOcpConfig.ReportsDirAbsPath, "tc-rh-041-provenance.json")
			}

			By(fmt.Sprintf("recording provenance of profile %s on node %s", profile.Profile, node.Name))
		})

		It("records the deployment and probes every provenance row", reportxml.ID(tsparams.CaseProvenanceSeam),
			func() {
				var err error

				record, err = mpapi.CollectProvenance(ctx, env)
				Expect(err).ToNot(HaveOccurred(), "cannot collect the provenance record")

				results = mpapi.RunAll(ctx, rows, env)
				Expect(results).ToNot(BeEmpty(), "no row was probed, so this run proves nothing")

				AddReportEntry("tc-rh-041-row-verdicts", summarize(results))
			})

		It("writes the provenance record as its own artifact", func() {
			rendered, err := mpapi.ProvenanceJSON(record)
			Expect(err).ToNot(HaveOccurred(), "cannot render the provenance record")

			Expect(os.MkdirAll(filepath.Dir(path), 0o750)).To(Succeed(),
				"cannot create the directory for %q", path)

			Expect(os.WriteFile(path, append(rendered, '\n'), 0o600)).To(Succeed(),
				"cannot write the provenance record to %q", path)
		})

		It("writes the evidence array", func() {
			evidencePath := MultiplaneOcpConfig.ProvenanceEvidencePath
			if evidencePath == "" {
				evidencePath = filepath.Join(MultiplaneOcpConfig.ReportsDirAbsPath, "tc-rh-041-evidence.json")
			}

			evidence := mpapi.NewEvidence(tsparams.CaseProvenanceSeam, env, results).WithBaseline(baselineSource)
			Expect(evidence.Write(evidencePath)).To(Succeed(),
				"cannot write the evidence array to %q", evidencePath)
		})

		It("fails when the deployment drifted from the committed record", func() {
			for _, result := range results {
				if result.ID != "C41.6" {
					continue
				}

				Expect(result.Verdict).To(Equal(mpapi.VerdictPass),
					"the record describes a different deployment than the one measured: %s. If the move is "+
						"deliberate, commit the artifact this run wrote as the new record in the same change",
					probedDetail(result))
			}
		})

		It("has no regressions against the committed baseline", func() {
			findings := baselineSource.Baseline.Compare(results)
			Expect(findings).To(BeEmpty(),
				"the run disagrees with the %s baseline (%s):\n%s",
				baselineSource.Origin, baselineSource.Path, describe(findings))
		})
	})
