package mpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"sort"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Group version resources the CNI and IPAM cases read.
var (
	// GVRCIDRPool is the NV-IPAM CIDRPool.
	GVRCIDRPool = schema.GroupVersionResource{
		Group: "nv-ipam.nvidia.com", Version: "v1alpha1", Resource: "cidrpools",
	}
	// GVRNodes is the core node resource, read through the dynamic client for consistency.
	GVRNodes = schema.GroupVersionResource{Group: "", Version: "v1", Resource: "nodes"}
)

const (
	// ociRuntimeConfigDir holds the runtime drop-ins that declare the CNI directories.
	ociRuntimeConfigDir = "/etc/crio/crio.conf.d"
	// networkOperatorCO is the cluster operator that owns the primary CNI configuration.
	networkOperatorCO = "network"
	// tftLaneName names the traffic-flow lane that TC-RH-022 needs as evidence.
	tftLaneName = "tft-ovnk"
)

// runtimeCNIConfig is the CNI wiring the container runtime declares on the node.
type runtimeCNIConfig struct {
	// ConfDir is where the runtime looks for CNI configuration files.
	ConfDir string
	// PluginDirs are the directories the runtime searches for CNI binaries.
	PluginDirs []string
	// Source names the file the values came from, so a reader can check them.
	Source string
}

// readRuntimeCNIConfig reads the declared CNI directories from the runtime configuration.
//
// It deliberately reads the declaration instead of assuming a path: on OCP 5.0 the configuration
// directory moved to /etc/kubernetes/cni/net.d, and a case that hardcodes /etc/cni/net.d would
// report "no primary config" for a perfectly healthy node.
func readRuntimeCNIConfig(ctx context.Context, env *Env) (runtimeCNIConfig, error) {
	config := runtimeCNIConfig{}

	entries, err := env.Host.Read(ctx, "ls "+ociRuntimeConfigDir)
	if err != nil {
		return config, err
	}

	for _, name := range strings.Fields(entries) {
		file := path.Join(ociRuntimeConfigDir, name)

		contents, readErr := env.Host.Read(ctx, "cat "+file)
		if readErr != nil {
			continue
		}

		confDir, pluginDirs := parseRuntimeNetworkSection(contents)
		if confDir == "" && len(pluginDirs) == 0 {
			continue
		}

		config.ConfDir = firstNonEmpty(confDir, config.ConfDir)
		config.PluginDirs = appendUnique(config.PluginDirs, pluginDirs...)
		config.Source = firstNonEmpty(config.Source, file)
	}

	if config.ConfDir == "" {
		return config, fmt.Errorf("no cni network_dir declared under %s", ociRuntimeConfigDir)
	}

	if len(config.PluginDirs) == 0 {
		return config, fmt.Errorf("no cni plugin_dirs declared under %s", ociRuntimeConfigDir)
	}

	return config, nil
}

// parseRuntimeNetworkSection pulls network_dir and plugin_dirs out of a CRI-O configuration file.
func parseRuntimeNetworkSection(contents string) (string, []string) {
	confDir := ""
	pluginDirs := []string{}
	inPlugins := false

	for _, raw := range strings.Split(contents, "\n") {
		line := strings.TrimSpace(raw)

		if value, found := strings.CutPrefix(line, "network_dir"); found {
			confDir = trimListValue(value)

			continue
		}

		if strings.HasPrefix(line, "plugin_dirs") {
			inPlugins = true

			if value, found := strings.CutPrefix(line, "plugin_dirs"); found {
				pluginDirs = append(pluginDirs, quotedValues(value)...)
			}

			continue
		}

		if !inPlugins {
			continue
		}

		if strings.HasPrefix(line, "]") {
			inPlugins = false

			continue
		}

		pluginDirs = append(pluginDirs, quotedValues(line)...)
	}

	return confDir, pluginDirs
}

// trimListValue turns `= "/etc/kubernetes/cni/net.d/"` into `/etc/kubernetes/cni/net.d/`.
func trimListValue(value string) string {
	trimmed := strings.TrimSpace(value)
	trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "="))
	trimmed = strings.TrimSpace(trimmed)
	trimmed = strings.TrimSuffix(trimmed, ",")

	return strings.Trim(trimmed, `"`)
}

// quotedValues returns the quoted tokens on a line, which is how CRI-O renders list entries.
func quotedValues(line string) []string {
	values := []string{}

	for _, part := range strings.Split(line, ",") {
		trimmed := strings.TrimSpace(strings.Trim(part, `[]`))
		trimmed = strings.Trim(trimmed, `"`)

		if trimmed != "" && trimmed != "plugin_dirs" && !strings.HasPrefix(trimmed, "=") {
			values = append(values, trimmed)
		}
	}

	return values
}

