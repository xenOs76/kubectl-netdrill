package mcp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xenos76/kubectl-netdrill/internal/k8s"
	"github.com/xenos76/kubectl-netdrill/internal/netdrill"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

// namespaceInput specifies the target namespace and optional ticket authorization.
type namespaceInput struct {
	Namespace string `json:"namespace,omitempty" jsonschema:"Kubernetes namespace (defaults to MCP -n flag)"`
	TicketID  string `json:"ticketId,omitempty" jsonschema:"Ticket ID for delete/exec when pod is ticket-tagged"`
}

// podCreateInput specifies parameters for creating a troubleshooting pod.
type podCreateInput struct {
	namespaceInput
	PodName string `json:"podName,omitempty" jsonschema:"Pod name (default netdrill)"`
	// Node labels for scheduling (e.g. kubernetes.io/hostname=<node>).
	NodeSelector map[string]string `json:"nodeSelector,omitempty" jsonschema:"Node labels for scheduling"`
	// ServiceAccount for the pod (required for EKS IRSA).
	ServiceAccount string `json:"serviceAccount,omitempty" jsonschema:"ServiceAccount name (e.g. for EKS IRSA)"`
	// Environment variables KEY=VALUE style map.
	Env map[string]string `json:"env,omitempty" jsonschema:"Environment variables"`
	// Container ports to expose.
	Ports []int32 `json:"ports,omitempty" jsonschema:"Container ports to expose"`
	// Use the host network namespace.
	HostNetwork bool `json:"hostNetwork,omitempty" jsonschema:"Use host networking"`
	// Apply Kubernetes Restricted Pod Security Standards and hardening defaults.
	Secure bool `json:"secure,omitempty" jsonschema:"Apply Restricted PSS security hardening"`
	// Additional labels on the pod.
	Labels map[string]string `json:"labels,omitempty" jsonschema:"Additional labels"`
	// Workload (pod or deployment) to clone settings from.
	SameAs string `json:"sameAs,omitempty" jsonschema:"Workload to clone settings from"`
	// Container name within target to clone from.
	SameAsContainer string `json:"sameAsContainer,omitempty" jsonschema:"Container to clone settings from"`
	CPURequest      string `json:"cpuRequest,omitempty" jsonschema:"CPU request (e.g. 100m)"`
	MemoryRequest   string `json:"memoryRequest,omitempty" jsonschema:"Memory request (e.g. 128Mi)"`
	CPULimit        string `json:"cpuLimit,omitempty" jsonschema:"CPU limit (e.g. 200m)"`
	MemoryLimit     string `json:"memoryLimit,omitempty" jsonschema:"Memory limit (e.g. 256Mi)"`
}

// podNameInput specifies a pod by name and namespace.
type podNameInput struct {
	namespaceInput
	PodName string `json:"podName" jsonschema:"Pod name"`
}

// podExecInput specifies command execution parameters in a pod container.
type podExecInput struct {
	podNameInput
	Command       []string `json:"command" jsonschema:"Command and arguments to run in the container"`
	ContainerName string   `json:"containerName,omitempty" jsonschema:"Container name (default netdrill)"`
}

// runCreateInput specifies parameters for running an ephemeral pod.
type runCreateInput struct {
	podCreateInput
	Command []string `json:"command,omitempty" jsonschema:"Optional one-shot command instead of sleep loop"`
}

