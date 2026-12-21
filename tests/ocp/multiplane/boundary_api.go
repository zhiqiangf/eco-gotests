package multiplane

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/reportxml"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/mpapi"
	. "github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/ocpmultiplaneinittools"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/tsparams"
)

// The field matrix answers one question per row: for a field the NVIDIA stack writes into a Red Hat
// API, does something on the Red Hat side act on it, on the host, in this build? Reconciliation
// status cannot answer it, so every verdict names a host artifact.
var _ = Describe("Multiplane boundary: TC-RH-010 API field matrix",
	Ordered,
	Label(tsparams.LabelBoundary, tsparams.LabelReadOnly, tsparams.LabelFieldMatrix),
	func() {
		var (
			ctx            context.Context
			env            *mpapi.Env
			rows           []mpapi.Row
			results        []mpapi.RowResult
			baselineSource *mpapi.BaselineSource
		)

		BeforeAll(func() {
			Expect(APIClient).ToNot(BeNil(),
				"the field matrix needs a cluster client; set KUBECONFIG")

			profilePath, err := MultiplaneOcpConfig.GetProfilePath()
			Expect(err).ToNot(HaveOccurred(),
				"the topology profile is input: the suite never guesses an object name")

			profile, err := mpapi.LoadProfile(profilePath)
			Expect(err).ToNot(HaveOccurred(), "cannot load the topology profile %q", profilePath)

			// Baselines resolve per profile: an explicit override wins, then a baselines/
			// directory next to the profile, then the embedded default.
			var baselineErr error

			baselineSource, baselineErr = mpapi.LoadBaselineWithOrigin(mpapi.CaseKeyFieldMatrix,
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

			rows, err = mpapi.BuildFieldMatrixRows(env)
			Expect(err).ToNot(HaveOccurred(), "cannot build the field matrix rows")

			By(fmt.Sprintf("verifying profile %s revision %s on node %s",
				profile.Profile, profile.Revision, node.Name))
		})

		It("probes every row across all five layers", reportxml.ID(tsparams.CaseFieldMatrix), func() {
			results = mpapi.RunAll(ctx, rows, env)

			Expect(results).ToNot(BeEmpty(), "no row was probed, so this run proves nothing")
			AddReportEntry("tc-rh-010-row-verdicts", summarize(results))
		})

		It("writes the evidence array", func() {
			evidencePath := MultiplaneOcpConfig.EvidencePath
			if evidencePath == "" {
				evidencePath = filepath.Join(MultiplaneOcpConfig.ReportsDirAbsPath, "tc-rh-010-evidence.json")
			}

			evidence := mpapi.NewEvidence(tsparams.CaseFieldMatrix, env, results).WithBaseline(baselineSource)
			Expect(evidence.Write(evidencePath)).To(Succeed(),
				"cannot write the evidence array to %q", evidencePath)
		})

		It("refuses to trust a run whose control rows did not pass", func() {
			Expect(mpapi.CalibrationError(results)).ToNot(HaveOccurred(),
				"a control row is the only evidence that the probe method works; fix the probe before judging any other row")
		})

		It("has no regressions against the committed baseline", func() {
			findings := baselineSource.Baseline.Compare(results)
			Expect(findings).To(BeEmpty(), "the run disagrees with the %s baseline (%s):\n%s",
				baselineSource.Origin, baselineSource.Path, describe(findings))
		})

		It("names a tracker for every fail-silent row", func() {
			Expect(results).ToNot(BeEmpty(), "no row was probed")

			var untracked []string

			for _, result := range results {
				if result.Verdict == mpapi.VerdictFailSilent && result.FailSilentIssue == "" {
					untracked = append(untracked, result.ID)
				}
			}

			Expect(untracked).To(BeEmpty(),
				"a field was accepted and had no host effect, and nothing tracks it: rows %s",
				strings.Join(untracked, ", "))
		})
	})

// summarize renders the row table a reader needs in the log and the report.
func summarize(results []mpapi.RowResult) string {
	lines := make([]string, 0, len(results)+1)
	lines = append(lines, "row  verdict        field")

	for _, result := range results {
		lines = append(lines, fmt.Sprintf("%-4s %-14s %s", result.ID, result.Verdict, result.Field))
	}

	return strings.Join(lines, "\n")
}

// probedDetail returns the detail of the first layer that was actually probed, for failure messages
// that must not point at a layer the row never claimed to check.
func probedDetail(result mpapi.RowResult) string {
	for _, layer := range result.Layers {
		if layer.Status != mpapi.StatusNotRun {
			return string(layer.Status) + ": " + layer.Detail
		}
	}

	return "no layer probed"
}

// describe renders findings for a failure message.
func describe(findings []mpapi.Finding) string {
	lines := make([]string, 0, len(findings))

	for _, finding := range findings {
		lines = append(lines, fmt.Sprintf("[%s] %s: %s", finding.Kind, finding.ID, finding.Message))
	}

	return strings.Join(lines, "\n")
}
