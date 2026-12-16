package mpapi

import (
	"context"
	"fmt"
	"strings"

	authzv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

// TrafficRunner describes the namespace-scoped credential the suite creates for traffic cases.
type TrafficRunner struct {
	// Namespace is owned by the suite; the credential never reaches outside it.
	Namespace string
	// ServiceAccount is the identity a traffic case runs as.
	ServiceAccount string
	// RoleName is the role that holds the minimum permission set.
	RoleName string
}

// runnerPermission is one resource the runner may or may not touch.
type runnerPermission struct {
	Group    string
	Resource string
}

// User returns the ServiceAccount's user name, in the form the API server uses.
func (runner TrafficRunner) User() string {
	return fmt.Sprintf("system:serviceaccount:%s:%s", runner.Namespace, runner.ServiceAccount)
}

// DefaultTrafficRunner is the credential TC-RH-032 produces.
func DefaultTrafficRunner(namespace string) TrafficRunner {
	return TrafficRunner{
		Namespace:      namespace,
		ServiceAccount: "multiplane-traffic",
		RoleName:       "multiplane-traffic",
	}
}

// EnsureTrafficRunner creates the namespace, ServiceAccount, Role and RoleBinding for the traffic
// runner. It is the one reviewed exception to the suite's read-only rule: it writes only into its own
// namespace, and the role it grants is the minimum a traffic case needs.
func EnsureTrafficRunner(ctx context.Context, env *Env, runner TrafficRunner) error {
	if err := env.requireClient(); err != nil {
		return err
	}

	_, err := env.Client.CoreV1Interface.Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   runner.Namespace,
			Labels: map[string]string{"app.kubernetes.io/managed-by": "eco-gotests-multiplane"},
		},
	}, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("cannot create namespace %s: %w", runner.Namespace, err)
	}

	_, err = env.Client.CoreV1Interface.ServiceAccounts(runner.Namespace).Create(ctx, &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: runner.ServiceAccount, Namespace: runner.Namespace},
	}, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("cannot create serviceaccount %s/%s: %w", runner.Namespace, runner.ServiceAccount, err)
	}

	_, err = env.Client.RbacV1Interface.Roles(runner.Namespace).Create(ctx, &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: runner.RoleName, Namespace: runner.Namespace},
		Rules:      runnerRoleRules(),
	}, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("cannot create role %s/%s: %w", runner.Namespace, runner.RoleName, err)
	}

	_, err = env.Client.RbacV1Interface.RoleBindings(runner.Namespace).Create(ctx, &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: runner.RoleName, Namespace: runner.Namespace},
		RoleRef: rbacv1.RoleRef{
			APIGroup: rbacv1.GroupName,
			Kind:     "Role",
			Name:     runner.RoleName,
		},
		Subjects: []rbacv1.Subject{{
			Kind:      rbacv1.ServiceAccountKind,
			Name:      runner.ServiceAccount,
			Namespace: runner.Namespace,
		}},
	}, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("cannot create rolebinding %s/%s: %w", runner.Namespace, runner.RoleName, err)
	}

	return nil
}

// runnerRoleRules is the minimum a traffic case needs: run its own workload, read the pinned NADs,
// and nothing that would let it change policy, a NAD or bridge configuration.
func runnerRoleRules() []rbacv1.PolicyRule {
	return []rbacv1.PolicyRule{
		{
			APIGroups: []string{""},
			Resources: []string{"pods", "pods/log", "pods/exec", "events"},
			Verbs:     []string{"create", "get", "list", "watch", "delete"},
		},
		{
			APIGroups: []string{"k8s.cni.cncf.io"},
			Resources: []string{"network-attachments"},
			Verbs:     []string{"get", "list"},
		},
	}
}