// deploymentCreateInput specifies parameters for creating a troubleshooting deployment.
type deploymentCreateInput struct {
	namespaceInput
	Name string `json:"name,omitempty" jsonschema:"Deployment name (default netdrill)"`
	// Node labels for scheduling (e.g. kubernetes.io/hostname=<node>).
	NodeSelector map[string]string `json:"nodeSelector,omitempty" jsonschema:"Node labels for scheduling"`
	// ServiceAccount for the pod (required for EKS IRSA).
	ServiceAccount string `json:"serviceAccount,omitempty" jsonschema:"ServiceAccount name (e.g. for EKS IRSA)"`
	// Environment variables KEY=VALUE style map.
	Env map[string]string `json:"env,omitempty" jsonschema:"Environment variables"`
	// Container ports to expose.
	Ports []int32 `json:"ports,omitempty" jsonschema:"Container ports to expose"`
	// Use the host network namespace.
	HostNetwork bool `json:"hostNetwork,omitempty" jsonschema:"Use host networking"`
	// Apply Kubernetes Restricted Pod Security Standards and hardening defaults.
	Secure bool `json:"secure,omitempty" jsonschema:"Apply Restricted PSS security hardening"`
	// Replica count (default 1).
	Replicas *int32 `json:"replicas,omitempty" jsonschema:"Number of replicas (default 1)"`
	// Additional labels on the Deployment and pod template.
	Labels          map[string]string `json:"labels,omitempty" jsonschema:"Additional labels"`
	SameAs          string            `json:"sameAs,omitempty" jsonschema:"Workload to clone settings from"`
	SameAsContainer string            `json:"sameAsContainer,omitempty" jsonschema:"Container to clone settings from"`
	CPURequest      string            `json:"cpuRequest,omitempty" jsonschema:"CPU request (e.g. 100m)"`
	MemoryRequest   string            `json:"memoryRequest,omitempty" jsonschema:"Memory request (e.g. 128Mi)"`
	CPULimit        string            `json:"cpuLimit,omitempty" jsonschema:"CPU limit (e.g. 200m)"`
	MemoryLimit     string            `json:"memoryLimit,omitempty" jsonschema:"Memory limit (e.g. 256Mi)"`
}

// deploymentNameInput specifies a deployment by name and namespace.
type deploymentNameInput struct {
	namespaceInput
	Name string `json:"name" jsonschema:"Deployment name"`
}

// debugAddInput specifies parameters for attaching an ephemeral debug container.
type debugAddInput struct {
	podNameInput
	TargetContainer string `json:"targetContainer,omitempty" jsonschema:"Container to share process namespace with"`
}

// listPodsInput specifies filtering options when listing managed pods.
type listPodsInput struct {
	namespaceInput
}

// podCreateOutput contains details of a created pod or deployment.
type podCreateOutput struct {
	Namespace string `json:"namespace"`
	PodName   string `json:"podName"`
	Owner     string `json:"owner"`
	Ticket    string `json:"ticket,omitempty"`
}

// podExecOutput contains standard output, standard error, and exit status from execution.
type podExecOutput struct {
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	ExitCode  int    `json:"exitCode"`
	Truncated bool   `json:"truncated,omitempty"`
}

// listPodEntry represents a single pod in list output.
type listPodEntry struct {
	Name      string `json:"name"`
	Owner     string `json:"owner"`
	Ticket    string `json:"ticket,omitempty"`
	Phase     string `json:"phase"`
	Namespace string `json:"namespace"`
}

// listPodsOutput contains the list of managed pods.
type listPodsOutput struct {
	Pods []listPodEntry `json:"pods"`
}

// registerTools registers all pod and deployment MCP tools with the server.
func registerTools(server *mcp.Server, deps *Deps) {
	registerPodTools(server, deps)
	registerDeploymentTools(server, deps)
}

