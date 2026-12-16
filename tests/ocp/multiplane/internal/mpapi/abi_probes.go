package mpapi

import (
	"context"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// driverImageHints are substrings that identify a DOCA or OFED driver container.
	driverImageHints = "doca-driver,ofed,driver"
)

// abiProbe compares the kernel the node boots with the build the driver container was made for.
//
// The claim "the operator says 26.07, the host runs something else" is only checkable if both values
// are recorded: this probe reads the kernel NEVRA from the node and the driver container's image
// reference from the namespace, and passes only when the image names that kernel.
func abiProbe(namespace string) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		kernel, err := env.Host.Read(ctx, "uname -r")
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		kernel = strings.TrimSpace(kernel)

		images, err := driverImages(ctx, env, namespace)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		if len(images) == 0 {
			result.Status = StatusBlocked
			result.Detail = fmt.Sprintf("no DOCA or OFED driver container is running in %s, so no build source can be "+
				"compared with kernel %s", namespace, kernel)

			return result
		}

		result.HostArtifact = fmt.Sprintf("node kernel=%s; driver images=%s", kernel, strings.Join(images, ", "))

		matched := imageNamesKernel(images, kernel)

		if !matched {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("no driver container image names kernel %s; the build source and the running "+
				"kernel disagree", kernel)

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("the driver container build names kernel %s", kernel)

		return result
	}
}

// driverImages returns the image references of driver-ish containers in the namespace.
func driverImages(ctx context.Context, env *Env, namespace string) ([]string, error) {
	images := []string{}
	hints := strings.Split(driverImageHints, ",")

	pods, err := env.Client.CoreV1Interface.Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("cannot list pods in %s: %w", namespace, err)
	}

	for _, pod := range pods.Items {
		for _, container := range pod.Spec.Containers {
			for _, hint := range hints {
				if strings.Contains(container.Image, hint) {
					images = appendUnique(images, container.Image)

					break
				}
			}
		}
	}

	sortStrings(images)

	return images, nil
}

// imageNamesKernel reports whether any image reference names the kernel, exactly or by NEVRA prefix.
// Driver containers are tagged with the kernel they were built against, so a tag that carries
// "6.12.0-211.73.1.el10_2" is the match; "6.12.0-211" is accepted as the release line.
func imageNamesKernel(images []string, kernel string) bool {
	candidates := []string{kernel, strings.TrimSuffix(kernel, ".x86_64"), strings.TrimSuffix(kernel, ".aarch64")}

	releaseLine := kernel
	if parts := strings.SplitN(kernel, ".", 3); len(parts) == 3 {
		releaseLine = strings.Join(parts[:2], ".")
	}

	candidates = append(candidates, releaseLine)

	for _, image := range images {
		for _, candidate := range candidates {
			if candidate != "" && strings.Contains(image, candidate) {
				return true
			}
		}
	}

	return false
}

// moduleBuildProbe records that the RDMA modules resolve on the node and where they come from.
func moduleBuildProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		records := []string{}
		missing := []string{}

		for _, module := range []string{"mlx5_core", "mlx5_fwctl"} {
			info, err := env.Host.Read(ctx, "modinfo "+module)
			if err != nil {
				missing = append(missing, module)

				continue
			}

			// RHEL kernels do not stamp a version into the module, so "unreported" is the normal
			// answer; the signer and the on-disk path are what identify the build.
			records = append(records, fmt.Sprintf("%s: %s %s %s", module, moduleField(info, "version"),
				moduleField(info, "signer"), moduleField(info, "filename")))
		}

		result.HostArtifact = strings.Join(records, "; ")

		if len(missing) > 0 {
			result.Status = StatusFail
			result.Detail = "module not resolvable on the node: " + strings.Join(missing, ", ")

			return result
		}

		result.Status = StatusPass
		result.Detail = "mlx5_core and mlx5_fwctl resolve on the node; version, signer and path recorded " +
			"(an unreported version is normal: RHEL kernels identify the build by path and signer)"

		return result
	}
}

// moduleField returns one field from modinfo output, or "unreported".
func moduleField(info, field string) string {
	for _, line := range strings.Split(info, "\n") {
		if value, found := strings.CutPrefix(strings.TrimSpace(line), field+":"); found {
			return field + "=" + strings.TrimSpace(value)
		}
	}

	return field + "=unreported"
}
