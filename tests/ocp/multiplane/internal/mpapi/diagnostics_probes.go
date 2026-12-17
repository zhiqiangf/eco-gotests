package mpapi

import (
	"context"
	"fmt"
	"strings"
)

const (
	// minBundleEntries is the floor a bundle must clear to be called a diagnosis bundle.
	minBundleEntries = 20
	// maxBundleBytes refuses a bundle too large to attach anywhere.
	maxBundleBytes = 256 << 20
)

// bundleIndexProbe asserts the bundle is self-describing: an index that names the deployment, and every
// entry it lists actually on disk and non-empty.
func bundleIndexProbe() ProbeFunc {
	return func(_ context.Context, env *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}

		if env.Bundle == nil {
			result.Status = StatusBlocked
			result.Detail = "no diagnosis bundle was collected in this run"

			return result
		}

		manifest := env.Bundle.Manifest
		result.HostArtifact = fmt.Sprintf("%s: %d entries, %d bytes, profile=%s revision=%s node=%s ocp=%s",
			manifestName, len(manifest.Entries), env.Bundle.TotalBytes(), manifest.Profile, manifest.Revision,
			manifest.Node, manifest.OCP)

		if manifest.Profile == "" || manifest.OCP == "" {
			result.Status = StatusFail
			result.Detail = "the manifest does not name the deployment it was collected from"

			return result
		}

		if len(manifest.Entries) < minBundleEntries {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("the bundle carries %d artifacts, fewer than the %d a diagnosis needs",
				len(manifest.Entries), minBundleEntries)

			return result
		}

		empty := []string{}

		for _, entry := range manifest.Entries {
			if !env.Bundle.Has(strings.SplitN(entry.Path, "/", 2)[0], strings.TrimPrefix(
				entry.Path, strings.SplitN(entry.Path, "/", 2)[0]+"/")) {
				empty = append(empty, entry.Path)
			}
		}

		if len(empty) > 0 {
			result.Status = StatusFail
			result.Detail = "the manifest lists artifacts that are missing or empty: " + strings.Join(empty, ", ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("bundle index is self-describing: %d artifacts for %s",
			len(manifest.Entries), manifest.Profile)

		return result
	}
}

// evidenceProbe asserts that every artifact a section needs is present and non-empty.
func evidenceProbe(requirements []evidenceRequirement, label string) ProbeFunc {
	return func(_ context.Context, env *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}

		if env.Bundle == nil {
			result.Status = StatusBlocked
			result.Detail = "no diagnosis bundle was collected in this run"

			return result
		}

		missing := firstMissing(env.Bundle, requirements)

		result.HostArtifact = fmt.Sprintf("%s artifacts: %s", label, describeRequirements(requirements))

		if len(missing) > 0 {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("a reader could not answer %s questions from this bundle: %s",
				label, strings.Join(missing, "; "))

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("all %d %s artifacts are present and non-empty", len(requirements), label)

		return result
	}
}

// attributionProbe runs the drills: each failure question must be answerable from the bundle alone.
func attributionProbe() ProbeFunc {
	return func(_ context.Context, env *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}

		if env.Bundle == nil {
			result.Status = StatusBlocked
			result.Detail = "no diagnosis bundle was collected in this run"

			return result
		}

		drills := AttributionDrills()
		unanswerable := []string{}
		answered := []string{}

		for _, drill := range drills {
			missing := firstMissing(env.Bundle, drill.Requirements)
			if len(missing) > 0 {
				unanswerable = append(unanswerable, fmt.Sprintf("%q needs %s",
					drill.Question, strings.Join(missing, ", ")))

				continue
			}

			answered = append(answered, drill.Question)
		}

		result.HostArtifact = fmt.Sprintf("%d of %d failure questions answerable: %s",
			len(answered), len(drills), strings.Join(answered, " | "))

		if len(unanswerable) > 0 {
			result.Status = StatusFail
			result.Detail = "the bundle cannot answer a failure question without a second collection: " +
				strings.Join(unanswerable, "; ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("all %d failure questions are answerable from the bundle alone", len(drills))

		return result
	}
}

// bundleSafetyProbe asserts the bundle is safe to attach: no credential material, no secret objects, and
// a size a ticket can carry.
func bundleSafetyProbe() ProbeFunc {
	return func(_ context.Context, env *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}

		if env.Bundle == nil {
			result.Status = StatusBlocked
			result.Detail = "no diagnosis bundle was collected in this run"

			return result
		}

		words, err := env.Bundle.ScanForCredentials()
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		values, err := env.Bundle.ScanForCredentialValues()
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		secrets := []string{}

		for _, entry := range env.Bundle.Manifest.Entries {
			if strings.Contains(strings.ToLower(entry.Source), "secret") {
				secrets = append(secrets, entry.Path)
			}
		}

		total := env.Bundle.TotalBytes()
		result.HostArtifact = fmt.Sprintf("bundle bytes=%d credential-words=%d credential-values=%d secret-sources=%d",
			total, len(words), len(values), len(secrets))

		findings := []string{}

		if len(words) > 0 {
			findings = append(findings, "credential-shaped text in: "+strings.Join(words, ", "))
		}

		if len(values) > 0 {
			findings = append(findings, "value-shaped credential in: "+strings.Join(values, ", "))
		}

		if len(secrets) > 0 {
			findings = append(findings, "a Secret was collected: "+strings.Join(secrets, ", "))
		}

		if total > maxBundleBytes {
			findings = append(findings, fmt.Sprintf("bundle is %d bytes, above the %d byte limit", total, maxBundleBytes))
		}

		if len(findings) > 0 {
			result.Status = StatusFail
			result.Detail = "the bundle is not safe to attach: " + strings.Join(findings, "; ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("bundle is attachable: %d bytes, no credential material, no Secret collected", total)

		return result
	}
}