// registerPodTools registers pod creation, deletion, wait, and exec MCP tools.
func registerPodTools(server *mcp.Server, deps *Deps) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "netdrill_pod_create",
		Description: "Create a persistent netdrill troubleshooting pod. " +
			"Supports nodeSelector (e.g. kubernetes.io/hostname=<node>), serviceAccount (IRSA), " +
			"env, ports, and hostNetwork. " +
			"Image includes https-wrench; prefer it for TLS/HTTPS via netdrill_pod_exec.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in podCreateInput) (
		*mcp.CallToolResult, podCreateOutput, error,
	) {
		return handlePodCreate(ctx, deps, in)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "netdrill_pod_delete",
		Description: "Delete a netdrill-managed pod owned by this MCP session",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in podNameInput) (*mcp.CallToolResult, any, error) {
		return handlePodDelete(ctx, deps, in)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "netdrill_pod_wait",
		Description: "Wait until a netdrill pod is Running",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in podNameInput) (*mcp.CallToolResult, any, error) {
		return handlePodWait(ctx, deps, in)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "netdrill_pod_exec",
		Description: "Run a command in a netdrill pod; returns stdout/stderr",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in podExecInput) (*mcp.CallToolResult, podExecOutput, error) {
		return handlePodExec(ctx, deps, in)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "netdrill_run_create",
		Description: "Create an ephemeral netdrill pod (not deleted automatically). " +
			"Supports nodeSelector, serviceAccount (IRSA), env, ports, hostNetwork, " +
			"and optional one-shot command. " +
			"Image includes https-wrench; prefer it for TLS/HTTPS via netdrill_pod_exec.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in runCreateInput) (
		*mcp.CallToolResult, podCreateOutput, error,
	) {
		return handleRunCreate(ctx, deps, in)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "netdrill_run_cleanup",
		Description: "Delete an ephemeral netdrill pod",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in podNameInput) (*mcp.CallToolResult, any, error) {
		return handlePodDelete(ctx, deps, in)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "netdrill_debug_add",
		Description: "Add a netdrill-debug ephemeral container to an existing pod",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in debugAddInput) (*mcp.CallToolResult, any, error) {
		return handleDebugAdd(ctx, deps, in)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "netdrill_debug_exec",
		Description: "Run a command in the netdrill-debug ephemeral container; returns stdout/stderr",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in podExecInput) (*mcp.CallToolResult, podExecOutput, error) {
		in.ContainerName = netdrill.ContainerDebug
		return handlePodExec(ctx, deps, in)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "netdrill_list_managed_pods",
		Description: "List netdrill-managed pods for this MCP session owner",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listPodsInput) (
		*mcp.CallToolResult, listPodsOutput, error,
	) {
		return handleListPods(ctx, deps, in)
	})
}

// registerDeploymentTools registers deployment creation and deletion MCP tools.
func registerDeploymentTools(server *mcp.Server, deps *Deps) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "netdrill_deployment_create",
		Description: "Create a netdrill troubleshooting Deployment. " +
			"Supports nodeSelector, serviceAccount (IRSA), env, ports, hostNetwork, " +
			"replicas, labels, and CPU/memory requests/limits.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in deploymentCreateInput) (
		*mcp.CallToolResult, podCreateOutput, error,
	) {
		return handleDeploymentCreate(ctx, deps, in)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "netdrill_deployment_delete",
		Description: "Delete a netdrill-managed Deployment owned by this MCP session",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in deploymentNameInput) (*mcp.CallToolResult, any, error) {
		return handleDeploymentDelete(ctx, deps, in)
	})
}

// resolveNamespace returns ns if non-empty, otherwise falls back to the default namespace.
func resolveNamespace(deps *Deps, ns string) string {
	if ns != "" {
		return ns
	}

	return deps.Cfg.DefaultNamespace
}

// defaultPodName returns name if non-empty, otherwise defaults to "netdrill".
func defaultPodName(name string) string {
	if name != "" {
		return name
	}

	return "netdrill"
}

// podConfigFromCreateInput converts MCP pod creation input into a netdrill.PodConfig.
func podConfigFromCreateInput(
	ctx context.Context,
	deps *Deps,
	in podCreateInput,
	ns, podName string,
) netdrill.PodConfig {
	return netdrill.PodConfig{
		Namespace:       ns,
		PodName:         podName,
		Image:           deps.resolveImage(ctx),
		ImagePullPolicy: deps.Cfg.ImagePullPolicy,
		Owner:           deps.Cfg.Owner,
		Ticket:          in.TicketID,
		NodeSelector:    maps.Clone(in.NodeSelector),
		ServiceAccount:  in.ServiceAccount,
		EnvVars:         maps.Clone(in.Env),
		Ports:           slices.Clone(in.Ports),
		HostNetwork:     in.HostNetwork,
		Labels:          maps.Clone(in.Labels),
		CPURequest:      in.CPURequest,
		MemoryRequest:   in.MemoryRequest,
		CPULimit:        in.CPULimit,
		MemoryLimit:     in.MemoryLimit,
	}
}

