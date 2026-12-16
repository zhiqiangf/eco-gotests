package mpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Group version resources the provenance record reads.
var (
	// GVRNICClusterPolicy is read through the same client as the field matrix.
	// GVRClusterServiceVersion is the OLM CSV resource.
	GVRClusterServiceVersion = schema.GroupVersionResource{
		Group: "operators.coreos.com", Version: "v1alpha1", Resource: "clusterserviceversions",
	}
	// GVRNetworkConfig is the cluster network configuration, which names the primary CNI.
	GVRNetworkConfig = schema.GroupVersionResource{
		Group: "config.openshift.io", Version: "v1", Resource: "networks",
	}
)

const (
	// sriovCSVNamespace is where the Red Hat SR-IOV operator's CSV lives.
	sriovCSVNamespace = "openshift-sriov-network-operator"
	// nnoDeployment is the NVIDIA network operator deployment whose labels carry the chart version.
	nnoDeployment = "network-operator"
	// osReleaseFile names the build of the node OS.
	osReleaseFile = "/etc/os-release"
	// provenanceSchemaVersion is the shape version of the record below.
	provenanceSchemaVersion = 1
)

// ProfileIdentity is the deployment contract this record belongs to.
type ProfileIdentity struct {
	Name     string `json:"name"`
	Revision string `json:"revision"`
}

// ClusterIdentity is the platform build.
type ClusterIdentity struct {
	OCPVersion     string `json:"ocpVersion"`
	PayloadImage   string `json:"payloadImage"`
	NetworkType    string `json:"networkType"`
	NetworkTypeNow string `json:"networkTypeStatus"`
}

// OperatorIdentity is the operator set that owns the seam.
type OperatorIdentity struct {
	SriovCSV      string `json:"sriovCsv"`
	SriovVersion  string `json:"sriovVersion"`
	SriovPhase    string `json:"sriovPhase"`
	NNOChart      string `json:"nnoChart"`
	NNOAppVersion string `json:"nnoAppVersion"`
	NNODriverDTK  string `json:"nnoUseDtk"`
	NNOCNIBinDir  string `json:"nnoCniBinDir"`
}

// NodeIdentity is the node build the verdicts belong to.
type NodeIdentity struct {
	Name          string            `json:"name"`
	Kernel        string            `json:"kernel"`
	OSName        string            `json:"osName"`
	OSVersion     string            `json:"osVersion"`
	OSTreeVersion string            `json:"ostreeVersion"`
	ModulePath    string            `json:"mlx5ModulePath"`
	ModuleSigner  string            `json:"mlx5ModuleSigner"`
	Firmware      map[string]string `json:"firmware"`
}

// Provenance is the record of what this deployment is: one JSON object per run, diffable between runs,
// and the artifact every other verdict is attributed to.
type Provenance struct {
	SchemaVersion int               `json:"schemaVersion"`
	Recorded      string            `json:"recorded"`
	Profile       ProfileIdentity   `json:"profile"`
	Cluster       ClusterIdentity   `json:"cluster"`
	Operators     OperatorIdentity  `json:"operators"`
	Schemas       map[string]string `json:"crdSchemaFingerprints"`
	Images        map[string]string `json:"imageDigests"`
	Node          NodeIdentity      `json:"node"`
}

// CollectProvenance reads the whole record. It is read-only, and it is cheap enough to run once per
// case family: a verdict that cannot name its build is not evidence.
func CollectProvenance(ctx context.Context, env *Env) (Provenance, error) {
	if err := env.requireClient(); err != nil {
		return Provenance{}, err
	}

	record := Provenance{
		SchemaVersion: provenanceSchemaVersion,
		Recorded:      time.Now().UTC().Format(time.RFC3339),
		Schemas:       map[string]string{},
		Images:        map[string]string{},
	}

	record.Profile = ProfileIdentity{Name: env.Profile.Profile, Revision: env.Profile.Revision}
	record.Cluster = collectClusterIdentity(ctx, env)
	record.Operators = collectOperatorIdentity(ctx, env)
	record.Schemas = crdSchemaFingerprints(ctx, env)
	record.Images = provenanceImageDigests(ctx, env)

	node, err := collectNodeIdentity(ctx, env)
	if err != nil {
		return record, err
	}

	record.Node = node

	return record, nil
}

