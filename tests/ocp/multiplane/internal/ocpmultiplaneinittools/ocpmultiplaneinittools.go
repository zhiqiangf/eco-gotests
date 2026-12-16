// Package ocpmultiplaneinittools imports and exposes the multiplane suite's API client and config.
package ocpmultiplaneinittools

import (
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/clients"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/internal/inittools"
	multiplaneconfig "github.com/rh-ecosystem-edge/eco-gotests/tests/ocp/multiplane/internal/ocpmultiplaneconfig"
)

var (
	// APIClient provides API access to cluster.
	APIClient *clients.Settings
	// MultiplaneOcpConfig provides access to multiplane configuration parameters.
	MultiplaneOcpConfig *multiplaneconfig.MultiplaneOcpConfig
)

// init loads all variables automatically when this package is imported. Once package is imported a user has full
// access to all vars within init function. It is recommended to import this package using dot import.
func init() {
	MultiplaneOcpConfig = multiplaneconfig.NewMultiplaneOcpConfig()
	APIClient = inittools.APIClient
}