// getAuthorizedPod retrieves a pod by namespace and name, validating ownership and ticket access.
func (deps *Deps) getAuthorizedPod(
	ctx context.Context,
	ns, podName, ticketID string,
) (*corev1.Pod, error) {
	pod, err := deps.Client.CoreV1().Pods(ns).Get(ctx, podName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("getting pod %s/%s: %w", ns, podName, err)
	}

	if err := deps.Guard.AuthorizePod(pod, ticketID); err != nil {
		return nil, err
	}

	return pod, nil
}

// handlePodCreate handles the netdrill_pod_create tool invocation.
func handlePodCreate(ctx context.Context, deps *Deps, in podCreateInput) (*mcp.CallToolResult, podCreateOutput, error) {
	ns := resolveNamespace(deps, in.Namespace)
	podName := defaultPodName(in.PodName)

	cfg := podConfigFromCreateInput(ctx, deps, in, ns, podName)

	if in.SameAs != "" {
		var err error

		ns, err = applyMCPPodSameAs(ctx, deps, in, ns, &cfg)
		if err != nil {
			return nil, podCreateOutput{}, err
		}
	}

	if in.Secure {
		if err := k8s.ApplySecurePodConfig(&cfg); err != nil {
			return nil, podCreateOutput{}, err
		}
	}

	opts := k8s.PodOptionsFromConfig(cfg)

	_, err := k8s.CreatePod(ctx, deps.Client, opts)
	if err != nil {
		return nil, podCreateOutput{}, fmt.Errorf("creating pod: %w", err)
	}

	out := podCreateOutput{
		Namespace: ns,
		PodName:   podName,
		Owner:     deps.Cfg.Owner,
		Ticket:    in.TicketID,
	}

	return nil, out, nil
}

// handleRunCreate handles the netdrill_run_create tool invocation.
func handleRunCreate(ctx context.Context, deps *Deps, in runCreateInput) (*mcp.CallToolResult, podCreateOutput, error) {
	ns := resolveNamespace(deps, in.Namespace)
	podName := defaultPodName(in.PodName)

	cfg := podConfigFromCreateInput(ctx, deps, in.podCreateInput, ns, podName)

	if in.SameAs != "" {
		var err error

		ns, err = applyMCPPodSameAs(ctx, deps, in.podCreateInput, ns, &cfg)
		if err != nil {
			return nil, podCreateOutput{}, err
		}
	}

	if in.Secure {
		if err := k8s.ApplySecurePodConfig(&cfg); err != nil {
			return nil, podCreateOutput{}, err
		}
	}

	if len(in.Command) > 0 {
		cfg.Command = slices.Clone(in.Command)
	}

	opts := k8s.PodOptionsFromConfig(cfg)

	_, err := k8s.CreatePod(ctx, deps.Client, opts)
	if err != nil {
		return nil, podCreateOutput{}, fmt.Errorf("creating pod: %w", err)
	}

	out := podCreateOutput{
		Namespace: ns,
		PodName:   podName,
		Owner:     deps.Cfg.Owner,
		Ticket:    in.TicketID,
	}

	return nil, out, nil
}

// handlePodDelete handles the netdrill_pod_delete and netdrill_run_cleanup tool invocations.
func handlePodDelete(ctx context.Context, deps *Deps, in podNameInput) (*mcp.CallToolResult, any, error) {
	ns := resolveNamespace(deps, in.Namespace)
	podName := in.PodName

	if podName == "" {
		return nil, nil, errors.New("podName is required")
	}

	if _, err := deps.getAuthorizedPod(ctx, ns, podName, in.TicketID); err != nil {
		return nil, nil, err
	}

	if err := k8s.DeletePod(ctx, deps.Client, ns, podName); err != nil {
		return nil, nil, fmt.Errorf("deleting pod: %w", err)
	}

	return nil, map[string]string{"status": "deleted", "pod_name": podName, "namespace": ns}, nil
}

