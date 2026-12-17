// Package ocpmultiplaneconfig provides multiplane-specific configuration for OCP tests.
package ocpmultiplaneconfig

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/kelseyhightower/envconfig"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/internal/ocpconfig"
	"gopkg.in/yaml.v2"
)

const (
	// PathToDefaultOcpMultiplaneParamsFile path to config file with default multiplane parameters.
	PathToDefaultOcpMultiplaneParamsFile = "default.yaml"
)

// MultiplaneOcpConfig type keeps multiplane boundary suite configuration.
type MultiplaneOcpConfig struct {
	*ocpconfig.OcpConfig

	// ProfilePath points at the topology profile the suite verifies. Every probe reads the
	// profile; no probe accepts a literal object name from Go code.
	ProfilePath string `yaml:"profile_path" envconfig:"ECO_OCP_MULTIPLANE_PROFILE"`
	// Node overrides the node picked from the profile for host reads.
	Node string `yaml:"node" envconfig:"ECO_OCP_MULTIPLANE_NODE"`
	// BaselinePath overrides the committed baseline file for TC-RH-010.
	BaselinePath string `yaml:"baseline_path" envconfig:"ECO_OCP_MULTIPLANE_BASELINE"`
	// EvidencePath is the file the per-row evidence array is written to. Empty disables the write.
	EvidencePath string `yaml:"evidence_path" envconfig:"ECO_OCP_MULTIPLANE_EVIDENCE"`
	// AllowBaselineMissing keeps a run going on a cluster with no committed baseline for it.
	AllowBaselineMissing bool `yaml:"allow_baseline_missing" envconfig:"ECO_OCP_MULTIPLANE_ALLOW_BASELINE_MISSING"`
	// CNIEvidencePath is the file the CNI family's evidence array is written to.
	CNIEvidencePath string `yaml:"cni_evidence_path" envconfig:"ECO_OCP_MULTIPLANE_CNI_EVIDENCE"`
	// NVIPAMDaemonSet is the node daemon whose arguments declare the NV-IPAM CNI paths.
	NVIPAMDaemonSet string `yaml:"nvipam_daemonset" envconfig:"ECO_OCP_MULTIPLANE_NVIPAM_DAEMONSET"`
	// TFTArtifact is the tft-ovnk lane artifact that TC-RH-022 uses as evidence.
	TFTArtifact string `yaml:"tft_artifact" envconfig:"ECO_OCP_MULTIPLANE_TFT_ARTIFACT"`
	// SecurityEvidencePath is the file the security family's evidence array is written to.
	SecurityEvidencePath string `yaml:"security_evidence_path" envconfig:"ECO_OCP_MULTIPLANE_SECURITY_EVIDENCE"`
	// PlatformEvidencePath is the file the platform lifecycle family's evidence array is written to.
	PlatformEvidencePath string `yaml:"platform_evidence_path" envconfig:"ECO_OCP_MULTIPLANE_PLATFORM_EVIDENCE"`
	// ProvenancePath is where the provenance record itself is written. It is the artifact a run is
	// attributed to, so it is separate from the per-row evidence array.
	ProvenancePath string `yaml:"provenance_path" envconfig:"ECO_OCP_MULTIPLANE_PROVENANCE"`
	// ProvenanceEvidencePath is the file the provenance family's evidence array is written to.
	ProvenanceEvidencePath string `yaml:"provenance_evidence_path" envconfig:"ECO_OCP_MULTIPLANE_PROVENANCE_EVIDENCE"`
	// DiagnosticBundlePath is the directory the diagnosis bundle is collected into.
	DiagnosticBundlePath string `yaml:"diagnostic_bundle_path" envconfig:"ECO_OCP_MULTIPLANE_DIAG_BUNDLE"`
	// DiagnosticsEvidencePath is the file the diagnostics family's evidence array is written to.
	DiagnosticsEvidencePath string `yaml:"diagnostics_evidence_path" envconfig:"ECO_OCP_MULTIPLANE_DIAG_EVIDENCE"`
	// SupportabilityEvidencePath is the file the supportability family's evidence array is written to.
	SupportabilityEvidencePath string `yaml:"supportability_evidence_path" envconfig:"ECO_OCP_MULTIPLANE_SUPPORTABILITY_EVIDENCE"` //nolint:lll // a struct tag cannot be wrapped
}

// NewMultiplaneOcpConfig returns instance of MultiplaneOcpConfig.
func NewMultiplaneOcpConfig() *MultiplaneOcpConfig {
	log.Print("Creating new MultiplaneOcpConfig struct")

	var multiplaneOcpConf MultiplaneOcpConfig

	multiplaneOcpConf.OcpConfig = ocpconfig.NewOcpConfig()

	if multiplaneOcpConf.OcpConfig == nil {
		log.Print("Error to initialize OcpConfig")

		return nil
	}

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		log.Print("Error: unable to determine config file path")

		return nil
	}

	baseDir := filepath.Dir(filename)
	confFile := filepath.Join(baseDir, PathToDefaultOcpMultiplaneParamsFile)

	err := readFile(&multiplaneOcpConf, confFile)
	if err != nil {
		log.Printf("Error to read config file %s: %v", confFile, err)

		return nil
	}

	err = readEnv(&multiplaneOcpConf)
	if err != nil {
		log.Printf("Error to read environment variables: %v", err)

		return nil
	}

	return &multiplaneOcpConf
}

// GetProfilePath returns the configured profile path and refuses to run without one.
func (cfg *MultiplaneOcpConfig) GetProfilePath() (string, error) {
	if cfg.ProfilePath == "" {
		return "", fmt.Errorf("no topology profile configured, set ECO_OCP_MULTIPLANE_PROFILE")
	}

	return cfg.ProfilePath, nil
}

func readFile(multiplaneOcpConfig *MultiplaneOcpConfig, cfgFile string) error {
	openedCfgFile, err := os.Open(cfgFile)
	if err != nil {
		return err
	}

	defer func() {
		_ = openedCfgFile.Close()
	}()

	decoder := yaml.NewDecoder(openedCfgFile)

	err = decoder.Decode(multiplaneOcpConfig)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}

	return nil
}

func readEnv(multiplaneOcpConfig *MultiplaneOcpConfig) error {
	err := envconfig.Process("", multiplaneOcpConfig)
	if err != nil {
		return err
	}

	return nil
}