// collectClusterIdentity reads the OCP build and the primary network type.
func collectClusterIdentity(ctx context.Context, env *Env) ClusterIdentity {
	identity := ClusterIdentity{OCPVersion: clusterVersion(ctx, env)}

	object, err := env.Client.Interface.Resource(clusterVersionGVR).Get(ctx, "version", metav1.GetOptions{})
	if err == nil {
		identity.PayloadImage, _, _ = unstructured.NestedString(object.Object, "status", "desired", "image")
	}

	network, err := env.Client.Interface.Resource(GVRNetworkConfig).Get(ctx, "cluster", metav1.GetOptions{})
	if err == nil {
		identity.NetworkType, _, _ = unstructured.NestedString(network.Object, "spec", "networkType")
		identity.NetworkTypeNow, _, _ = unstructured.NestedString(network.Object, "status", "networkType")
	}

	return identity
}

// collectOperatorIdentity reads the CSV and the NVIDIA operator's declared versions.
func collectOperatorIdentity(ctx context.Context, env *Env) OperatorIdentity {
	identity := OperatorIdentity{}

	csvs, err := env.Client.Interface.Resource(GVRClusterServiceVersion).Namespace(sriovCSVNamespace).
		List(ctx, metav1.ListOptions{})
	if err == nil {
		for _, item := range csvs.Items {
			phase, _, _ := unstructured.NestedString(item.Object, "status", "phase")
			if phase != "Succeeded" {
				continue
			}

			identity.SriovCSV = item.GetName()
			identity.SriovPhase = phase
			identity.SriovVersion, _, _ = unstructured.NestedString(item.Object, "spec", "version")

			break
		}
	}

	deployment, err := env.Client.AppsV1Interface.Deployments(env.Profile.NNONamespace).
		Get(ctx, nnoDeployment, metav1.GetOptions{})
	if err != nil {
		return identity
	}

	identity.NNOChart = deployment.Labels["helm.sh/chart"]
	identity.NNOAppVersion = deployment.Labels["app.kubernetes.io/version"]

	for _, container := range deployment.Spec.Template.Spec.Containers {
		for _, variable := range container.Env {
			switch variable.Name {
			case "USE_DTK":
				identity.NNODriverDTK = variable.Value
			case "CNI_BIN_DIR":
				identity.NNOCNIBinDir = variable.Value
			}
		}
	}

	return identity
}

// provenanceCRDs are the CRDs whose schema decides whether a field in the matrix can even be set.
func provenanceCRDs() []schema.GroupVersionResource {
	return []schema.GroupVersionResource{
		GVRPoolConfig, GVRNodePolicy, GVRNicClusterPolicy, GVRCIDRPool,
		GVRMachineConfig, GVRMachineConfigPool,
	}
}

// crdSchemaFingerprints hashes each CRD version's structural schema, so a schema change is visible as a
// value rather than as a surprise.
func crdSchemaFingerprints(ctx context.Context, env *Env) map[string]string {
	fingerprints := map[string]string{}

	for _, gvr := range provenanceCRDs() {
		name := crdName(gvr)

		object, err := env.Client.Interface.Resource(crdGVR).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			fingerprints[name] = "absent"

			continue
		}

		schemaMap, found := versionSchema(object.Object, gvr.Version)
		if !found {
			fingerprints[name] = "no-schema"

			continue
		}

		fingerprints[name] = fingerprint(schemaMap)
	}

	return fingerprints
}

// versionSchema returns the structural schema of one served version.
func versionSchema(object map[string]any, version string) (map[string]any, bool) {
	versions, _, _ := unstructured.NestedSlice(object, "spec", "versions")

	for _, entry := range versions {
		versionMap, ok := entry.(map[string]any)
		if !ok || versionMap["name"] != version {
			continue
		}

		schemaMap, _, _ := unstructured.NestedMap(versionMap, "schema", "openAPIV3Schema")

		return schemaMap, len(schemaMap) > 0
	}

	return nil, false
}

// fingerprint hashes a value using encoding/json's deterministic map ordering.
func fingerprint(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "unhashable"
	}

	sum := sha256.Sum256(encoded)

	return hex.EncodeToString(sum[:])
}