// runnerRoleProbe asserts the granted rules stay inside the minimum: reading NADs is allowed, changing
// policy, NADs or bridge configuration never is.
func runnerRoleProbe(runner TrafficRunner) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		role, err := env.Client.RbacV1Interface.Roles(runner.Namespace).Get(ctx, runner.RoleName, metav1.GetOptions{})
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = fmt.Sprintf("cannot read role %s/%s: %v (run TC-RH-032 setup first)",
				runner.Namespace, runner.RoleName, err)

			return result
		}

		excess := []string{}
		granted := []string{}

		for _, rule := range role.Rules {
			for _, resource := range rule.Resources {
				granted = append(granted, fmt.Sprintf("%s/%s:%s", strings.Join(rule.APIGroups, ","),
					resource, strings.Join(rule.Verbs, ",")))

				excess = append(excess, forbiddenByRule(rule, resource)...)
			}
		}

		result.HostArtifact = "role " + runner.RoleName + " rules: " + strings.Join(granted, "; ")

		if len(excess) > 0 {
			result.Status = StatusFail
			result.Detail = "the runner can change configuration it must only read: " + strings.Join(excess, "; ")

			return result
		}

		result.Status = StatusPass
		result.Detail = fmt.Sprintf("%d rules, none of them allows a change to policy, NAD or bridge configuration",
			len(role.Rules))

		return result
	}
}

// forbiddenByRule reports the write permission one rule grants on one forbidden resource.
func forbiddenByRule(rule rbacv1.PolicyRule, resource string) []string {
	excess := []string{}

	for _, permission := range forbiddenRunnerResources() {
		if !resourceMatches(rule, resource, permission) {
			continue
		}

		for _, verb := range rule.Verbs {
			if containsString(forbiddenRunnerVerbs(), verb) || verb == "*" {
				excess = append(excess, fmt.Sprintf("%s %s/%s", verb, permission.Group, permission.Resource))
			}
		}
	}

	return excess
}

// resourceMatches reports whether a rule's group/resource pair covers one forbidden resource.
func resourceMatches(rule rbacv1.PolicyRule, resource string, permission runnerPermission) bool {
	if resource != permission.Resource && resource != "*" {
		return false
	}

	for _, group := range rule.APIGroups {
		if group == permission.Group || group == "*" {
			return true
		}
	}

	return false
}

// forbiddenWriteProbe attempts a write the runner must not be allowed to make, as the runner, and
// requires the API server to refuse it.
//
// The attempt is sent twice over safely: by impersonating the ServiceAccount, and with dryRun=All, so
// even if authorization wrongly permits it, nothing is created.
func forbiddenWriteProbe(runner TrafficRunner) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		client, err := impersonatingClient(env, runner)
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		attempts := []struct {
			name  string
			build func() (*unstructured.Unstructured, error)
		}{
			{name: "create network-attachment", build: forbiddenNAD},
		}

		refused := []string{}

		for _, attempt := range attempts {
			object, buildErr := attempt.build()
			if buildErr != nil {
				result.Status = StatusBlocked
				result.Detail = buildErr.Error()

				return result
			}

			_, createErr := client.Resource(GVRNAD).Namespace(runner.Namespace).Create(ctx, object, metav1.CreateOptions{
				DryRun:          []string{metav1.DryRunAll},
				FieldValidation: metav1.FieldValidationStrict,
			})

			switch {
			case createErr == nil:
				result.Status = StatusFail
				result.Detail = fmt.Sprintf("the runner was allowed to %s: authorization does not hold", attempt.name)

				return result
			case apierrors.IsForbidden(createErr):
				refused = append(refused, attempt.name+" -> Forbidden")
			case apierrors.IsUnauthorized(createErr):
				result.Status = StatusBlocked
				result.Detail = "impersonation was refused, so the runner's own permissions were not exercised: " +
					createErr.Error()

				return result
			default:
				result.Status = StatusFail
				result.Detail = fmt.Sprintf("%s was not refused by authorization but by something else: %v",
					attempt.name, createErr)

				return result
			}
		}

		result.HostArtifact = "attempted as " + runner.User() + " with dryRun=All: " + strings.Join(refused, "; ")
		result.Status = StatusPass
		result.Detail = "the API server refused the write the runner must not make"

		return result
	}
}

