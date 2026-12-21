package mpapi

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// baselineFS embeds the committed baselines, so the comparison works in any CI run and a baseline
// change is visible in review as a file diff.
//
//go:embed baselines
var baselineFS embed.FS

// baselineFiles maps a case key to its committed baseline file.
var baselineFiles = map[string]string{
	// CaseKeyFieldMatrix is the TC-RH-010 field matrix.
	CaseKeyFieldMatrix: "baselines/tc-rh-010.json",
	// CaseKeyCNI is TC-RH-020, TC-RH-021 and TC-RH-022 in one array.
	CaseKeyCNI: "baselines/tc-rh-020-021-022.json",
	// CaseKeySecurityFamily is TC-RH-030, TC-RH-031 and TC-RH-032 in one array.
	CaseKeySecurityFamily: "baselines/tc-rh-030-031-032.json",
	// CaseKeyPlatformFamily is TC-RH-001, TC-RH-002 and TC-RH-003 in one array.
	CaseKeyPlatformFamily: "baselines/tc-rh-001-002-003.json",
	// CaseKeyProvenanceFamily is TC-RH-041.
	CaseKeyProvenanceFamily: "baselines/tc-rh-041.json",
	// CaseKeySupportabilityFamily is TC-RH-042.
	CaseKeySupportabilityFamily: "baselines/tc-rh-042.json",
	// CaseKeyDiagnosticsFamily is TC-RH-040.
	CaseKeyDiagnosticsFamily: "baselines/tc-rh-040.json",
}

// BaselineRow is the committed expectation for one row.
type BaselineRow struct {
	Case    string           `json:"case,omitempty"`
	ID      string           `json:"id"`
	Field   string           `json:"field"`
	Verdict Verdict          `json:"verdict"`
	Layers  map[Layer]Status `json:"layers,omitempty"`
	Tracker string           `json:"tracker,omitempty"`
}

// Baseline is the committed row set a run is measured against.
type Baseline struct {
	Case     string        `json:"case"`
	Recorded string        `json:"recorded"`
	OCP      string        `json:"ocp"`
	SriovCSV string        `json:"sriovCsv"`
	NNOCSV   string        `json:"nnoCsv"`
	Rows     []BaselineRow `json:"rows"`
}

// Finding is one way a run disagrees with the baseline or with the suite's own rules.
type Finding struct {
	// ID is the row the finding belongs to.
	ID string
	// Kind is "regression", "missing-row", "unknown-row" or "untracked-silent".
	Kind string
	// Message is what a reader needs to act on it.
	Message string
}

// LoadBaseline reads path, or the embedded field-matrix baseline when path is empty.
func LoadBaseline(path string) (*Baseline, error) {
	if path == "" {
		return LoadBaselineForCase(CaseKeyFieldMatrix)
	}

	fileData, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read baseline %q: %w", path, err)
	}

	return parseBaseline(fileData)
}

// BaselineOrigin names where a run's baseline came from, so a verdict is attributable to the
// expectations it was diffed against.
type BaselineOrigin string

const (
	// BaselineOriginEmbedded is the committed, build-embedded baseline.
	BaselineOriginEmbedded BaselineOrigin = "embedded"
	// BaselineOriginProfile is a baseline directory resolved next to the profile.
	BaselineOriginProfile BaselineOrigin = "profile"
	// BaselineOriginOverride is an explicit ECO_OCP_MULTIPLANE_BASELINE path.
	BaselineOriginOverride BaselineOrigin = "override"
)

// BaselineSource is a resolved baseline plus where it came from.
type BaselineSource struct {
	Baseline *Baseline
	Origin   BaselineOrigin
	Path     string
}

// profileBaselineNames maps each case key to the file name its profile-scoped baseline carries.
// The names mirror the embedded ones so a profile directory is a drop-in replacement.
var profileBaselineNames = map[string]string{
	CaseKeyFieldMatrix:          "tc-rh-010.json",
	CaseKeyCNI:                  "tc-rh-020-021-022.json",
	CaseKeySecurityFamily:       "tc-rh-030-031-032.json",
	CaseKeyPlatformFamily:       "tc-rh-001-002-003.json",
	CaseKeyProvenanceFamily:     "tc-rh-041.json",
	CaseKeySupportabilityFamily: "tc-rh-042.json",
	CaseKeyDiagnosticsFamily:    "tc-rh-040.json",
}

