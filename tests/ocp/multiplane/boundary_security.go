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

// Privilege and trust are the two things a lab gets wrong first, because a workaround is easier than a
// decision. These cases write down the privilege minimum and fail when it grows; record what the
// cluster enforces about signatures per image digest; and produce a namespace-scoped credential that
// can run traffic but cannot change the configuration under test.
var _ = Describe("Multiplane boundary: TC-RH-030/031/032 security and trust",
	Ordered,
	Label(tsparams.LabelBoundary, tsparams.LabelReadOnly, tsparams.LabelSecurity),
	func() {
		var (
			ctx            context.Context
			profilePath    string
			baselineSource *mpapi.BaselineSource
			baselineErr    error
			env            *mpapi.Env
			runner         mpapi.TrafficRunner
			rows           []mpapi.Row
			results        []mpapi.RowResult
		)

		BeforeAll(func() {
			Expect(APIClient).ToNot(BeNil(), "the security cases need a cluster client; set KUBECONFIG")

			var profileErr error

			profilePath, profileErr = MultiplaneOcpConfig.GetProfilePath()
			Expect(profileErr).ToNot(HaveOccurred(),
				"the topology profile is input: the suite never guesses a workload namespace")

			profile, err := mpapi.LoadProfile(profilePath)
			Expect(err).ToNot(HaveOccurred(), "cannot load the topology profile %q", profilePath)

			// Baselines resolve per profile: an explicit override wins, then a baselines/
			// directory next to the profile, then the embedded default. The origin is
			// recorded in the evidence so a verdict names the expectations it was diffed
			// against.
			baselineSource, baselineErr = mpapi.LoadBaselineWithOrigin(mpapi.CaseKeySecurityFamily,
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

			// TC-RH-032 produces a credential: this is the suite's only cluster write, and it stays
			// inside the suite's own namespace.
			runner = mpapi.DefaultTrafficRunner(tsparams.TestNamespaceName)
			Expect(mpapi.EnsureTrafficRunner(ctx, env, runner)).To(Succeed(),
				"cannot create the namespace-scoped traffic runner")

			rows, err = mpapi.BuildSecurityRows(env, runner)
			Expect(err).ToNot(HaveOccurred(), "cannot build the security rows")

			By(fmt.Sprintf("verifying security seam of profile %s; runner %s", profile.Profile, runner.User()))
		})

		It("probes every security row", reportxml.ID(tsparams.CaseSecuritySeam), func() {
			results = mpapi.RunAll(ctx, rows, env)

			Expect(results).ToNot(BeEmpty(), "no row was probed, so this run proves nothing")
			AddReportEntry("tc-rh-030-031-032-row-verdicts", summarize(results))
		})

		It("writes the evidence array", func() {
			evidencePath := MultiplaneOcpConfig.SecurityEvidencePath
			if evidencePath == "" {
				evidencePath = filepath.Join(MultiplaneOcpConfig.ReportsDirAbsPath, "tc-rh-security-evidence.json")
			}

			evidence := mpapi.NewEvidence(tsparams.CaseSecuritySeam, env, results).WithBaseline(baselineSource)
			Expect(evidence.Write(evidencePath)).To(Succeed(),
				"cannot write the evidence array to %q", evidencePath)
		})

		It("fails when the privilege set grows beyond the written-down minimum", func() {
			for _, result := range results {
				if result.ID != "C30.2" {
					continue
				}

				Expect(result.Verdict).ToNot(Equal(mpapi.VerdictFail),
					"a workload holds privilege above the written-down set: edit internal/mpapi/baselines/"+
						"tc-rh-030-privileges.json only as a reviewed decision, not to make this pass")
			}
		})

		It("proves the runner's forbidden write is rejected", func() {
			for _, result := range results {
				if result.ID != "C32.2" {
					continue
				}

				Expect(result.Verdict).To(Equal(mpapi.VerdictPass),
					"the least-privilege credential is not least privilege: %s", result.Layers[0].Detail)
			}
		})

		It("has no regressions against the committed baseline", func() {
			findings := baselineSource.Baseline.Compare(results)
			Expect(findings).To(BeEmpty(),
				"the run disagrees with the %s baseline (%s):\n%s",
				baselineSource.Origin, baselineSource.Path, describe(findings))
		})
	})