// handlePodWait handles the netdrill_pod_wait tool invocation.
func handlePodWait(ctx context.Context, deps *Deps, in podNameInput) (*mcp.CallToolResult, any, error) {
	ns := resolveNamespace(deps, in.Namespace)
	podName := in.PodName

	if podName == "" {
		return nil, nil, errors.New("podName is required")
	}

	if _, err := deps.getAuthorizedPod(ctx, ns, podName, in.TicketID); err != nil {
		return nil, nil, err
	}

	if err := k8s.WaitForPodReady(ctx, deps.Client, ns, podName); err != nil {
		return nil, nil, fmt.Errorf("waiting for pod: %w", err)
	}

	return nil, map[string]string{"status": "ready", "pod_name": podName, "namespace": ns}, nil
}

// handlePodExec handles the netdrill_pod_exec and netdrill_debug_exec tool invocations.
func handlePodExec(ctx context.Context, deps *Deps, in podExecInput) (*mcp.CallToolResult, podExecOutput, error) {
	ns := resolveNamespace(deps, in.Namespace)
	podName := in.PodName

	if podName == "" {
		return nil, podExecOutput{}, errors.New("podName is required")
	}

	if len(in.Command) == 0 {
		return nil, podExecOutput{}, errors.New("command is required")
	}

	container := in.ContainerName
	if container == "" {
		container = netdrill.ContainerNetdrill
	}

	if err := deps.Guard.ValidateContainer(container); err != nil {
		return nil, podExecOutput{}, err
	}

	if _, err := deps.getAuthorizedPod(ctx, ns, podName, in.TicketID); err != nil {
		return nil, podExecOutput{}, err
	}

	execCtx, cancel := context.WithTimeoutCause(ctx, deps.Cfg.ExecTimeout, errors.New("exec timed out"))
	defer cancel()

	result, err := k8s.ExecCommand(execCtx, deps.Client, deps.Config, ns, podName, container,
		slices.Clone(in.Command), deps.Guard.MaxOutput)
	if err != nil && result.ExitCode == 0 && result.Stdout == "" && result.Stderr == "" {
		return nil, podExecOutput{}, err
	}

	if deps.Cfg.MirrorExecToLogs {
		mirrorExecToContainerLog(ctx, deps, ns, podName, container, in.Command, result)
	}

	stdout, truncOut := deps.Guard.Truncate(result.Stdout)
	stderr, truncErr := deps.Guard.Truncate(result.Stderr)

	out := podExecOutput{
		Stdout:    stdout,
		Stderr:    stderr,
		ExitCode:  result.ExitCode,
		Truncated: truncOut || truncErr,
	}

	if err != nil {
		return nil, out, fmt.Errorf("exec failed (exit %d): %w", result.ExitCode, err)
	}

	return nil, out, nil
}

// handleDeploymentCreate handles the netdrill_deployment_create tool invocation.
func handleDeploymentCreate(
	ctx context.Context,
	deps *Deps,
	in deploymentCreateInput,
) (*mcp.CallToolResult, podCreateOutput, error) {
	ns := resolveNamespace(deps, in.Namespace)
	name := defaultPodName(in.Name)
	replicas := int32(1)

	if in.Replicas != nil {
		replicas = *in.Replicas
	}

	cfg := netdrill.DeploymentConfig{
		PodConfig: netdrill.PodConfig{
			Namespace:       ns,
			PodName:         name,
			Image:           deps.resolveImage(ctx),
			ImagePullPolicy: deps.Cfg.ImagePullPolicy,
			Owner:           deps.Cfg.Owner,
			Ticket:          in.TicketID,
			NodeSelector:    maps.Clone(in.NodeSelector),
			ServiceAccount:  in.ServiceAccount,
			EnvVars:         maps.Clone(in.Env),
			Ports:           slices.Clone(in.Ports),
			HostNetwork:     in.HostNetwork,
		},
		AppLabel:      name,
		Replicas:      &replicas,
		Labels:        maps.Clone(in.Labels),
		CPURequest:    in.CPURequest,
		MemoryRequest: in.MemoryRequest,
		CPULimit:      in.CPULimit,
		MemoryLimit:   in.MemoryLimit,
	}

	if in.SameAs != "" {
		var err error

		ns, err = applyMCPDeploymentSameAs(ctx, deps, in, ns, &cfg)
		if err != nil {
			return nil, podCreateOutput{}, err
		}
	}

	if in.Secure {
		if err := k8s.ApplySecureDeploymentConfig(&cfg); err != nil {
			return nil, podCreateOutput{}, err
		}
	}

	opts := k8s.DeploymentOptionsFromConfig(cfg)

	_, err := k8s.CreateDeployment(ctx, deps.Client, opts)
	if err != nil {
		return nil, podCreateOutput{}, fmt.Errorf("creating deployment: %w", err)
	}

	out := podCreateOutput{
		Namespace: ns,
		PodName:   name,
		Owner:     deps.Cfg.Owner,
		Ticket:    in.TicketID,
	}

	return nil, out, nil
}