// forbiddenNAD builds the NetworkAttachmentDefinition the runner must not be able to create.
func forbiddenNAD() (*unstructured.Unstructured, error) {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "k8s.cni.cncf.io/v1",
		"kind":       "NetworkAttachmentDefinition",
		"metadata":   map[string]any{"name": "multiplane-forbidden-write-probe"},
		"spec":       map[string]any{"config": `{"cniVersion":"0.3.1","type":"bridge"}`},
	}}, nil
}

// impersonatingClient returns a dynamic client that acts as the traffic runner's ServiceAccount.
func impersonatingClient(env *Env, runner TrafficRunner) (dynamic.Interface, error) {
	config := rest.CopyConfig(env.Client.Config)
	config.Impersonate = rest.ImpersonationConfig{UserName: runner.User()}

	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("cannot build an impersonating client: %w", err)
	}

	return client, nil
}

// allowedActionProbe asserts the runner keeps the permissions a traffic case needs, using
// SubjectAccessReview so no workload is created during a read-only run.
func allowedActionProbe(runner TrafficRunner) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		required := []struct {
			label string
			attrs authzv1.ResourceAttributes
		}{
			{label: "create pods", attrs: authzv1.ResourceAttributes{
				Namespace: runner.Namespace, Verb: "create", Resource: "pods",
			}},
			{label: "get network-attachments", attrs: authzv1.ResourceAttributes{
				Namespace: runner.Namespace, Verb: "get", Resource: "network-attachments", Group: "k8s.cni.cncf.io",
			}},
		}

		observed := []string{}

		for _, action := range required {
			allowed, err := subjectAccessAllowed(ctx, env, runner, action.attrs)
			if err != nil {
				result.Status = StatusBlocked
				result.Detail = err.Error()

				return result
			}

			observed = append(observed, fmt.Sprintf("%s=%t", action.label, allowed))

			if !allowed {
				result.HostArtifact = strings.Join(observed, "; ")
				result.Status = StatusFail
				result.Detail = fmt.Sprintf("the runner cannot %s, so it cannot run traffic at all", action.label)

				return result
			}
		}

		result.HostArtifact = "subjectaccessreview for " + runner.User() + ": " + strings.Join(observed, "; ")
		result.Status = StatusPass
		result.Detail = "the runner can create its workload and attach pinned NADs; it still cannot change configuration"

		return result
	}
}

// privilegedSCCProbe asserts the suite's own credential holds no privileged SCC, so the repository
// cannot quietly depend on a blanket grant.
func privilegedSCCProbe(runner TrafficRunner) ProbeFunc {
	return func(ctx context.Context, env *Env) LayerResult {
		if err := env.requireClient(); err != nil {
			return LayerResult{Layer: LayerConsumer, Status: StatusBlocked, Detail: err.Error()}
		}

		result := LayerResult{Layer: LayerConsumer}

		allowed, err := subjectAccessAllowed(ctx, env, runner, authzv1.ResourceAttributes{
			Group: "security.openshift.io", Resource: "securitycontextconstraints",
			Name: "privileged", Verb: "use",
		})
		if err != nil {
			result.Status = StatusBlocked
			result.Detail = err.Error()

			return result
		}

		result.HostArtifact = fmt.Sprintf("subjectaccessreview: %s use scc/privileged = %t", runner.User(), allowed)

		if allowed {
			result.Status = StatusFail
			result.Detail = "the traffic runner may use the privileged SCC: that is the blanket grant this case forbids"

			return result
		}

		result.Status = StatusPass
		result.Detail = "the traffic runner cannot use the privileged SCC"

		return result
	}
}

// subjectAccessAllowed asks the API server whether one user may perform one action.
func subjectAccessAllowed(
	ctx context.Context, env *Env, runner TrafficRunner, attributes authzv1.ResourceAttributes,
) (bool, error) {
	review := &authzv1.SubjectAccessReview{
		Spec: authzv1.SubjectAccessReviewSpec{
			User:               runner.User(),
			ResourceAttributes: &attributes,
		},
	}

	result, err := env.Client.K8sClient.AuthorizationV1().SubjectAccessReviews().
		Create(ctx, review, metav1.CreateOptions{})
	if err != nil {
		return false, fmt.Errorf("cannot create a subjectaccessreview: %w", err)
	}

	return result.Status.Allowed, nil
}
