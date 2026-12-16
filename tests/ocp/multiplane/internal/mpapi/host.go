package mpapi

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/clients"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/pod"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/klog/v2"
)

// hostAccess describes one way of reaching a node's host filesystem from an existing daemon pod.
type hostAccess struct {
	name      string
	namespace string
	selector  string
	wrapper   string
}

// hostAccessChain is tried in order. Both entries are long-running operator daemons, so no probe
// creates a pod: creating a debug pod would be a cluster write and boundary cases must not write.
var hostAccessChain = []hostAccess{
	{
		name:      "sriov-network-config-daemon",
		namespace: "openshift-sriov-network-operator",
		selector:  "app=sriov-network-config-daemon",
		wrapper:   "chroot /host %s",
	},
	{
		name:      "machine-config-daemon",
		namespace: "openshift-machine-config-operator",
		selector:  "k8s-app=machine-config-daemon",
		// The machine config daemon mounts the host root at /rootfs and runs with hostPID, so
		// chrooting to /proc/1/root gives the host's own binaries. Entering only the mount
		// namespace would run the container's binaries against the host's filesystem, which is
		// how a probe ends up reporting "ovs-vsctl: not found" for a healthy node.
		wrapper: "chroot /proc/1/root %s",
	},
}

// readOnlyBinaries are the only commands a boundary probe may run on a host.
var readOnlyBinaries = []string{
	"ovs-vsctl", "ovs-appctl", "rdma", "devlink", "modinfo", "ethtool", "ip", "mokutil",
	"mlxfwmanager", "mlxconfig", "cat", "ls", "readlink", "uname",
}

// writeVerbs are rejected wherever they appear, so a read-only binary cannot be turned into a write.
var writeVerbs = []string{
	" set ", " add ", " del ", " delete ", " create ", " flush ", " modify ",
	" replace ", " reset ", " down ", " up ", " start ", " stop ", " enable ",
	" disable ", " write ", " rm ", " restart ",
}

// shellMetacharacters are rejected outright: probes compose results in Go, never in a shell.
var shellMetacharacters = []string{";", "&", "|", "`", "$(", ">", "<", "\n"}

// ValidateReadOnlyCommand refuses anything that is not a plain read of host state.
func ValidateReadOnlyCommand(command string) error {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return fmt.Errorf("empty host command")
	}

	for _, meta := range shellMetacharacters {
		if strings.Contains(trimmed, meta) {
			return fmt.Errorf("host command %q contains shell metacharacter %q", trimmed, meta)
		}
	}

	padded := " " + trimmed + " "

	for _, verb := range writeVerbs {
		if strings.Contains(padded, verb) {
			return fmt.Errorf("host command %q contains write verb %q", trimmed, strings.TrimSpace(verb))
		}
	}

	binary := strings.Fields(trimmed)[0]
	for _, allowed := range readOnlyBinaries {
		if binary == allowed {
			return nil
		}
	}

	return fmt.Errorf("host command %q does not start with an allowed read-only binary (%s)",
		trimmed, strings.Join(readOnlyBinaries, ", "))
}

// Host is a read-only view of one node's host state, with a log of every command it ran.
type Host struct {
	apiClient   *clients.Settings
	node        string
	access      hostAccess
	commands    []string
	established bool
}

// NewHost returns a host reader for the given node. The access path is resolved lazily.
func NewHost(apiClient *clients.Settings, node string) *Host {
	return &Host{apiClient: apiClient, node: node}
}

// Node returns the node name this reader is bound to.
func (host *Host) Node() string {
	if host == nil {
		return ""
	}

	return host.node
}

// Commands returns every command this reader ran, in order, for the evidence record.
func (host *Host) Commands() []string {
	if host == nil {
		return nil
	}

	return append([]string{}, host.commands...)
}