func applyMCPPodSameAs(
	ctx context.Context,
	deps *Deps,
	in podCreateInput,
	ns string,
	cfg *netdrill.PodConfig,
) (string, error) {
	target, err := k8s.ParseSameAsTarget(in.SameAs, "pod", ns)
	if err != nil {
		return ns, fmt.Errorf("parsing sameAs: %w", err)
	}

	if in.Namespace == "" && target.Namespace != "" {
		ns = target.Namespace
		cfg.Namespace = target.Namespace
	}

	workload, err := k8s.FetchSameAsWorkload(ctx, deps.Client, target)
	if err != nil {
		return ns, fmt.Errorf("fetching sameAs workload: %w", err)
	}

	overrides := k8s.SameAsOverrides{
		HasServiceAccount: in.ServiceAccount != "",
		HasHostNetwork:    in.HostNetwork,
		HasNodeSelector:   len(in.NodeSelector) > 0,
		HasPorts:          len(in.Ports) > 0,
		HasEnv:            len(in.Env) > 0,
		HasLabels:         len(in.Labels) > 0,
		HasCPURequest:     in.CPURequest != "",
		HasMemoryRequest:  in.MemoryRequest != "",
		HasCPULimit:       in.CPULimit != "",
		HasMemoryLimit:    in.MemoryLimit != "",
	}

	if err := k8s.ApplySameAsWorkload(workload, in.SameAsContainer, overrides, cfg); err != nil {
		return ns, fmt.Errorf("applying sameAs: %w", err)
	}

	return ns, nil
}

func applyMCPDeploymentSameAs(
	ctx context.Context,
	deps *Deps,
	in deploymentCreateInput,
	ns string,
	cfg *netdrill.DeploymentConfig,
) (string, error) {
	target, err := k8s.ParseSameAsTarget(in.SameAs, "deployment", ns)
	if err != nil {
		return ns, fmt.Errorf("parsing sameAs: %w", err)
	}

	if in.Namespace == "" && target.Namespace != "" {
		ns = target.Namespace
		cfg.Namespace = target.Namespace
		cfg.PodConfig.Namespace = target.Namespace
	}

	workload, err := k8s.FetchSameAsWorkload(ctx, deps.Client, target)
	if err != nil {
		return ns, fmt.Errorf("fetching sameAs workload: %w", err)
	}

	overrides := k8s.SameAsOverrides{
		HasServiceAccount: in.ServiceAccount != "",
		HasHostNetwork:    in.HostNetwork,
		HasNodeSelector:   len(in.NodeSelector) > 0,
		HasPorts:          len(in.Ports) > 0,
		HasEnv:            len(in.Env) > 0,
		HasLabels:         len(in.Labels) > 0,
		HasCPURequest:     in.CPURequest != "",
		HasMemoryRequest:  in.MemoryRequest != "",
		HasCPULimit:       in.CPULimit != "",
		HasMemoryLimit:    in.MemoryLimit != "",
		HasReplicas:       in.Replicas != nil,
	}

	if overrides.HasLabels && len(cfg.PodConfig.Labels) == 0 && len(cfg.Labels) > 0 {
		cfg.PodConfig.Labels = maps.Clone(cfg.Labels)
	}

	if err := k8s.ApplySameAsWorkload(workload, in.SameAsContainer, overrides, &cfg.PodConfig); err != nil {
		return ns, fmt.Errorf("applying sameAs: %w", err)
	}

	k8s.SyncDeploymentFromPodConfig(workload, overrides, cfg)

	return ns, nil
}

