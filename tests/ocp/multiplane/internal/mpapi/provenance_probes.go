package mpapi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// provenanceContractFile is the committed provenance contract's name, in both locations.
const provenanceContractFile = "tc-rh-041-provenance.json"

// loadProvenanceRecord reads the provenance contract for this deployment: a
// profile-scoped record next to the profile wins, the embedded one is the fallback.
// A profile-scoped record is the point of the mechanism - the embedded one describes
// whichever deployment was measured first, and every other cluster reads as drift.
func loadProvenanceRecord(profilePath string) (Provenance, error) {
	data, err := readProvenanceContract(profilePath)
	if err != nil {
		return Provenance{}, err
	}

	record, err := parseProvenance(data)
	if err != nil {
		return Provenance{}, err
	}

	if record.SchemaVersion != provenanceSchemaVersion {
		return Provenance{}, fmt.Errorf("committed provenance record has schemaVersion %d, want %d",
			record.SchemaVersion, provenanceSchemaVersion)
	}

	return record, nil
}

// readProvenanceContract finds the provenance contract: profile-scoped first, embedded fallback.
func readProvenanceContract(profilePath string) ([]byte, error) {
	if profilePath != "" {
		candidate := filepath.Join(filepath.Dir(profilePath), "baselines", provenanceContractFile)

		contents, err := os.ReadFile(candidate)
		if err == nil {
			return contents, nil
		}

		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("cannot read profile provenance contract %q: %w", candidate, err)
		}

		// Absent falls through to the embedded default.
	}

	data, err := baselineFS.ReadFile(path.Join("baselines", provenanceContractFile))
	if err != nil {
		return nil, fmt.Errorf("%w: commit the artifact the first run writes", errNoProvenanceRecord)
	}

	return data, nil
}

// identityProbe records the cluster build and passes when every field was readable.
func identityProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		record, err := CollectProvenance(ctx, env)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		result.HostArtifact = fmt.Sprintf("ocp=%s payload=%s networkType=%s/%s",
			record.Cluster.OCPVersion, shortDigest(record.Cluster.PayloadImage),
			record.Cluster.NetworkType, record.Cluster.NetworkTypeNow)

		if record.Cluster.OCPVersion == "" || record.Cluster.PayloadImage == "" {
			result.Status = StatusFail
			result.Detail = "the platform build cannot be named: no OCP version or payload image"

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("platform build recorded: %s", record.Cluster.OCPVersion)

		return result
	}
}

// operatorProbe records the operator versions that own the seam.
func operatorProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		operators := collectOperatorIdentity(ctx, env)
		result.HostArtifact = fmt.Sprintf("sriov csv=%s version=%s phase=%s; nno chart=%s app=%s useDTK=%s cniBinDir=%s",
			operators.SriovCSV, operators.SriovVersion, operators.SriovPhase, operators.NNOChart,
			operators.NNOAppVersion, operators.NNODriverDTK, operators.NNOCNIBinDir)

		missing := []string{}
		if operators.SriovCSV == "" {
			missing = append(missing, "a succeeded SR-IOV CSV")
		}

		if operators.NNOChart == "" && operators.NNOAppVersion == "" {
			missing = append(missing, "the NVIDIA operator chart or app version")
		}

		if len(missing) > 0 {
			result.Status = StatusBlocked
			result.Detail = "the operator set cannot be named: missing " + strings.Join(missing, ", ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("operator set recorded: SR-IOV %s, NVIDIA %s", operators.SriovVersion,
			firstNonEmpty(operators.NNOChart, operators.NNOAppVersion))

		return result
	}
}

// digestProbe records the digest of every image the seam runs.
func digestProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		digests := provenanceImageDigests(ctx, env)
		pairs := make([]string, 0, len(digests))

		for _, name := range sortedKeys(digests) {
			pairs = append(pairs, name+"@"+digests[name])
		}

		result.HostArtifact = strings.Join(pairs, "; ")

		if len(digests) == 0 {
			result.Status = StatusBlocked
			result.Detail = "no running image carries a digest: is the operator stack deployed"

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("%d component images recorded by digest", len(digests))

		return result
	}
}

// schemaProbe fingerprints the CRD schemas and compares them with the committed record.
func schemaProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		committed, err := loadProvenanceRecord(env.ProfilePath)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		current := crdSchemaFingerprints(ctx, env)
		pairs := make([]string, 0, len(current))

		for _, name := range sortedKeys(current) {
			pairs = append(pairs, name+"="+shortDigest(current[name]))
		}

		result.HostArtifact = "sha256 of each served structural schema: " + strings.Join(pairs, ", ")

		changed := []string{}

		for _, name := range sortedKeys(committed.Schemas) {
			recorded := committed.Schemas[name]
			observed, found := current[name]

			if !found || observed != recorded {
				changed = append(changed, fmt.Sprintf("%s: recorded %s, now %s",
					name, shortDigest(recorded), shortDigest(observed)))
			}
		}

		if len(changed) > 0 {
			result.Status = StatusFail
			result.Detail = "a CRD schema changed since the record was committed (a version move): " +
				strings.Join(changed, "; ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("%d CRD schema fingerprints match the committed record", len(committed.Schemas))

		return result
	}
}

// nodeProbe records the node build, module provenance and NIC firmware.
func nodeProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		node, err := collectNodeIdentity(ctx, env)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		firmware := make([]string, 0, len(node.Firmware))

		for _, device := range sortedKeys(node.Firmware) {
			firmware = append(firmware, device+"="+node.Firmware[device])
		}

		result.HostArtifact = fmt.Sprintf("kernel=%s os=%s %s ostree=%s; %s; %s; firmware=%s",
			node.Kernel, node.OSName, node.OSVersion, node.OSTreeVersion,
			node.ModulePath, node.ModuleSigner, strings.Join(firmware, ","))

		if node.Kernel == "" {
			result.Status = StatusFail
			result.Detail = "the node kernel cannot be read, so no verdict on this node is attributable"

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("node build recorded: kernel %s, %d NIC firmware value(s)", node.Kernel,
			len(node.Firmware))

		return result
	}
}

// driftProbe compares the whole record with the committed one and names what moved.
func driftProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		committed, err := loadProvenanceRecord(env.ProfilePath)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		current, err := CollectProvenance(ctx, env)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		drift := current.CompareDrift(committed)
		described := make([]string, 0, len(drift))

		for _, finding := range drift {
			described = append(described, finding.Describe())
		}

		result.HostArtifact = fmt.Sprintf("contract fields compared: profile, platform build, operator set, "+
			"%d CRD schemas; drifted=%d", len(committed.Schemas), len(drift))

		if len(drift) > 0 {
			result.Status = StatusFail
			result.Detail = "the deployment moved since the record was committed: " + strings.Join(described, "; ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("no contract drift: %d fields match the committed record",
			len(committed.contract()))

		return result
	}
}

// shortDigest keeps a sha256 or an image reference readable in a log line.
func shortDigest(value string) string {
	if value == "" {
		return "unrecorded"
	}

	if _, digest, found := strings.Cut(value, "@"); found {
		return shortDigest(digest)
	}

	trimmed := strings.TrimPrefix(value, "sha256:")

	if len(trimmed) > 12 {
		return trimmed[:12]
	}

	return trimmed
}