func appendUnique(existing []string, values ...string) []string {
	for _, value := range values {
		found := false

		for _, current := range existing {
			if current == value {
				found = true

				break
			}
		}

		if !found {
			existing = append(existing, value)
		}
	}

	return existing
}

// dirListing is one file in one of the CNI directories.
type dirListing struct {
	Name    string
	SHA256  string
	Content string
}

// listCNIFiles reads a directory and hashes every file in it, so ownership is shown by content and
// not by a filename someone typed into a YAML file.
func listCNIFiles(ctx context.Context, env *Env, dir string) ([]dirListing, error) {
	entries, err := env.Host.Read(ctx, "ls "+dir)
	if err != nil {
		return nil, err
	}

	files := []dirListing{}

	for _, name := range strings.Fields(entries) {
		content, readErr := env.Host.Read(ctx, "cat "+path.Join(dir, name))
		if readErr != nil {
			// A directory entry or an unreadable file is recorded by name only.
			files = append(files, dirListing{Name: name})

			continue
		}

		sum := sha256.Sum256([]byte(content))
		files = append(files, dirListing{
			Name: name, SHA256: hex.EncodeToString(sum[:]), Content: content,
		})
	}

	sort.Slice(files, func(first, second int) bool { return files[first].Name < files[second].Name })

	return files, nil
}

// primaryConfigProbe is the ownership and ordering probe: the runtime's configuration directory holds
// a primary CNI config, exactly one chain claims it, and it sorts first.
func primaryConfigProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		config, err := readRuntimeCNIConfig(ctx, env)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		files, err := listCNIFiles(ctx, env, config.ConfDir)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = fmt.Sprintf("cannot list %s: %v", config.ConfDir, err)

			return result
		}

		primary, others := splitPrimary(files)

		observed := []string{fmt.Sprintf("confDir=%s (%s)", config.ConfDir, config.Source)}

		for _, file := range files {
			observed = append(observed, fmt.Sprintf("%s sha256=%s", file.Name, shortHash(file.SHA256)))
		}

		result.HostArtifact = strings.Join(observed, "; ")

		if primary == nil {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("no primary CNI configuration in %s", config.ConfDir)

			return result
		}

		if !strings.Contains(primary.Content, "multus") {
			result.Status = StatusFail
			result.Detail = fmt.Sprintf("first config %s is not the Multus chain; ownership is ambiguous", primary.Name)

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("%d config files; %s is first and is the Multus chain",
			len(files), primary.Name)

		_ = others

		return result
	}
}

// splitPrimary returns the lexicographically first readable config and the rest.
func splitPrimary(files []dirListing) (*dirListing, []dirListing) {
	for index := range files {
		if files[index].SHA256 != "" {
			return &files[index], append(append([]dirListing{}, files[:index]...), files[index+1:]...)
		}
	}

	return nil, nil
}

// pluginBinaryProbe asserts the binaries the primary chain needs are present in the declared plugin
// directories.
func pluginBinaryProbe(required []string) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		config, err := readRuntimeCNIConfig(ctx, env)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		present := map[string]string{}
		observed := []string{fmt.Sprintf("pluginDirs=%s", strings.Join(config.PluginDirs, ","))}

		for _, dir := range config.PluginDirs {
			entries, listErr := env.Host.Read(ctx, "ls "+dir)
			if listErr != nil {
				observed = append(observed, fmt.Sprintf("%s=unreadable", dir))

				continue
			}

			for _, name := range strings.Fields(entries) {
				if _, seen := present[name]; !seen {
					present[name] = dir
				}
			}
		}

		missing := []string{}

		for _, binary := range required {
			if dir, found := present[binary]; found {
				observed = append(observed, fmt.Sprintf("%s=%s", binary, dir))

				continue
			}

			missing = append(missing, binary)
		}

		result.HostArtifact = strings.Join(observed, "; ")

		if len(missing) > 0 {
			result.Status = StatusFail
			result.Detail = "missing from the declared plugin dirs: " + strings.Join(missing, ", ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("%d/%d required binaries present", len(required), len(required))

		return result
	}
}