// LoadBaselineWithOrigin resolves a case baseline in priority order: an explicit override path,
// a baselines/ directory next to the profile, then the embedded default. The origin is returned
// so evidence can name which expectations a verdict was diffed against - a run against a
// profile-scoped baseline is a different statement than one against the embedded default.
func LoadBaselineWithOrigin(caseKey, overridePath, profilePath string) (*BaselineSource, error) {
	if overridePath != "" {
		fileData, err := os.ReadFile(overridePath)
		if err != nil {
			return nil, fmt.Errorf("cannot read baseline override %q: %w", overridePath, err)
		}

		baseline, err := parseBaseline(fileData)
		if err != nil {
			return nil, err
		}

		return &BaselineSource{Baseline: baseline, Origin: BaselineOriginOverride, Path: overridePath}, nil
	}

	if profilePath != "" {
		name, known := profileBaselineNames[caseKey]
		if !known {
			return nil, fmt.Errorf("no known baseline file for case %q", caseKey)
		}

		candidate := filepath.Join(filepath.Dir(profilePath), "baselines", name)

		fileData, err := os.ReadFile(candidate)
		if err == nil {
			baseline, parseErr := parseBaseline(fileData)
			if parseErr != nil {
				return nil, parseErr
			}

			return &BaselineSource{Baseline: baseline, Origin: BaselineOriginProfile, Path: candidate}, nil
		}

		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("cannot read profile baseline %q: %w", candidate, err)
		}

		// Absent is not an error: fall through to the embedded default.
	}

	return LoadBaselineForCaseWithOrigin(caseKey)
}

// LoadBaselineForCaseWithOrigin returns the embedded baseline with its origin recorded.
func LoadBaselineForCaseWithOrigin(caseKey string) (*BaselineSource, error) {
	file, known := baselineFiles[caseKey]
	if !known {
		return nil, fmt.Errorf("no committed baseline for case %q", caseKey)
	}

	data, err := baselineFS.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("cannot read embedded baseline %q: %w", file, err)
	}

	baseline, err := parseBaseline(data)
	if err != nil {
		return nil, err
	}

	return &BaselineSource{Baseline: baseline, Origin: BaselineOriginEmbedded, Path: file}, nil
}

// LoadBaselineForCase returns the committed baseline for a case key: CaseKeyFieldMatrix or CaseKeyCNI.
func LoadBaselineForCase(caseKey string) (*Baseline, error) {
	file, known := baselineFiles[caseKey]
	if !known {
		return nil, fmt.Errorf("no committed baseline for case %q", caseKey)
	}

	data, err := baselineFS.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("cannot read embedded baseline %q: %w", file, err)
	}

	return parseBaseline(data)
}

// parseBaseline decodes one baseline document.
func parseBaseline(data []byte) (*Baseline, error) {
	var baseline Baseline

	err := json.Unmarshal(data, &baseline)
	if err != nil {
		return nil, fmt.Errorf("cannot parse baseline: %w", err)
	}

	return &baseline, nil
}

// RowsByID indexes the baseline rows.
func (baseline *Baseline) RowsByID() map[string]BaselineRow {
	indexed := make(map[string]BaselineRow, len(baseline.Rows))

	for _, row := range baseline.Rows {
		indexed[row.ID] = row
	}

	return indexed
}

// Compare reports every regression, missing row, unknown row and untracked silent failure.
//
// A row that improves on the baseline is not a finding: it means the baseline is stale and should be
// refreshed, which the caller reports as a notice rather than a failure.
func (baseline *Baseline) Compare(results []RowResult) []Finding {
	expected := baseline.RowsByID()
	seen := make(map[string]bool, len(results))
	findings := make([]Finding, 0)

	for _, result := range results {
		seen[result.ID] = true

		row, found := expected[result.ID]
		if !found {
			findings = append(findings, Finding{
				ID: result.ID, Kind: "unknown-row",
				Message: fmt.Sprintf("row %s is not in the committed baseline; record it before relying on it", result.ID),
			})

			continue
		}

		findings = append(findings, compareRow(row, result)...)
	}

	for id := range expected {
		if !seen[id] {
			findings = append(findings, Finding{
				ID: id, Kind: "missing-row",
				Message: fmt.Sprintf("baseline row %s produced no result: the matrix lost a row", id),
			})
		}
	}

	return findings
}

// compareRow reports what changed for one row, worst first.
func compareRow(row BaselineRow, result RowResult) []Finding {
	findings := make([]Finding, 0)

	if result.Verdict == VerdictFailSilent && result.FailSilentIssue == "" {
		findings = append(findings, Finding{
			ID: result.ID, Kind: "untracked-silent",
			Message: fmt.Sprintf("row %s reports a silent no-op with no public tracker: file an issue naming the field, "+
				"branch, CSV and missing consumer before reporting it", result.ID),
		})
	}

	if row.Verdict == VerdictPass && result.Verdict != VerdictPass {
		findings = append(findings, Finding{
			ID: result.ID, Kind: "regression",
			Message: fmt.Sprintf("row %s was %s, now %s", result.ID, row.Verdict, result.Verdict),
		})

		return findings
	}

	actual := layersByLayer(result.Layers)

	for layer, expectedStatus := range row.Layers {
		if expectedStatus != StatusPass {
			continue
		}

		if observed := actual[layer]; observed != nil && observed.Status != StatusPass {
			findings = append(findings, Finding{
				ID: result.ID, Kind: "regression",
				Message: fmt.Sprintf("row %s layer %s was pass, now %s: %s",
					result.ID, layer, observed.Status, observed.Detail),
			})
		}
	}

	return findings
}

// layersByLayer indexes the layer results of one row.
func layersByLayer(results []LayerResult) map[Layer]*LayerResult {
	indexed := make(map[Layer]*LayerResult, len(results))

	for index := range results {
		indexed[results[index].Layer] = &results[index]
	}

	return indexed
}