// handleDeploymentDelete handles the netdrill_deployment_delete tool invocation.
func handleDeploymentDelete(ctx context.Context, deps *Deps, in deploymentNameInput) (*mcp.CallToolResult, any, error) {
	ns := resolveNamespace(deps, in.Namespace)
	name := in.Name

	if name == "" {
		return nil, nil, errors.New("name is required")
	}

	dep, err := deps.Client.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("getting deployment: %w", err)
	}

	if err := deps.Guard.AuthorizeDeployment(dep, in.TicketID); err != nil {
		return nil, nil, err
	}

	if err := k8s.DeleteDeployment(ctx, deps.Client, ns, name); err != nil {
		return nil, nil, fmt.Errorf("deleting deployment: %w", err)
	}

	return nil, map[string]string{"status": "deleted", "name": name, "namespace": ns}, nil
}

// handleDebugAdd handles the netdrill_debug_add tool invocation.
func handleDebugAdd(ctx context.Context, deps *Deps, in debugAddInput) (*mcp.CallToolResult, any, error) {
	ns := resolveNamespace(deps, in.Namespace)
	podName := in.PodName

	if podName == "" {
		return nil, nil, errors.New("podName is required")
	}

	img := deps.resolveImage(ctx)

	if _, err := deps.getAuthorizedPod(ctx, ns, podName, in.TicketID); err != nil {
		return nil, nil, err
	}

	opts := k8s.EphemeralOptions{
		Namespace:       ns,
		PodName:         podName,
		ContainerName:   netdrill.ContainerDebug,
		Image:           img,
		ImagePullPolicy: deps.Cfg.ImagePullPolicy,
		TargetProcess:   in.TargetContainer,
	}

	if err := k8s.AddEphemeralContainer(ctx, deps.Client, opts); err != nil {
		return nil, nil, fmt.Errorf("adding ephemeral container: %w", err)
	}

	if err := k8s.WaitForEphemeralContainerReady(ctx, deps.Client, ns, podName, netdrill.ContainerDebug); err != nil {
		return nil, nil, fmt.Errorf("waiting for ephemeral container: %w", err)
	}

	return nil, map[string]string{
		"status":         "ready",
		"pod_name":       podName,
		"namespace":      ns,
		"container_name": netdrill.ContainerDebug,
	}, nil
}

// handleListPods handles the netdrill_list_managed_pods tool invocation.
func handleListPods(ctx context.Context, deps *Deps, in listPodsInput) (*mcp.CallToolResult, listPodsOutput, error) {
	ns := resolveNamespace(deps, in.Namespace)

	labelSet := labels.Set{
		netdrill.LabelManaged: netdrill.LabelManagedValue,
	}

	if deps.Cfg.Owner != "" && !deps.Guard.AllowAnyPod {
		labelSet[netdrill.LabelOwner] = deps.Cfg.Owner
	}

	if in.TicketID != "" {
		labelSet[netdrill.LabelTicket] = in.TicketID
	}

	pods, err := deps.Client.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{
		LabelSelector: labelSet.AsSelector().String(),
	})
	if err != nil {
		return nil, listPodsOutput{}, fmt.Errorf("listing pods: %w", err)
	}

	out := listPodsOutput{Pods: make([]listPodEntry, 0, len(pods.Items))}
	for i := range pods.Items {
		p := &pods.Items[i]
		out.Pods = append(out.Pods, listPodEntry{
			Name:      p.Name,
			Owner:     p.Labels[netdrill.LabelOwner],
			Ticket:    p.Labels[netdrill.LabelTicket],
			Phase:     string(p.Status.Phase),
			Namespace: p.Namespace,
		})
	}

	return nil, out, nil
}
