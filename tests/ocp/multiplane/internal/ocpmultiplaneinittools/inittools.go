// Package ocpmultiplaneinittools loads the suite configuration and API client.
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

// init loads configuration and the API client when the package is imported. It is
// recommended to import this package using dot import.
func init() {
	MultiplaneOcpConfig = multiplaneconfig.NewMultiplaneOcpConfig()
	APIClient = inittools.APIClient
}
