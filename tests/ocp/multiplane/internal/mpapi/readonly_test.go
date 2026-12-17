//go:build unit_test

package mpapi

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"
)

// writeVerbsForGuard are the dynamic-client calls that would change cluster state.
var writeVerbsForGuard = map[string]bool{
	"Create": true, "Patch": true, "Update": true, "Delete": true,
	"DeleteAllOf": true, "Apply": true, "ApplyConfiguration": true,
}

// writeCallAllowlist names the functions allowed to issue a write verb, and why. The first three are
// server-side dry-run probes that persist nothing (patchDryRun is the shared helper the other two use).
// The rest are reviewed exceptions for TC-RH-032, which exists to produce a namespace-scoped credential:
// EnsureTrafficRunner writes only inside the suite's own namespace, and subjectAccessAllowed creates an
// authorization review rather than cluster state. The
// forbidden write that case proves is sent with dryRun=All from inside forbiddenWriteProbe, which is
// why that one is on the list too.
var writeCallAllowlist = map[string]bool{
	"dryRunPatch":          true,
	"dryRunCurrent":        true,
	"patchDryRun":          true,
	"EnsureTrafficRunner":  true,
	"subjectAccessAllowed": true,
	"forbiddenWriteProbe":  true,
}

// TestPackageNeverWritesToCluster enforces the epic constraint: a boundary case verifies a frozen
// profile and never creates, patches or deletes the object it checks.
func TestPackageNeverWritesToCluster(t *testing.T) {
	t.Parallel()

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("cannot list package files: %v", err)
	}

	checked := 0

	for _, file := range files {
		if file == "mpapi_test.go" || len(file) > 8 && file[len(file)-8:] == "_test.go" {
			continue
		}

		checked += countForbiddenCalls(t, file)
	}

	if checked == 0 {
		t.Fatal("the read-only guard inspected no files, which means it protects nothing")
	}
}

// countForbiddenCalls parses one file and reports every write verb outside the dry-run allowlist.
func countForbiddenCalls(t *testing.T, file string) int {
	t.Helper()

	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatalf("cannot parse %s: %v", file, err)
	}

	count := 0

	ast.Inspect(parsed, func(node ast.Node) bool {
		call, isCall := node.(*ast.CallExpr)
		if !isCall {
			return true
		}

		selector, isSelector := call.Fun.(*ast.SelectorExpr)
		if !isSelector || !writeVerbsForGuard[selector.Sel.Name] {
			return true
		}

		count++

		if !enclosingAllowed(parsed, call) {
			t.Errorf("%s calls %s outside a dry-run helper: boundary rows must not write to the cluster",
				file, selector.Sel.Name)
		}

		return true
	})

	return count
}

// enclosingAllowed reports whether the call sits inside a function on the allowlist.
func enclosingAllowed(file *ast.File, target *ast.CallExpr) bool {
	allowed := false

	ast.Inspect(file, func(node ast.Node) bool {
		function, ok := node.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			return true
		}

		if !writeCallAllowlist[function.Name.Name] {
			return true
		}

		ast.Inspect(function.Body, func(inner ast.Node) bool {
			if inner == target {
				allowed = true
			}

			return true
		})

		return true
	})

	return allowed
}

// TestValidateReadOnlyCommand refuses anything that could change the node, and allows the plain
// reads the matrix needs.
func TestValidateReadOnlyCommand(t *testing.T) {
	t.Parallel()

	allowed := []string{
		"ovs-vsctl get Open_vSwitch . other_config:hw-offload",
		"ovs-vsctl list-br",
		"ovs-appctl dpif/show",
		"rdma system show",
		"rdma link show",
		"devlink dev param show pci/0000:3b:00.0",
		"modinfo mlx5_core",
		"cat /sys/module/ib_core/parameters/netns_mode",
		"ip -br link show ens1f0np0",
		"mlxconfig -d 0000:3b:00.0 q",
		"mlxfwmanager --query",
	}

	for _, command := range allowed {
		if err := ValidateReadOnlyCommand(command); err != nil {
			t.Errorf("ValidateReadOnlyCommand(%q) = %v, want nil", command, err)
		}
	}

	rejected := []string{
		"",
		"reboot",
		"ovs-vsctl set Open_vSwitch . other_config:hw-offload=true",
		"ip link set dev ens1f0np0 up",
		"rdma link add mlx5_0 type netdev netdev ens1f0np0",
		"cat /etc/hostname; reboot",
		"modinfo mlx5_core | grep version",
		"bash -c 'rm -rf /var/lib/ovs'",
		"systemctl restart ovs-vswitchd",
	}

	for _, command := range rejected {
		if err := ValidateReadOnlyCommand(command); err == nil {
			t.Errorf("ValidateReadOnlyCommand(%q) = nil, want a rejection", command)
		}
	}
}
