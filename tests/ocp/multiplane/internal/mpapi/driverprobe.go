package mpapi

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// modinfoVersion pulls the version line out of modinfo output.
var modinfoVersion = regexp.MustCompile(`(?m)^version:\s*(\S+)`)

// driverConsumer is the consumer-layer probe for the driver actually in force. It is a two-step read
// on purpose: a node with no InfiniBand device is Blocked, not failed, because "no device" describes
// the environment and "wrong driver" describes a defect.
func driverConsumer() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		devices, err := env.Host.Read(ctx, "ls /sys/class/infiniband")
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		device := firstField(devices)
		if device == "" {
			result.Status = StatusBlocked
			result.Detail = fmt.Sprintf("node %q exposes no InfiniBand device", env.Host.Node())

			return result
		}

		moduleInfo, err := env.Host.Read(ctx, "modinfo mlx5_core")
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		firmware, fwErr := env.Host.Read(ctx, "cat /sys/class/infiniband/"+device+"/fw_ver")
		if fwErr != nil {
			result.Status = StatusBlocked
			result.Detail = fwErr.Error()

			return result
		}

		version := "unreported"
		if match := modinfoVersion.FindStringSubmatch(moduleInfo); len(match) == 2 {
			version = match[1]
		}

		result.HostArtifact = fmt.Sprintf("mlx5_core version=%s; %s fw_ver=%s",
			version, device, strings.TrimSpace(firmware))

		if version == "unreported" {
			result.Status = StatusFail
			result.Detail = "modinfo reports no mlx5_core version: the driver in force cannot be attributed"

			return result
		}

		result.Status = StatusPass
		result.Detail = "mlx5_core reports a version on the node and the device reports firmware"

		return result
	}
}

// firstField returns the first whitespace-separated token, or an empty string.
func firstField(output string) string {
	fields := strings.Fields(output)
	if len(fields) == 0 {
		return ""
	}

	return fields[0]
}
