package mpapi

import (
	"encoding/json"
	"errors"
	"fmt"
)

// errNoProvenanceRecord means the committed record does not exist yet: the first run
// produces it, and the suite refuses to invent one.
var errNoProvenanceRecord = errors.New("no committed provenance record yet")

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
