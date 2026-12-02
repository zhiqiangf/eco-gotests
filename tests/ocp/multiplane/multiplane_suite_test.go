package multiplane

import (
	"runtime"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/namespace"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/reportxml"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/internal/cluster"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/internal/params"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/internal/reporter"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/internal/sriovoperator"
	. "github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/ocpmultiplaneinittools"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/tsparams"
	_ "github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/tests"
)

var (
	_, currentFile, _, _ = runtime.Caller(0)
	testNS               = namespace.NewBuilder(APIClient, tsparams.TestNamespaceName)
)

func TestMultiplane(t *testing.T) {
	if MultiplaneOcpConfig == nil {
		t.Fatal("MultiplaneOcpConfig is nil: config init failed (see NewMultiplaneOcpConfig logs)")
	}

	_, reporterConfig := GinkgoConfiguration()
	reporterConfig.JUnitReport = MultiplaneOcpConfig.GetJunitReportPath(currentFile)

	RegisterFailHandler(Fail)
	RunSpecs(t, "multiplane", Label(tsparams.Labels...), reporterConfig)
}

var _ = BeforeSuite(func() {
	if MultiplaneOcpConfig == nil {
		Fail("MultiplaneOcpConfig is nil: config init failed (see NewMultiplaneOcpConfig logs)")
	}

	By("Creating the disposable test namespace")

	// The suite creates only this namespace and objects inside it. Profile-owned
	// policies, networks, bridges and pools are verified in place and never written.
	for key, value := range params.PrivilegedNSLabels {
		testNS.WithLabel(key, value)
	}

	_, err := testNS.Create()
	Expect(err).ToNot(HaveOccurred(), "error to create test namespace")

	By("Verifying if the SR-IOV operator is deployed")

	err = sriovoperator.IsSriovDeployed(APIClient, MultiplaneOcpConfig.OcpMultiplaneOperatorNamespace)
	Expect(err).ToNot(HaveOccurred(),
		"cluster does not have a deployed SR-IOV operator; the multiplane profile requires one")

	By("Pulling the workload image only when one is configured")

	if MultiplaneOcpConfig.OcpMultiplaneTestContainer != "" {
		err = cluster.PullTestImageOnNodes(
			APIClient, MultiplaneOcpConfig.OcpMultiplaneWorkerLabel,
			MultiplaneOcpConfig.OcpMultiplaneTestContainer, int(tsparams.DefaultTimeout.Seconds()))
		Expect(err).ToNot(HaveOccurred(), "failed to pull test image on nodes")
	}
})

var _ = AfterSuite(func() {
	if MultiplaneOcpConfig == nil {
		return
	}

	By("Deleting the disposable test namespace")

	err := testNS.DeleteAndWait(tsparams.DefaultTimeout)
	Expect(err).ToNot(HaveOccurred(), "error to delete test namespace")
})

var _ = JustAfterEach(func() {
	reporter.ReportIfFailed(
		CurrentSpecReport(), currentFile, tsparams.ReporterNamespacesToDump, tsparams.ReporterCRDsToDump)
})

var _ = ReportAfterSuite("", func(report Report) {
	reportxml.Create(report, MultiplaneOcpConfig.GetReportPath(), MultiplaneOcpConfig.TCPrefix)
})
