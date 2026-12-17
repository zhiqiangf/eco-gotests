package mpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	// maxArtifactBytes keeps one artifact readable in a ticket attachment.
	maxArtifactBytes = 512 << 10
	// maxLogLines keeps a pod log to the part a reader can actually use.
	maxLogLines = 100
	// manifestName is the bundle's index.
	manifestName = "manifest.json"
	// bundleSchemaVersion is the shape version of the manifest.
	bundleSchemaVersion = 1
)

// credentialPatterns are the shapes a bundle must never carry. A diagnosis bundle gets attached to a
// ticket, so a credential in it is a leak, not a detail.
var credentialPatterns = []string{
	"client-key-data", "client-certificate-data", "BEGIN PRIVATE KEY", "BEGIN RSA PRIVATE KEY",
	"password", "passwd", "pull-secret",
}

// Entry is one artifact in the bundle.
type Entry struct {
	Path    string `json:"path"`
	Section string `json:"section"`
	Source  string `json:"source"`
	Bytes   int    `json:"bytes"`
	Note    string `json:"note,omitempty"`
}

// Manifest is the bundle index: what was collected, from where, and how big it is.
type Manifest struct {
	SchemaVersion int     `json:"schemaVersion"`
	Created       string  `json:"created"`
	Profile       string  `json:"profile"`
	Revision      string  `json:"revision"`
	Node          string  `json:"node"`
	OCP           string  `json:"ocp"`
	Entries       []Entry `json:"entries"`
}

// Bundle is a diagnosis bundle on disk: a bounded set of reads that a reader can attribute a failure with.
type Bundle struct {
	// Root is the directory the bundle is written to.
	Root string
	// Manifest is the index, written by Finalize.
	Manifest Manifest
}

// NewBundle prepares a bundle directory.
func NewBundle(root, profile, revision, node string) (*Bundle, error) {
	err := os.MkdirAll(root, 0o750)
	if err != nil {
		return nil, fmt.Errorf("cannot create the bundle directory %q: %w", root, err)
	}

	return &Bundle{
		Root: root,
		Manifest: Manifest{
			SchemaVersion: bundleSchemaVersion,
			Created:       time.Now().UTC().Format(time.RFC3339),
			Profile:       profile,
			Revision:      revision,
			Node:          node,
		},
	}, nil
}

// Path returns the absolute path of an artifact inside the bundle.
func (bundle *Bundle) Path(elements ...string) string {
	return filepath.Join(append([]string{bundle.Root}, elements...)...)
}

// Has reports whether an artifact exists and is not empty.
func (bundle *Bundle) Has(section, name string) bool {
	info, err := os.Stat(bundle.Path(section, name))
	if err != nil || info.IsDir() {
		return false
	}

	return info.Size() > 0
}

// Read returns one artifact's contents.
func (bundle *Bundle) Read(section, name string) (string, error) {
	contents, err := os.ReadFile(bundle.Path(section, name))
	if err != nil {
		return "", fmt.Errorf("cannot read %s/%s: %w", section, name, err)
	}

	return string(contents), nil
}

// WriteText writes one artifact, truncated to the per-artifact cap.
//
// Empty output is recorded as an explicit statement rather than a zero-byte file: "the command returned
// nothing" is evidence - a node with no InfiniBand device is a fact about the node - while an empty file
// is indistinguishable from a collection that never ran.
func (bundle *Bundle) WriteText(section, name, source, contents string) error {
	if strings.TrimSpace(contents) == "" {
		return bundle.write(section, name, source,
			[]byte("(no output: the source returned nothing)\n"), "no output")
	}

	truncated, note := truncate(contents)

	return bundle.write(section, name, source, []byte(truncated), note)
}

// WriteJSON writes one artifact as pretty JSON.
func (bundle *Bundle) WriteJSON(section, name, source string, value any) error {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("cannot render %s/%s: %w", section, name, err)
	}

	truncated, note := truncate(string(encoded))

	return bundle.write(section, name, source, []byte(truncated), note)
}

// WriteEmpty records an artifact that the cluster does not have, so a reader can tell "absent" from
// "not collected".
//
// A .json artifact keeps valid JSON even when the resource is absent: a bundle is opened with jq and a
// reader should not have to special-case the files that say "not there".
func (bundle *Bundle) WriteEmpty(section, name, source, reason string) error {
	if strings.HasSuffix(name, ".json") {
		encoded, err := json.MarshalIndent(map[string]string{"absent": reason}, "", "  ")
		if err != nil {
			return bundle.write(section, name, source, []byte(reason+"\n"), "absent")
		}

		return bundle.write(section, name, source, append(encoded, '\n'), "absent")
	}

	return bundle.write(section, name, source, []byte(reason+"\n"), "absent")
}

// write stores one artifact and appends it to the index.
func (bundle *Bundle) write(section, name, source string, contents []byte, note string) error {
	dir := bundle.Path(section)

	err := os.MkdirAll(dir, 0o750)
	if err != nil {
		return fmt.Errorf("cannot create %q: %w", dir, err)
	}

	path := filepath.Join(dir, name)

	err = os.WriteFile(path, contents, 0o600)
	if err != nil {
		return fmt.Errorf("cannot write %q: %w", path, err)
	}

	bundle.Manifest.Entries = append(bundle.Manifest.Entries, Entry{
		Path:    filepath.Join(section, name),
		Section: section,
		Source:  source,
		Bytes:   len(contents),
		Note:    note,
	})

	return nil
}

