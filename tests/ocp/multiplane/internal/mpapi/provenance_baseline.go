package mpapi

import (
	"encoding/json"
	"fmt"
)

// parseProvenance decodes one provenance document.
func parseProvenance(data []byte) (Provenance, error) {
	var record Provenance

	err := json.Unmarshal(data, &record)
	if err != nil {
		return Provenance{}, fmt.Errorf("cannot parse a provenance record: %w", err)
	}

	return record, nil
}

// ProvenanceJSON renders a record for the committed baseline or the per-run artifact.
func ProvenanceJSON(record Provenance) ([]byte, error) {
	return json.MarshalIndent(record, "", "  ")
}
