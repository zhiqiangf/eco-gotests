package mpapi

const (
	// CaseSupportability is TC-RH-042: unsupported input fails loudly.
	CaseSupportability = "TC-RH-042"

	// CaseKeySupportabilityFamily is the baseline key of the supportability case.
	CaseKeySupportabilityFamily = "TC-RH-042"
)

// SupportabilityCatalog is the committed TC-RH-042 row set.
//
// This case is the suite's own honesty check. The silent-ignore class has two mechanisms: a schema that
// accepts and prunes an undeclared field, and a declared field that nothing consumes. The first is
// refused here; the second must carry a public tracker. The last row turns the same rule on the suite:
// an input that is simply absent must be Blocked, never a pass.
func SupportabilityCatalog() []RowSpec {
	return []RowSpec{
		{
			Case: CaseSupportability, ID: "C42.1",
			Field:    "an undeclared field is refused by name, not pruned",
			Producer: "the suite (dry-run patch)", Consumer: "the API server's strict field validation",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseSupportability, ID: "C42.2",
			Field:    "a documented-unsupported field is refused instead of accepted and ignored",
			Producer: "the suite (dry-run patch)", Consumer: "the API server and the CRD schema",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseSupportability, ID: "C42.3",
			Field:    "a value outside a supported field's contract is refused",
			Producer: "the suite (dry-run patch)", Consumer: "the CRD schema's validation",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseSupportability, ID: "C42.4",
			Field:    "every accepted-and-ignored field names a public tracker",
			Producer: "the field matrix baseline", Consumer: "the next reader, who must find an owner",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
		{
			Case: CaseSupportability, ID: "C42.5",
			Field:    "an absent input is Blocked with its name, never a pass",
			Producer: "the suite's own probe path", Consumer: "every verdict this suite publishes",
			ExpectedVerdict: VerdictPass,
			Expected:        map[Layer]Status{LayerConsumer: StatusPass},
		},
	}
}

// SupportabilityRowSpecByID returns the catalog entry for a supportability row id.
func SupportabilityRowSpecByID(id string) (RowSpec, bool) {
	for _, spec := range SupportabilityCatalog() {
		if spec.ID == id {
			return spec, true
		}
	}

	return RowSpec{}, false
}
