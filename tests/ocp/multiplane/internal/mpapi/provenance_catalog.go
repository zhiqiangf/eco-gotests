package mpapi

const (
	// CaseProvenance is TC-RH-041: the version and provenance record.
	CaseProvenance = "TC-RH-041"

	// CaseKeyProvenanceFamily is the baseline key of the provenance case.
	CaseKeyProvenanceFamily = "TC-RH-041"
)

// ProvenanceCatalog is the committed TC-RH-041 row set.
//
// The record exists so that no other verdict in the suite is unattributable: every run names the
// platform build, the operator set, the schemas that decide which fields exist, the node build and the
// images by digest. Drift against the committed record is a failure, because a verdict measured across
// a version move describes neither version.
func ProvenanceCatalog() []RowSpec {
	return []RowSpec{
		{
			Case: CaseProvenance, ID: "C41.1",
			Field:    "platform build: OCP version, payload image, primary network type",
			Producer: "cluster version operator", Consumer: "the record every other verdict is attributed to",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseProvenance, ID: "C41.2",
			Field:    "operator set: SR-IOV CSV, NVIDIA chart and app version, DTK flag",
			Producer: "OLM and the NVIDIA Helm release", Consumer: "the record every other verdict is attributed to",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseProvenance, ID: "C41.3",
			Field:    "component images recorded by digest",
			Producer: "the running operator stack", Consumer: "the record every other verdict is attributed to",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseProvenance, ID: "C41.4",
			Field:    "CRD schema fingerprints match the committed record",
			Producer: "the operators' CRDs", Consumer: "the field matrix, which cannot probe a field that does not exist",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseProvenance, ID: "C41.5",
			Field:    "node build: kernel NEVRA, OS image, module provenance, NIC firmware",
			Producer: "RHCOS and the driver build", Consumer: "every host-effect verdict in the suite",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseProvenance, ID: "C41.6",
			Field:    "no contract drift since the record was committed",
			Producer: "the deployment", Consumer: "every verdict of this run",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
	}
}

// ProvenanceRowSpecByID returns the catalog entry for a provenance row id.
func ProvenanceRowSpecByID(id string) (RowSpec, bool) {
	for _, spec := range ProvenanceCatalog() {
		if spec.ID == id {
			return spec, true
		}
	}

	return RowSpec{}, false
}