// provenanceImageDigests records the digest of every image the seam runs.
func provenanceImageDigests(ctx context.Context, env *Env) map[string]string {
	digests := map[string]string{}

	for _, namespace := range []string{sriovCSVNamespace, env.Profile.NNONamespace} {
		unsigned, err := imageDigests(ctx, env, namespace)
		if err != nil {
			continue
		}

		for _, reference := range unsigned {
			name, digest, found := strings.Cut(reference, "@")
			if !found {
				digests[name] = reference

				continue
			}

			digests[name] = digest
		}
	}

	return digests
}

// collectNodeIdentity reads the node build and NIC firmware.
func collectNodeIdentity(ctx context.Context, env *Env) (NodeIdentity, error) {
	identity := NodeIdentity{Name: env.Host.Node(), Firmware: map[string]string{}}

	kernel, err := env.Host.Read(ctx, "uname -r")
	if err != nil {
		return identity, err
	}

	identity.Kernel = strings.TrimSpace(kernel)

	osRelease, err := env.Host.Read(ctx, "cat "+osReleaseFile)
	if err == nil {
		identity.OSName = osReleaseValue(osRelease, "NAME")
		identity.OSVersion = osReleaseValue(osRelease, "VERSION")
		identity.OSTreeVersion = osReleaseValue(osRelease, "OSTREE_VERSION")
	}

	moduleInfo, err := env.Host.Read(ctx, "modinfo mlx5_core")
	if err == nil {
		identity.ModulePath = moduleField(moduleInfo, "filename")
		identity.ModuleSigner = moduleField(moduleInfo, "signer")
	}

	identity.Firmware = firmwareVersions(ctx, env)

	return identity, nil
}

// osReleaseValue returns one value from /etc/os-release, with its quoting removed.
func osReleaseValue(contents, key string) string {
	for _, line := range strings.Split(contents, "\n") {
		if value, found := strings.CutPrefix(strings.TrimSpace(line), key+"="); found {
			return strings.Trim(value, `"'`)
		}
	}

	return ""
}

// firmwareVersions reads the firmware version of each InfiniBand device on the node.
func firmwareVersions(ctx context.Context, env *Env) map[string]string {
	firmware := map[string]string{}

	devices, err := env.Host.Read(ctx, "ls /sys/class/infiniband")
	if err != nil || strings.TrimSpace(devices) == "" {
		return firmware
	}

	for _, device := range strings.Fields(devices) {
		version, readErr := env.Host.Read(ctx, "cat /sys/class/infiniband/"+device+"/fw_ver")
		if readErr != nil {
			continue
		}

		firmware[device] = strings.TrimSpace(version)
	}

	return firmware
}

// contract returns the parts of the record a run must not silently change: the deployment identity and
// the schemas that decide which fields exist.
func (record Provenance) contract() map[string]string {
	fields := map[string]string{
		"profile.name":            record.Profile.Name,
		"profile.revision":        record.Profile.Revision,
		"cluster.ocpVersion":      record.Cluster.OCPVersion,
		"cluster.payloadImage":    record.Cluster.PayloadImage,
		"cluster.networkType":     record.Cluster.NetworkType,
		"operators.sriovCsv":      record.Operators.SriovCSV,
		"operators.sriovVersion":  record.Operators.SriovVersion,
		"operators.nnoChart":      record.Operators.NNOChart,
		"operators.nnoAppVersion": record.Operators.NNOAppVersion,
		"operators.nnoUseDtk":     record.Operators.NNODriverDTK,
	}

	for name, hash := range record.Schemas {
		fields["crd."+name] = hash
	}

	return fields
}

// Drift describes how the current record differs from the committed one.
type Drift struct {
	// Field is the dotted path that changed.
	Field string
	// Recorded is the committed value.
	Recorded string
	// Observed is today's value.
	Observed string
}

// Describe renders one drift for a failure message.
func (drift Drift) Describe() string {
	return fmt.Sprintf("%s: recorded %q, now %q", drift.Field, drift.Recorded, drift.Observed)
}

// CompareDrift reports the contract fields that changed since the record was committed.
func (record Provenance) CompareDrift(committed Provenance) []Drift {
	expected := committed.contract()
	observed := record.contract()
	drift := []Drift{}

	for _, field := range sortedKeys(expected) {
		want := expected[field]
		got, found := observed[field]

		if !found {
			drift = append(drift, Drift{Field: field, Recorded: want, Observed: "absent"})

			continue
		}

		if got != want {
			drift = append(drift, Drift{Field: field, Recorded: want, Observed: got})
		}
	}

	return drift
}
