package mpapi

import "fmt"

// CNIOptions are the deployment inputs the CNI rows need beyond the profile.
type CNIOptions struct {
	// NVIPAMNamespace is where the NV-IPAM daemonset and its pools live.
	NVIPAMNamespace string
	// NVIPAMDaemonSet is the node daemon whose arguments declare the CNI paths.
	NVIPAMDaemonSet string
	// TFTArtifact is the path to the tft-ovnk lane artifact, empty when the lane produced none.
	TFTArtifact string
	// RequiredPlugins are the CNI binaries the primary chain must provide.
	RequiredPlugins []string
}

// DefaultRequiredPlugins are the binaries the Multus plus OVN-Kubernetes primary chain needs.
func DefaultRequiredPlugins() []string {
	return []string{"multus", "ovn-k8s-cni-overlay"}
}

// BuildCNIRows builds the runnable TC-RH-020/021/022 row set.
func BuildCNIRows(env *Env, options CNIOptions) ([]Row, error) {
	if env == nil || env.Profile == nil {
		return nil, fmt.Errorf("the CNI cases need a topology profile")
	}

	if options.NVIPAMNamespace == "" {
		options.NVIPAMNamespace = env.Profile.NNONamespace
	}

	if options.NVIPAMDaemonSet == "" {
		options.NVIPAMDaemonSet = "nv-ipam-node"
	}

	if len(options.RequiredPlugins) == 0 {
		options.RequiredPlugins = DefaultRequiredPlugins()
	}

	return RowsWithSpecs(CNICatalog(), func(spec RowSpec) (map[Layer]ProbeFunc, error) {
		return cniRowProbes(spec, options)
	})
}

// cniRowProbes returns the probes for one CNI row. An unknown row id is an error, so the catalog and
// the builders cannot drift apart silently.
func cniRowProbes(spec RowSpec, options CNIOptions) (map[Layer]ProbeFunc, error) {
	switch spec.ID {
	case "C20.1":
		return map[Layer]ProbeFunc{LayerConsumer: primaryConfigProbe()}, nil
	case "C20.2":
		return map[Layer]ProbeFunc{LayerConsumer: pluginBinaryProbe(options.RequiredPlugins)}, nil
	case "C20.3":
		return map[Layer]ProbeFunc{LayerConsumer: shadowedPluginProbe()}, nil
	case "C21.1":
		return map[Layer]ProbeFunc{
			LayerConsumer: nvipamBinDirProbe(options.NVIPAMDaemonSet, options.NVIPAMNamespace),
		}, nil
	case "C21.2":
		return map[Layer]ProbeFunc{LayerConsumer: poolNodeProbe(options.NVIPAMNamespace)}, nil
	case "C21.3":
		return map[Layer]ProbeFunc{LayerConsumer: planeRouteProbe(options.NVIPAMNamespace)}, nil
	case "C21.4":
		return map[Layer]ProbeFunc{LayerConsumer: blockedProbe(LayerConsumer,
			"needs a deliberate pod crash and a restart; this step writes to the cluster and is not part "+
				"of the read-only run")}, nil
	case "C21.5":
		return map[Layer]ProbeFunc{LayerConsumer: railPodReachabilityProbe(options)}, nil
	case "C22.1":
		return map[Layer]ProbeFunc{LayerAccepted: primaryNetworkProbe()}, nil
	case "C22.2":
		return map[Layer]ProbeFunc{
			LayerAccepted: primaryNetworkProbe(),
			LayerConsumer: tftLaneProbe(options.TFTArtifact),
		}, nil
	}

	return nil, fmt.Errorf("no probe builder for row %s", spec.ID)
}
