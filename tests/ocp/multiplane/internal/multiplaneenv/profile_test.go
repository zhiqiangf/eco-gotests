package multiplaneenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validProfile = `---
schemaVersion: 1
profile: example-two-plane
topologyContractRevision: example-rev-1
capabilities:
  fabric: spectrum-x
  gpu: true
  ovsDoca: true
  dopx: false
  xplane: true
  nvipam: true
  ipv6Underlay: false
  physicalPlanes: 2
nodes:
  - name: worker-a
    role: worker
  - name: worker-b
    role: worker
planes:
  - name: plane0
    vlan: 100
    subnet: 192.0.2.0/24
    mtu: 9000
    nad: example-plane0
    nadNamespace: example-ns
    resourceName: openshift.io/example_plane0
    ipam:
      mode: nvipam-static
      poolRef: example-pool
    expectedLinkRateGbps: 400
    trafficClass: 104
  - name: plane1
    vlan: 101
    subnet: 198.51.100.0/24
    mtu: 9000
    nad: example-plane1
    nadNamespace: example-ns
    resourceName: example_plane1
    ipam:
      mode: whereabouts
    expectedLinkRateGbps: 400
    trafficClass: 104
`

func writeProfile(t *testing.T, contents string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "profile.yaml")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("failed to write profile: %v", err)
	}

	return path
}

func TestLoadValidProfile(t *testing.T) {
	profile, err := Load(writeProfile(t, validProfile))
	if err != nil {
		t.Fatalf("expected a valid profile, got error: %v", err)
	}

	if got, want := len(profile.Planes), 2; got != want {
		t.Fatalf("planes = %d, want %d", got, want)
	}

	if got, want := strings.Join(profile.PlaneNames(), ","), "plane0,plane1"; got != want {
		t.Fatalf("plane names = %q, want %q", got, want)
	}
}

func TestLoadRejectsInvalidProfiles(t *testing.T) {
	testCases := []struct {
		name    string
		mutate  func(string) string
		wantErr string
	}{
		{
			name:    "missing revision",
			mutate:  func(s string) string { return strings.Replace(s, "topologyContractRevision: example-rev-1", "", 1) },
			wantErr: "topologyContractRevision is empty",
		},
		{
			name:    "single node",
			mutate:  func(s string) string { return strings.Replace(s, "  - name: worker-b\n    role: worker\n", "", 1) },
			wantErr: "need at least 2 worker nodes",
		},
		{
			name: "duplicate plane",
			mutate: func(s string) string {
				return strings.Replace(s, "  - name: plane1", "  - name: plane0", 1)
			},
			wantErr: `duplicate plane "plane0"`,
		},
		{
			name:    "unsupported schema",
			mutate:  func(s string) string { return strings.Replace(s, "schemaVersion: 1", "schemaVersion: 2", 1) },
			wantErr: "unsupported schemaVersion",
		},
		{
			name: "unknown ipam mode",
			mutate: func(s string) string {
				return strings.Replace(s, "mode: whereabouts", "mode: guesswork", 1)
			},
			wantErr: `unsupported ipam mode "guesswork"`,
		},
		{
			name: "unknown field is rejected",
			mutate: func(s string) string {
				return strings.Replace(s, "profile: example-two-plane", "profile: example-two-plane\nplaneCount: 2", 1)
			},
			wantErr: "field planeCount not found",
		},
		{
			name: "plane without nad",
			mutate: func(s string) string {
				return strings.Replace(s, "    nad: example-plane1\n", "", 1)
			},
			wantErr: "nad and nadNamespace are required",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := Load(writeProfile(t, testCase.mutate(validProfile)))
			if err == nil {
				t.Fatalf("expected an error containing %q, got none", testCase.wantErr)
			}

			if !strings.Contains(err.Error(), testCase.wantErr) {
				t.Fatalf("error = %q, want it to contain %q", err.Error(), testCase.wantErr)
			}
		})
	}
}

func TestLoadRequiresPath(t *testing.T) {
	if _, err := Load(""); err == nil {
		t.Fatal("expected an error for an empty profile path")
	}
}

func TestSupportsGatesOnCapabilities(t *testing.T) {
	profile, err := Load(writeProfile(t, validProfile))
	if err != nil {
		t.Fatalf("failed to load profile: %v", err)
	}

	supported, reason := profile.Supports(RequirePhysicalPlanes, RequireSpectrumX, RequireGPU, RequireXPlane)
	if !supported {
		t.Fatalf("expected requirements to be met, blocked by: %s", reason)
	}

	profile.Capabilities.GPU = false

	supported, reason = profile.Supports(RequireGPU)
	if supported {
		t.Fatal("expected the gpu requirement to fail when capabilities.gpu is false")
	}

	if !strings.Contains(reason, "gpu") {
		t.Fatalf("reason = %q, want it to name the missing capability", reason)
	}

	if supported, _ = profile.Supports("carrierPigeon"); supported {
		t.Fatal("expected an unknown requirement to fail")
	}
}
