package mpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// clusterVersionGVR is the OpenShift cluster version resource.
var clusterVersionGVR = schema.GroupVersionResource{
	Group: "config.openshift.io", Version: "v1", Resource: "clusterversions",
}

// ClusterInfo records the build a verdict belongs to. Without it a verdict is unattributable.
type ClusterInfo struct {
	OCP      string `json:"ocp"`
	Profile  string `json:"profile"`
	Revision string `json:"topologyContractRevision"`
	Node     string `json:"node"`
}

// Evidence is the per-run artifact: one array of rows, small enough to diff between runs.
type Evidence struct {
	Case     string      `json:"case"`
	RunID    string      `json:"runId"`
	Recorded string      `json:"recorded"`
	Cluster  ClusterInfo `json:"cluster"`
	// Baseline names which expectations the verdicts were diffed against: embedded, profile or
	// override, plus the file. A verdict against a profile-scoped baseline is a different
	// statement than one against the build default.
	Baseline BaselineSource `json:"baseline"`
	Rows     []RowResult    `json:"rows"`
}

// NewEvidence builds the evidence record for a run.
func NewEvidence(caseID string, env *Env, rows []RowResult) Evidence {
	info := ClusterInfo{Node: env.Host.Node()}

	if env.Profile != nil {
		info.Profile = env.Profile.Profile
		info.Revision = env.Profile.Revision
	}

	info.OCP = clusterVersion(context.Background(), env)

	return Evidence{
		Case:     caseID,
		RunID:    time.Now().UTC().Format("2006-01-02T15-04Z") + "-" + firstNonEmpty(info.Profile, "cluster"),
		Recorded: time.Now().UTC().Format(time.RFC3339),
		Cluster:  info,
		Rows:     rows,
	}
}

// WithBaseline records which baseline the run was diffed against.
func (evidence Evidence) WithBaseline(source *BaselineSource) Evidence {
	if source != nil {
		evidence.Baseline = *source
	}

	return evidence
}

// Write writes the evidence array to path, creating the directory if needed.
func (evidence Evidence) Write(path string) error {
	if path == "" {
		return nil
	}

	err := os.MkdirAll(filepath.Dir(path), 0o750)
	if err != nil {
		return fmt.Errorf("cannot create evidence directory for %q: %w", path, err)
	}

	contents, err := json.MarshalIndent(evidence, "", "  ")
	if err != nil {
		return fmt.Errorf("cannot marshal evidence: %w", err)
	}

	err = os.WriteFile(path, append(contents, '\n'), 0o600)
	if err != nil {
		return fmt.Errorf("cannot write evidence %q: %w", path, err)
	}

	return nil
}

// clusterVersion reads the cluster version, returning a marker instead of failing the run: a
// missing version must not hide every row verdict.
func clusterVersion(ctx context.Context, env *Env) string {
	if env == nil || env.Client == nil {
		return "unknown"
	}

	object, err := env.Client.Interface.Resource(clusterVersionGVR).Get(ctx, "version", metav1.GetOptions{})
	if err != nil {
		return "unknown"
	}

	version, _, err := unstructured.NestedString(object.Object, "status", "desired", "version")
	if err != nil {
		return "unknown"
	}

	return version
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}

	return ""
}
