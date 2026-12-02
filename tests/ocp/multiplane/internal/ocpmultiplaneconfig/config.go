// Package ocpmultiplaneconfig provides multiplane-specific configuration for OCP
// tests. Nothing here identifies a lab: worker names, planes, networks and
// resources come from the profile file named by ECO_OCP_MULTIPLANE_PROFILE.
package ocpmultiplaneconfig

import (
	"errors"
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
	// PathToDefaultOcpMultiplaneParamsFile is the config file with suite defaults.
	PathToDefaultOcpMultiplaneParamsFile = "default.yaml"
)

// MultiplaneOcpConfig keeps configuration for the multiplane verification suite.
type MultiplaneOcpConfig struct {
	*ocpconfig.OcpConfig
	OcpMultiplaneOperatorNamespace string `yaml:"sriov_operator_namespace" envconfig:"ECO_OCP_MULTIPLANE_OPERATOR_NAMESPACE"`
	OcpMultiplaneWorkerLabel       string `yaml:"worker_label" envconfig:"ECO_OCP_MULTIPLANE_WORKER_LABEL"`
	OcpMultiplaneTestContainer     string `yaml:"ocp_multiplane_test_container" envconfig:"ECO_OCP_MULTIPLANE_TEST_CONTAINER"`
	OcpMultiplaneProfilePath       string `yaml:"profile_path" envconfig:"ECO_OCP_MULTIPLANE_PROFILE"`
	Disruptive                     bool   `yaml:"disruptive" envconfig:"ECO_OCP_MULTIPLANE_DISRUPTIVE"`
}

// NewMultiplaneOcpConfig returns an instance of MultiplaneOcpConfig.
func NewMultiplaneOcpConfig() *MultiplaneOcpConfig {
	log.Print("Creating new MultiplaneOcpConfig struct")

	multiplaneConfig := MultiplaneOcpConfig{}
	multiplaneConfig.OcpConfig = ocpconfig.NewOcpConfig()

	if multiplaneConfig.OcpConfig == nil {
		log.Print("Error to initialize OcpConfig")

		return nil
	}

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		log.Print("Error: unable to determine config file path")

		return nil
	}

	confFile := filepath.Join(filepath.Dir(filename), PathToDefaultOcpMultiplaneParamsFile)
	if err := readFile(&multiplaneConfig, confFile); err != nil {
		log.Printf("Error to read config file %s: %v", confFile, err)

		return nil
	}

	if err := readEnv(&multiplaneConfig); err != nil {
		log.Printf("Error to read environment variables: %v", err)

		return nil
	}

	return &multiplaneConfig
}

// readFile reads YAML defaults from cfgFile into multiplaneOcpConfig.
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

// readEnv applies ECO_OCP_MULTIPLANE_* environment variables over the file defaults.
func readEnv(multiplaneOcpConfig *MultiplaneOcpConfig) error {
	return envconfig.Process("", multiplaneOcpConfig)
}
