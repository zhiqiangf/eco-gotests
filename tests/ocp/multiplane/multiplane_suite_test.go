package multiplane

import (
	"runtime"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/reportxml"
	. "github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/ocpmultiplaneinittools"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/tsparams"
)

var _, currentFile, _, _ = runtime.Caller(0)

// TestMultiplane runs the multiplane boundary suite. It verifies a frozen topology profile: it never
// creates the policy, NAD or bridge it checks, and it never changes node state.
func TestMultiplane(t *testing.T) {
	if MultiplaneOcpConfig == nil {
		t.Fatal("MultiplaneOcpConfig is nil: config init failed (see NewMultiplaneOcpConfig logs)")
	}

	_, reporterConfig := GinkgoConfiguration()
	reporterConfig.JUnitReport = MultiplaneOcpConfig.GetJunitReportPath(currentFile)

	RegisterFailHandler(Fail)
	RunSpecs(t, "multiplane", Label(tsparams.LabelSuite), reporterConfig)
}

var _ = ReportAfterSuite("", func(report Report) {
	reportxml.Create(report, MultiplaneOcpConfig.GetReportPath(), MultiplaneOcpConfig.TCPrefix)
})