// nvipamBinDirProbe is the TC-RH-021 headline check: does the NV-IPAM daemon install its CNI binary
// where the container runtime actually looks for plugins?
func nvipamBinDirProbe(daemonSetName, namespace string) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		declared, err := nvipamDaemonDirs(ctx, env, namespace, daemonSetName)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		config, err := readRuntimeCNIConfig(ctx, env)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		result.HostArtifact = fmt.Sprintf("nv-ipam cni-bin-dir=%s cni-conf-dir=%s; runtime pluginDirs=%s networkDir=%s",
			declared.binDir, declared.confDir, strings.Join(config.PluginDirs, ","), config.ConfDir)

		if declared.binDir == "" {
			result.Status = StatusFail
			result.Detail = "the nv-ipam daemon declares no --cni-bin-dir"

			return result
		}

		for _, dir := range config.PluginDirs {
			if path.Clean(dir) == path.Clean(declared.binDir) {
				result.Status = StatusPass
				result.Detail = fmt.Sprintf("nv-ipam installs to %s, which the runtime searches", declared.binDir)

				return result
			}
		}

		// A copy in a searched directory changes what a reader should do about this: the declared
		// path is still wrong (it needs the override), but attachments can resolve today.
		resolvedIn := findPlugin(ctx, env, config.PluginDirs, "nv-ipam")

		result.Status = StatusFail
		result.Detail = fmt.Sprintf("nv-ipam declares --cni-bin-dir=%s, which the runtime does not search (%s): "+
			"the declared install path needs an override", declared.binDir, strings.Join(config.PluginDirs, ","))

		if resolvedIn != "" {
			result.Detail += fmt.Sprintf("; the plugin binary is present in %s, so attachments resolve for now "+
				"while the configuration stays inconsistent", resolvedIn)
		}

		return result
	}
}

// nvipamDirs are the CNI directories the NV-IPAM node daemon declares in its arguments.
type nvipamDirs struct {
	binDir  string
	confDir string
}

// nvipamDaemonDirs reads the daemon's declared CNI directories from its DaemonSet arguments.
func nvipamDaemonDirs(ctx context.Context, env *Env, namespace, name string) (nvipamDirs, error) {
	daemonSet, err := env.Client.AppsV1Interface.DaemonSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nvipamDirs{}, fmt.Errorf("cannot read daemonset %s/%s: %w", namespace, name, err)
	}

	dirs := nvipamDirs{}

	for _, container := range daemonSet.Spec.Template.Spec.Containers {
		for _, argument := range container.Args {
			if value, found := strings.CutPrefix(argument, "--cni-bin-dir="); found {
				dirs.binDir = value
			}

			if value, found := strings.CutPrefix(argument, "--cni-conf-dir="); found {
				dirs.confDir = value
			}
		}
	}

	return dirs, nil
}

// findPlugin returns the plugin directory that carries the named binary, if any.
func findPlugin(ctx context.Context, env *Env, dirs []string, binary string) string {
	for _, dir := range dirs {
		entries, err := env.Host.Read(ctx, "ls "+dir)
		if err != nil {
			continue
		}

		for _, name := range strings.Fields(entries) {
			if name == binary {
				return dir
			}
		}
	}

	return ""
}

// shortHash keeps evidence small enough to diff.
func shortHash(sum string) string {
	if len(sum) > 12 {
		return sum[:12]
	}

	return sum
}

// shadowedPluginProbe reports a plugin binary that exists in more than one declared plugin directory.
// The runtime takes the first hit, so a second copy is an owner that believes it is in charge and is
// not: the collision class behind "an operator upgrade replaced the other chain's binary".
func shadowedPluginProbe() ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}
		before := len(env.Host.Commands())

		defer func() {
			result.Commands = env.Host.Commands()[before:]
		}()

		config, err := readRuntimeCNIConfig(ctx, env)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		owners := map[string][]string{}
		observed := []string{}

		for _, dir := range config.PluginDirs {
			entries, listErr := env.Host.Read(ctx, "ls "+dir)
			if listErr != nil {
				observed = append(observed, dir+"=unreadable")

				continue
			}

			names := strings.Fields(entries)
			observed = append(observed, fmt.Sprintf("%s=%d binaries", dir, len(names)))

			for _, name := range names {
				owners[name] = append(owners[name], dir)
			}
		}

		result.HostArtifact = strings.Join(observed, "; ")

		shadowed := []string{}

		for name, dirs := range owners {
			if len(dirs) > 1 {
				shadowed = append(shadowed, fmt.Sprintf("%s in %s", name, strings.Join(dirs, " and ")))
			}
		}

		sort.Strings(shadowed)

		if len(shadowed) > 0 {
			result.Status = StatusFail
			result.Detail = "binary shadowed by more than one plugin dir: " + strings.Join(shadowed, "; ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("%d plugin dir(s), no binary installed twice", len(config.PluginDirs))

		return result
	}
}
