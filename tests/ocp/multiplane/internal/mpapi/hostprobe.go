package mpapi

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// Expectation is what a host artifact must show for the consumer layer to pass.
type Expectation struct {
	label string
	match func(observed string) bool
}

// String returns the expectation in the form used by the evidence record.
func (expectation Expectation) String() string {
	return expectation.label
}

// Equals expects the artifact to carry exactly this value.
func Equals(value string) Expectation {
	return Expectation{
		label: "==" + value,
		match: func(observed string) bool { return observed == value },
	}
}

// NonEmpty expects the artifact to carry any value at all.
func NonEmpty() Expectation {
	return Expectation{
		label: "non-empty",
		match: func(observed string) bool { return strings.TrimSpace(observed) != "" },
	}
}

// Contains expects the artifact to carry this substring.
func Contains(substring string) Expectation {
	return Expectation{
		label: "contains " + substring,
		match: func(observed string) bool { return strings.Contains(observed, substring) },
	}
}

// MatchesRegexp expects the artifact to match this expression.
func MatchesRegexp(expression string) Expectation {
	compiled := regexp.MustCompile(expression)

	return Expectation{
		label: "matches " + expression,
		match: func(observed string) bool { return compiled.MatchString(observed) },
	}
}

// Fact is one named host artifact, the read-only command that reads it and what it must show.
type Fact struct {
	// Artifact names the host artifact, e.g. "Open_vSwitch.other_config:hw-offload".
	Artifact string
	// Command is the read-only command that reads it.
	Command string
	// AllowMissing treats a failing read as an empty value, for artifacts that may be absent.
	AllowMissing bool
	// Informational records the artifact without letting it decide the verdict. Use it for a
	// value the plan says to record but that is not the assertion, so a recorded number cannot
	// turn into an accidental pass or fail.
	Informational bool
	// Expect is what the artifact must show once the field is consumed.
	Expect Expectation
}

// ConsumerProbe is the L4 probe definition for one row.
type ConsumerProbe struct {
	// Facts are the host artifacts this row must leave behind.
	Facts []Fact
	// Silent marks a row whose mismatch is the "accepted and nothing happened" class.
	Silent bool
}

// consumer builds the L4 probe. Every read goes through the read-only host reader, and a rejected
// command is a probe error rather than a verdict, so a probe can never damage the node it checks.
func consumer(probe ConsumerProbe) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}

		observed := make([]string, 0, len(probe.Facts))
		mismatches, decisive := 0, 0

		before := len(env.Host.Commands())

		for _, fact := range probe.Facts {
			value, err := env.Host.Read(ctx, fact.Command)
			if err != nil && !fact.AllowMissing {
				result.Status = StatusBlocked
				result.Detail = fmt.Sprintf("%s: %v", fact.Artifact, err)
				result.Commands = env.Host.Commands()[before:]

				return result
			}

			value = strings.TrimSpace(value)

			if fact.Informational {
				observed = append(observed, fmt.Sprintf("%s=%q(recorded)", fact.Artifact, value))

				continue
			}

			observed = append(observed, fmt.Sprintf("%s=%q(want %s)", fact.Artifact, value, fact.Expect))

			decisive++

			if !fact.Expect.match(value) {
				mismatches++
			}
		}

		result.Commands = env.Host.Commands()[before:]
		result.HostArtifact = strings.Join(observed, "; ")

		if decisive == 0 {
			result.Status = StatusBlocked
			result.Detail = "no decisive host artifact in this probe"

			return result
		}

		result.Status, result.Detail = consumerStatus(probe, mismatches, decisive)

		return result
	}
}

func consumerStatus(probe ConsumerProbe, mismatches, total int) (Status, string) {
	if mismatches == 0 {
		return StatusPass, fmt.Sprintf("%d/%d host artifacts match", total, total)
	}

	detail := fmt.Sprintf("%d/%d host artifacts match", total-mismatches, total)

	if probe.Silent {
		return StatusFailSilent, detail + ": field accepted, no host effect"
	}

	return StatusFail, detail
}