// Finalize writes the manifest.
func (bundle *Bundle) Finalize(ocpVersion string) error {
	bundle.Manifest.OCP = ocpVersion

	encoded, err := json.MarshalIndent(bundle.Manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("cannot render the manifest: %w", err)
	}

	err = os.WriteFile(bundle.Path(manifestName), append(encoded, '\n'), 0o600)
	if err != nil {
		return fmt.Errorf("cannot write the manifest: %w", err)
	}

	return nil
}

// truncate applies the per-artifact cap and reports whether it did.
func truncate(contents string) (string, string) {
	if len(contents) <= maxArtifactBytes {
		return contents, ""
	}

	return contents[:maxArtifactBytes] + "\n[truncated by the multiplane boundary suite]\n", "truncated"
}

// ScanForCredentials reports any artifact that carries credential-shaped material.
func (bundle *Bundle) ScanForCredentials() ([]string, error) {
	offenders := []string{}

	err := filepath.Walk(bundle.Root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if info.IsDir() || info.Size() == 0 {
			return nil
		}

		contents, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}

		lowered := strings.ToLower(string(contents))

		for _, pattern := range credentialPatterns {
			if strings.Contains(lowered, strings.ToLower(pattern)) {
				relative, _ := filepath.Rel(bundle.Root, path)
				offenders = append(offenders, fmt.Sprintf("%s (%s)", relative, pattern))

				break
			}
		}

		return nil
	})

	return offenders, err
}

// TotalBytes reports the bundle size, so a check can refuse an unreasonable one.
func (bundle *Bundle) TotalBytes() int64 {
	var total int64

	_ = filepath.Walk(bundle.Root, func(_ string, info os.FileInfo, walkErr error) error {
		if walkErr == nil && !info.IsDir() {
			total += info.Size()
		}

		return nil
	})

	return total
}

// collectAPIList writes one namespaced (or cluster-scoped) resource list, tolerating an absent CRD.
func (bundle *Bundle) collectAPIList(
	ctx context.Context, env *Env, section, name string, gvr schema.GroupVersionResource, namespace string,
) error {
	source := fmt.Sprintf("GET %s/%s (namespace %q)", gvr.Group, gvr.Resource, namespace)

	list, err := env.Client.Interface.Resource(gvr).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		// An absent CRD is evidence too: it says this component is not installed here.
		return bundle.WriteEmpty(section, name, source, "not collected: "+err.Error())
	}

	return bundle.WriteJSON(section, name, source, list.Items)
}

// collectPodLogs writes the last lines of every pod in a namespace whose name matches one of the hints.
func (bundle *Bundle) collectPodLogs(ctx context.Context, env *Env, namespace, hint string) error {
	pods, err := env.Client.CoreV1Interface.Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return bundle.WriteEmpty("pods", namespace+"-"+hint+".txt", "GET pods/"+namespace, err.Error())
	}

	collected := 0

	for _, pod := range pods.Items {
		if !strings.Contains(pod.Name, hint) {
			continue
		}

		if collected >= maxLoggedPods {
			break
		}

		tail := int64(maxLogLines)

		logs, logErr := env.Client.CoreV1Interface.Pods(namespace).
			GetLogs(pod.Name, &corev1.PodLogOptions{TailLines: &tail}).DoRaw(ctx)
		if logErr != nil {
			_ = bundle.WriteEmpty("pods", namespace+"-"+pod.Name+".txt", "GET pods/"+pod.Name+"/log", logErr.Error())

			continue
		}

		_ = bundle.WriteText("pods", namespace+"-"+pod.Name+".txt",
			"GET pods/"+pod.Name+"/log (tail "+fmt.Sprint(maxLogLines)+")", string(logs))

		collected++
	}

	if collected == 0 {
		return bundle.WriteEmpty("pods", namespace+"-"+hint+".txt", "GET pods/"+namespace,
			"no pod matching "+hint+" in "+namespace)
	}

	return nil
}

// maxLoggedPods bounds how many pods contribute logs.
const maxLoggedPods = 6

// credentialScanExempt names artifacts that legitimately mention a credential word, such as the trust
// policy whose whole subject is a pull secret.
func credentialScanExempt(path string) bool {
	exempt := []string{"trust-policy", "provenance", "manifest.json"}

	for _, name := range exempt {
		if strings.Contains(path, name) {
			return true
		}
	}

	return false
}

// credentialRegexp is a second, narrower check: an actual key or token value, not a word.
var credentialRegexp = regexp.MustCompile(`(?i)(token|secret)["']?\s*[:=]\s*["']?[A-Za-z0-9+/=_-]{16,}`)

// ScanForCredentialValues reports artifacts that carry a value-shaped credential.
func (bundle *Bundle) ScanForCredentialValues() ([]string, error) {
	offenders := []string{}

	err := filepath.Walk(bundle.Root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info.IsDir() || info.Size() == 0 || credentialScanExempt(path) {
			return walkErr
		}

		contents, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}

		if credentialRegexp.Match(contents) {
			relative, _ := filepath.Rel(bundle.Root, path)
			offenders = append(offenders, relative)
		}

		return nil
	})

	return offenders, err
}