// Read runs one read-only command through the first available host access path.
func (host *Host) Read(ctx context.Context, command string) (string, error) {
	if host == nil || host.apiClient == nil {
		return "", fmt.Errorf("no cluster client for host reads on node %q", host.Node())
	}

	if err := ValidateReadOnlyCommand(command); err != nil {
		return "", err
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}

	access, err := host.resolveAccess()
	if err != nil {
		return "", err
	}

	host.commands = append(host.commands, command)

	output, err := host.execOnDaemon(access, fmt.Sprintf(access.wrapper, command))
	if err != nil {
		return "", fmt.Errorf("read %q on node %q via %s failed: %w", command, host.node, access.name, err)
	}

	return strings.TrimSpace(output), nil
}

// ReadTolerant runs a read-only command and returns its output even when the command exits non-zero.
// Some host tools report a state through their exit code (mokutil exits 255 when the machine cannot do
// Secure Boot), and that state is the fact the probe wants, not a probe failure.
func (host *Host) ReadTolerant(ctx context.Context, command string) (string, error) {
	if host == nil || host.apiClient == nil {
		return "", fmt.Errorf("no cluster client for host reads on node %q", host.Node())
	}

	if err := ValidateReadOnlyCommand(command); err != nil {
		return "", err
	}

	access, err := host.resolveAccess()
	if err != nil {
		return "", err
	}

	host.commands = append(host.commands, command)

	output, execErr := host.execOnDaemon(access, fmt.Sprintf(access.wrapper, command))

	return strings.TrimSpace(output), execErr
}

// resolveAccess finds the first daemon pod on the node that can reach the host.
func (host *Host) resolveAccess() (hostAccess, error) {
	if host.established {
		return host.access, nil
	}

	for _, access := range hostAccessChain {
		pods, err := host.daemonPods(access)
		if err != nil || len(pods) == 0 {
			continue
		}

		host.access = access
		host.established = true

		return access, nil
	}

	return hostAccess{}, fmt.Errorf("no host access pod (%s) found on node %q",
		host.accessNames(), host.node)
}

func (host *Host) accessNames() string {
	names := make([]string, 0, len(hostAccessChain))

	for _, access := range hostAccessChain {
		names = append(names, access.name)
	}

	return strings.Join(names, ", ")
}

func (host *Host) daemonPods(access hostAccess) ([]*pod.Builder, error) {
	options := metav1.ListOptions{
		LabelSelector: labels.SelectorFromSet(labels.Set(parseSelector(access.selector))).String(),
		FieldSelector: fields.SelectorFromSet(fields.Set{"spec.nodeName": host.node}).String(),
	}

	return pod.List(host.apiClient, access.namespace, options)
}

// parseSelector turns "k=v" into a map for the label selector helper.
func parseSelector(selector string) map[string]string {
	parts := strings.SplitN(selector, "=", 2)
	if len(parts) != 2 {
		return map[string]string{}
	}

	return map[string]string{parts[0]: parts[1]}
}

func (host *Host) execOnDaemon(access hostAccess, wrappedCommand string) (string, error) {
	pods, err := host.daemonPods(access)
	if err != nil {
		return "", err
	}

	if len(pods) == 0 {
		return "", fmt.Errorf("no %s pod on node %q", access.name, host.node)
	}

	err = pods[0].WaitUntilRunning(PodReadyTimeout())
	if err != nil {
		return "", err
	}

	klog.V(90).Infof("Running host command %q on %s pod %s", wrappedCommand, access.name, pods[0].Definition.Name)

	buffer, err := pods[0].ExecCommandWithTimeout([]string{"sh", "-c", wrappedCommand}, DefaultTimeout())
	if err != nil {
		return buffer.String(), fmt.Errorf("%w; output: %s", err, strings.TrimSpace(buffer.String()))
	}

	return buffer.String(), nil
}

// DefaultTimeout is the per-command budget, kept as functions so the suite can override them in tests.
func DefaultTimeout() time.Duration {
	return 2 * time.Minute
}

// PodReadyTimeout is the budget for waiting for a daemon pod to be running.
func PodReadyTimeout() time.Duration {
	return 5 * time.Minute
}
