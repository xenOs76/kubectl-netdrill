package mcp

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xenos76/kubectl-netdrill/internal/k8s"
	"github.com/xenos76/kubectl-netdrill/internal/netdrill"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
)

func testDeps(client kubernetes.Interface) *Deps {
	return &Deps{
		Client: client,
		Config: &rest.Config{},
		Cfg: Config{
			Image:            "ghcr.io/xenos76/netdrill:latest",
			DefaultNamespace: "default",
			Owner:            "alice",
			ExecTimeout:      5 * time.Second,
			MaxOutputBytes:   1024,
		},
		Guard: Guard{
			Owner:     "alice",
			MaxOutput: 1024,
		},
	}
}

func authorizedPod(name, owner, ticket string) *corev1.Pod {
	labels := netdrill.PodLabels(owner, ticket)

	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "default",
			Labels:    labels,
		},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
}

func TestResolveNamespace(t *testing.T) {
	t.Parallel()

	deps := testDeps(fake.NewSimpleClientset())
	assert.Equal(t, "default", resolveNamespace(deps, ""))
	assert.Equal(t, "other", resolveNamespace(deps, "other"))
}

func TestDefaultPodName(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "netdrill", defaultPodName(""))
	assert.Equal(t, "custom", defaultPodName("custom"))
}

func TestHandlePodCreate(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	deps := testDeps(fake.NewSimpleClientset())

	_, out, err := handlePodCreate(ctx, deps, podCreateInput{
		namespaceInput: namespaceInput{TicketID: "INC-1"},
		PodName:        "my-pod",
	})
	require.NoError(t, err)
	assert.Equal(t, "default", out.Namespace)
	assert.Equal(t, "my-pod", out.PodName)
	assert.Equal(t, "alice", out.Owner)
	assert.Equal(t, "INC-1", out.Ticket)

	pod, err := deps.Client.CoreV1().Pods("default").Get(ctx, "my-pod", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, "alice", pod.Labels[netdrill.LabelOwner])
	assert.Equal(t, "INC-1", pod.Labels[netdrill.LabelTicket])
}

func TestHandlePodCreate_NodeSelector(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	deps := testDeps(fake.NewSimpleClientset())

	_, _, err := handlePodCreate(ctx, deps, podCreateInput{
		PodName: "on-flux",
		NodeSelector: map[string]string{
			"kubernetes.io/hostname": "flux",
		},
	})
	require.NoError(t, err)

	pod, err := deps.Client.CoreV1().Pods("default").Get(ctx, "on-flux", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"kubernetes.io/hostname": "flux"}, pod.Spec.NodeSelector)
}

func TestHandlePodCreate_ParityFields(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	deps := testDeps(fake.NewSimpleClientset())

	_, _, err := handlePodCreate(ctx, deps, podCreateInput{
		PodName:        "parity-pod",
		ServiceAccount: "aws-client",
		Env:            map[string]string{"AWS_REGION": "eu-central-1", "DEBUG": "true"},
		Ports:          []int32{80, 443},
		HostNetwork:    true,
		NodeSelector: map[string]string{
			"kubernetes.io/hostname": "flux",
		},
	})
	require.NoError(t, err)

	pod, err := deps.Client.CoreV1().Pods("default").Get(ctx, "parity-pod", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, "aws-client", pod.Spec.ServiceAccountName)
	assert.True(t, pod.Spec.HostNetwork)
	assert.Equal(t, map[string]string{"kubernetes.io/hostname": "flux"}, pod.Spec.NodeSelector)
	require.Len(t, pod.Spec.Containers[0].Ports, 2)
	assert.Equal(t, int32(80), pod.Spec.Containers[0].Ports[0].ContainerPort)
	assert.Equal(t, int32(443), pod.Spec.Containers[0].Ports[1].ContainerPort)

	env := map[string]string{}
	for _, e := range pod.Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}

	assert.Equal(t, "eu-central-1", env["AWS_REGION"])
	assert.Equal(t, "true", env["DEBUG"])
}

func TestHandlePodCreate_Labels(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	deps := testDeps(fake.NewSimpleClientset())

	_, _, err := handlePodCreate(ctx, deps, podCreateInput{
		PodName: "labeled-pod",
		Labels: map[string]string{
			"env":  "production",
			"tier": "tools",
		},
	})
	require.NoError(t, err)

	pod, err := deps.Client.CoreV1().Pods("default").Get(ctx, "labeled-pod", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, "production", pod.Labels["env"])
	assert.Equal(t, "tools", pod.Labels["tier"])
	assert.Equal(t, netdrill.LabelAppValue, pod.Labels[netdrill.LabelApp])
	assert.Equal(t, netdrill.LabelManagedValue, pod.Labels[netdrill.LabelManaged])
}

func TestHandleRunCreate_NodeSelector(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	deps := testDeps(fake.NewSimpleClientset())

	_, _, err := handleRunCreate(ctx, deps, runCreateInput{
		podCreateInput: podCreateInput{
			PodName: "run-flux",
			NodeSelector: map[string]string{
				"kubernetes.io/hostname": "flux",
			},
		},
		Command: []string{"true"},
	})
	require.NoError(t, err)

	pod, err := deps.Client.CoreV1().Pods("default").Get(ctx, "run-flux", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"kubernetes.io/hostname": "flux"}, pod.Spec.NodeSelector)
	assert.Equal(t, []string{"true"}, pod.Spec.Containers[0].Command)
}

func TestHandleDeploymentCreate_NodeSelector(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	deps := testDeps(fake.NewSimpleClientset())

	_, out, err := handleDeploymentCreate(ctx, deps, deploymentCreateInput{
		Name: "dep-flux",
		NodeSelector: map[string]string{
			"kubernetes.io/hostname": "flux",
		},
	})
	require.NoError(t, err)
	assert.Equal(t, "dep-flux", out.PodName)

	dep, err := deps.Client.AppsV1().Deployments("default").Get(ctx, "dep-flux", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"kubernetes.io/hostname": "flux"}, dep.Spec.Template.Spec.NodeSelector)
}

func TestHandleDeploymentCreate_ParityFields(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	deps := testDeps(fake.NewSimpleClientset())
	replicas := int32(3)

	_, _, err := handleDeploymentCreate(ctx, deps, deploymentCreateInput{
		Name:           "dep-parity",
		ServiceAccount: "aws-client",
		Env:            map[string]string{"DEBUG": "1"},
		Ports:          []int32{8080},
		HostNetwork:    true,
		Replicas:       &replicas,
		Labels:         map[string]string{"team": "network"},
		CPURequest:     "100m",
		MemoryRequest:  "128Mi",
		CPULimit:       "200m",
		MemoryLimit:    "256Mi",
		NodeSelector: map[string]string{
			"kubernetes.io/hostname": "flux",
		},
	})
	require.NoError(t, err)

	dep, err := deps.Client.AppsV1().Deployments("default").Get(ctx, "dep-parity", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, int32(3), *dep.Spec.Replicas)
	assert.Equal(t, "aws-client", dep.Spec.Template.Spec.ServiceAccountName)
	assert.True(t, dep.Spec.Template.Spec.HostNetwork)
	assert.Equal(t, "network", dep.Labels["team"])
	assert.Equal(t, map[string]string{"kubernetes.io/hostname": "flux"}, dep.Spec.Template.Spec.NodeSelector)
	assert.Equal(t, "100m", dep.Spec.Template.Spec.Containers[0].Resources.Requests.Cpu().String())
	assert.Equal(t, "128Mi", dep.Spec.Template.Spec.Containers[0].Resources.Requests.Memory().String())
	assert.Equal(t, "200m", dep.Spec.Template.Spec.Containers[0].Resources.Limits.Cpu().String())
	assert.Equal(t, "256Mi", dep.Spec.Template.Spec.Containers[0].Resources.Limits.Memory().String())
	require.Len(t, dep.Spec.Template.Spec.Containers[0].Ports, 1)
	assert.Equal(t, int32(8080), dep.Spec.Template.Spec.Containers[0].Ports[0].ContainerPort)
}

func TestHandlePodDelete(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	pod := authorizedPod("del-me", "alice", "")
	client := fake.NewSimpleClientset(pod)
	deps := testDeps(client)

	_, _, err := handlePodDelete(ctx, deps, podNameInput{PodName: "del-me"})
	require.NoError(t, err)

	_, err = client.CoreV1().Pods("default").Get(ctx, "del-me", metav1.GetOptions{})
	require.Error(t, err)
}

func TestHandlePodDelete_EmptyName(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	_, _, err := handlePodDelete(ctx, testDeps(fake.NewSimpleClientset()), podNameInput{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "podName")
}

func TestHandlePodDelete_OwnerMismatch(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	pod := authorizedPod("bob-pod", "bob", "")
	deps := testDeps(fake.NewSimpleClientset(pod))

	_, _, err := handlePodDelete(ctx, deps, podNameInput{PodName: "bob-pod"})
	require.Error(t, err)
}

func TestHandlePodWait(t *testing.T) {
	ctx := t.Context()
	pod := authorizedPod("wait-me", "alice", "")
	deps := testDeps(fake.NewSimpleClientset(pod))

	k8s.LockTestHooks()

	orig := k8s.WaitForPodReady
	k8s.WaitForPodReady = func(context.Context, kubernetes.Interface, string, string) error {
		return nil
	}

	k8s.UnlockTestHooks()

	t.Cleanup(func() {
		k8s.LockTestHooks()

		k8s.WaitForPodReady = orig

		k8s.UnlockTestHooks()
	})

	_, _, err := handlePodWait(ctx, deps, podNameInput{PodName: "wait-me"})
	require.NoError(t, err)
}

func TestHandlePodExec(t *testing.T) {
	ctx := t.Context()
	pod := authorizedPod("exec-me", "alice", "")
	deps := testDeps(fake.NewSimpleClientset(pod))

	k8s.LockTestHooks()

	origURL := k8s.ExecURLGetter
	origExec := k8s.SPDYExecutorCreator
	k8s.ExecURLGetter = func(_ kubernetes.Interface, _, _, _ string, _ []string) (*url.URL, error) {
		return &url.URL{}, nil
	}
	k8s.SPDYExecutorCreator = func(_ *rest.Config, _ string, _ *url.URL) (remotecommand.Executor, error) {
		return &mockMCPExecExecutor{stdout: []byte("ok\n")}, nil
	}

	k8s.UnlockTestHooks()

	t.Cleanup(func() {
		k8s.LockTestHooks()

		k8s.ExecURLGetter = origURL
		k8s.SPDYExecutorCreator = origExec

		k8s.UnlockTestHooks()
	})

	_, out, err := handlePodExec(ctx, deps, podExecInput{
		podNameInput: podNameInput{PodName: "exec-me"},
		Command:      []string{"echo", "hi"},
	})
	require.NoError(t, err)
	assert.Equal(t, "ok\n", out.Stdout)
	assert.Equal(t, 0, out.ExitCode)
}

func TestHandlePodExec_TicketRequired(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	pod := authorizedPod("t-pod", "alice", "INC-1")
	deps := testDeps(fake.NewSimpleClientset(pod))

	_, _, err := handlePodExec(ctx, deps, podExecInput{
		podNameInput: podNameInput{PodName: "t-pod"},
		Command:      []string{"true"},
	})
	require.Error(t, err)
}

func TestHandleRunCreate_WithCommand(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	deps := testDeps(fake.NewSimpleClientset())

	_, out, err := handleRunCreate(ctx, deps, runCreateInput{
		podCreateInput: podCreateInput{PodName: "run-once"},
		Command:        []string{"dig", "example.com"},
	})
	require.NoError(t, err)
	assert.Equal(t, "run-once", out.PodName)

	pod, err := deps.Client.CoreV1().Pods("default").Get(ctx, "run-once", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{"dig", "example.com"}, pod.Spec.Containers[0].Command)
}

func TestHandleListPods(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	p1 := authorizedPod("p1", "alice", "T1")
	p2 := authorizedPod("p2", "alice", "")
	p3 := authorizedPod("p3", "bob", "")
	deps := testDeps(fake.NewSimpleClientset(p1, p2, p3))

	_, out, err := handleListPods(ctx, deps, listPodsInput{})
	require.NoError(t, err)
	require.Len(t, out.Pods, 2)

	_, outFiltered, err := handleListPods(ctx, deps, listPodsInput{
		namespaceInput: namespaceInput{TicketID: "T1"},
	})
	require.NoError(t, err)
	require.Len(t, outFiltered.Pods, 1)
	assert.Equal(t, "p1", outFiltered.Pods[0].Name)
}

func TestHandleDeploymentCreateAndDelete(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	client := fake.NewSimpleClientset()
	deps := testDeps(client)

	_, out, err := handleDeploymentCreate(ctx, deps, deploymentCreateInput{Name: "dep1"})
	require.NoError(t, err)
	assert.Equal(t, "dep1", out.PodName)

	dep, err := client.AppsV1().Deployments("default").Get(ctx, "dep1", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, "alice", dep.Labels[netdrill.LabelOwner])

	_, _, err = handleDeploymentDelete(ctx, deps, deploymentNameInput{Name: "dep1"})
	require.NoError(t, err)

	_, err = client.AppsV1().Deployments("default").Get(ctx, "dep1", metav1.GetOptions{})
	require.Error(t, err)
}

func TestHandleDeploymentDelete_EmptyName(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	_, _, err := handleDeploymentDelete(ctx, testDeps(fake.NewSimpleClientset()), deploymentNameInput{})
	require.Error(t, err)
}

func TestHandleDebugAdd_EmptyPodName(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	_, _, err := handleDebugAdd(ctx, testDeps(fake.NewSimpleClientset()), debugAddInput{})
	require.Error(t, err)
}

func TestHandleDebugAdd_Forbidden(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "unmanaged",
			Namespace: "default",
			Labels:    map[string]string{"app": "other"},
		},
	}
	deps := testDeps(fake.NewSimpleClientset(pod))

	_, _, err := handleDebugAdd(ctx, deps, debugAddInput{podNameInput: podNameInput{PodName: "unmanaged"}})
	require.Error(t, err)
	require.ErrorIs(t, err, ErrForbidden)
}

func TestGetAuthorizedPod_NotFound(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	deps := testDeps(fake.NewSimpleClientset())

	_, err := deps.getAuthorizedPod(ctx, "default", "missing", "")
	require.Error(t, err)
}

func TestRegisterToolsDoesNotPanic(t *testing.T) {
	t.Parallel()

	srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "v0"}, nil)

	require.NotPanics(t, func() {
		registerTools(srv, testDeps(fake.NewSimpleClientset()))
	})
}

type mockMCPExecExecutor struct {
	stdout []byte
	stderr []byte
	err    error
}

func (m *mockMCPExecExecutor) Stream(opts remotecommand.StreamOptions) error {
	return m.write(opts)
}

func (m *mockMCPExecExecutor) StreamWithContext(_ context.Context, opts remotecommand.StreamOptions) error {
	return m.write(opts)
}

func (m *mockMCPExecExecutor) write(opts remotecommand.StreamOptions) error {
	if opts.Stdout != nil && len(m.stdout) > 0 {
		_, _ = opts.Stdout.Write(m.stdout)
	}

	if opts.Stderr != nil && len(m.stderr) > 0 {
		_, _ = opts.Stderr.Write(m.stderr)
	}

	return m.err
}

func TestHandlePodCreate_SameAs(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	fakeClient := fake.NewSimpleClientset(
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "source-pod",
				Namespace: "default",
				Labels:    map[string]string{"env": "staging"},
			},
			Spec: corev1.PodSpec{
				ServiceAccountName: "source-sa",
				NodeSelector:       map[string]string{"kubernetes.io/os": "linux"},
				Containers: []corev1.Container{
					{
						Name:  "web",
						Ports: []corev1.ContainerPort{{ContainerPort: 8080}},
						Env:   []corev1.EnvVar{{Name: "SOURCE_ENV", Value: "active"}},
					},
				},
			},
		},
	)

	deps := testDeps(fakeClient)

	// Create with sameAs and an override on ServiceAccount
	_, _, err := handlePodCreate(ctx, deps, podCreateInput{
		PodName:        "cloned-pod",
		SameAs:         "source-pod",
		ServiceAccount: "custom-sa", // override
	})
	require.NoError(t, err)

	pod, err := deps.Client.CoreV1().Pods("default").Get(ctx, "cloned-pod", metav1.GetOptions{})
	require.NoError(t, err)

	// Not inherited to prevent Service selector matching
	assert.NotContains(t, pod.Labels, "env")
	assert.Equal(t, map[string]string{"kubernetes.io/os": "linux"}, pod.Spec.NodeSelector)
	assert.Equal(t, int32(8080), pod.Spec.Containers[0].Ports[0].ContainerPort)
	assert.Equal(t, "SOURCE_ENV", pod.Spec.Containers[0].Env[0].Name)
	// Overridden
	assert.Equal(t, "custom-sa", pod.Spec.ServiceAccountName)
	// Retains netdrill image
	assert.Equal(t, deps.Cfg.Image, pod.Spec.Containers[0].Image)
}

func TestHandleDeploymentCreate_SameAs(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	replicas := int32(3)
	fakeClient := fake.NewSimpleClientset(
		&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "source-deploy",
				Namespace: "default",
			},
			Spec: appsv1.DeploymentSpec{
				Replicas: &replicas,
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{"tier": "api"},
					},
					Spec: corev1.PodSpec{
						ServiceAccountName: "api-sa",
						Containers: []corev1.Container{
							{
								Name:  "server",
								Ports: []corev1.ContainerPort{{ContainerPort: 9000}},
							},
						},
					},
				},
			},
		},
	)

	deps := testDeps(fakeClient)

	_, _, err := handleDeploymentCreate(ctx, deps, deploymentCreateInput{
		Name:   "cloned-deploy",
		SameAs: "source-deploy",
	})
	require.NoError(t, err)

	deploy, err := deps.Client.AppsV1().Deployments("default").Get(ctx, "cloned-deploy", metav1.GetOptions{})
	require.NoError(t, err)

	assert.Equal(t, int32(3), *deploy.Spec.Replicas)
	assert.Equal(t, "api-sa", deploy.Spec.Template.Spec.ServiceAccountName)
	assert.Equal(t, int32(9000), deploy.Spec.Template.Spec.Containers[0].Ports[0].ContainerPort)
	assert.Equal(t, deps.Cfg.Image, deploy.Spec.Template.Spec.Containers[0].Image)
}

func TestHandleRunCreate_SameAs(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	fakeClient := fake.NewSimpleClientset(
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "source-run-pod",
				Namespace: "default",
				Labels:    map[string]string{"env": "staging"},
			},
			Spec: corev1.PodSpec{
				ServiceAccountName: "source-sa",
				Containers: []corev1.Container{
					{
						Name:  "web",
						Ports: []corev1.ContainerPort{{ContainerPort: 8080}},
					},
				},
			},
		},
	)

	deps := testDeps(fakeClient)

	_, out, err := handleRunCreate(ctx, deps, runCreateInput{
		podCreateInput: podCreateInput{
			PodName: "cloned-run-pod",
			SameAs:  "source-run-pod",
		},
		Command: []string{"echo", "hello"},
	})
	require.NoError(t, err)
	assert.Equal(t, "default", out.Namespace)
	assert.Equal(t, "cloned-run-pod", out.PodName)

	pod, err := deps.Client.CoreV1().Pods("default").Get(ctx, "cloned-run-pod", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, "source-sa", pod.Spec.ServiceAccountName)
	assert.Equal(t, int32(8080), pod.Spec.Containers[0].Ports[0].ContainerPort)
	assert.Equal(t, []string{"echo", "hello"}, pod.Spec.Containers[0].Command)
}

func TestHandleDeploymentCreate_SameAs_WithLabels(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	fakeClient := fake.NewSimpleClientset(
		&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "source-deploy",
				Namespace: "default",
			},
			Spec: appsv1.DeploymentSpec{
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{"tier": "api", "team": "backend"},
					},
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{
							{Name: "server"},
						},
					},
				},
			},
		},
	)

	deps := testDeps(fakeClient)

	_, _, err := handleDeploymentCreate(ctx, deps, deploymentCreateInput{
		Name:   "cloned-deploy-labels",
		SameAs: "source-deploy",
		Labels: map[string]string{"env": "custom", "tier": "override"},
	})
	require.NoError(t, err)

	deploy, err := deps.Client.AppsV1().Deployments("default").Get(ctx, "cloned-deploy-labels", metav1.GetOptions{})
	require.NoError(t, err)

	assert.Equal(t, "custom", deploy.Labels["env"])
	assert.Equal(t, "override", deploy.Labels["tier"])
	assert.NotContains(t, deploy.Labels, "team")
}

func TestHandleRunCreate_Secure(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	t.Run("secure=true hardens pod", func(t *testing.T) {
		t.Parallel()

		deps := testDeps(fake.NewSimpleClientset())

		_, _, err := handleRunCreate(ctx, deps, runCreateInput{
			podCreateInput: podCreateInput{
				PodName: "secure-run",
				Secure:  true,
			},
			Command: []string{"echo", "ok"},
		})
		require.NoError(t, err)

		pod, err := deps.Client.CoreV1().Pods("default").Get(ctx, "secure-run", metav1.GetOptions{})
		require.NoError(t, err)
		require.NotNil(t, pod.Spec.SecurityContext)
		require.NotNil(t, pod.Spec.SecurityContext.RunAsNonRoot)
		assert.True(t, *pod.Spec.SecurityContext.RunAsNonRoot)

		csc := pod.Spec.Containers[0].SecurityContext
		require.NotNil(t, csc)
		require.NotNil(t, csc.AllowPrivilegeEscalation)
		assert.False(t, *csc.AllowPrivilegeEscalation)
		require.NotNil(t, csc.ReadOnlyRootFilesystem)
		assert.True(t, *csc.ReadOnlyRootFilesystem)
		assert.Equal(t, []string{"echo", "ok"}, pod.Spec.Containers[0].Command)
	})

	t.Run("secure=true rejects hostNetwork", func(t *testing.T) {
		t.Parallel()

		deps := testDeps(fake.NewSimpleClientset())

		_, _, err := handleRunCreate(ctx, deps, runCreateInput{
			podCreateInput: podCreateInput{
				PodName:     "secure-hostnet-run",
				Secure:      true,
				HostNetwork: true,
			},
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "host-network")
	})

	t.Run("secure=false leaves configuration unchanged", func(t *testing.T) {
		t.Parallel()

		deps := testDeps(fake.NewSimpleClientset())

		_, _, err := handleRunCreate(ctx, deps, runCreateInput{
			podCreateInput: podCreateInput{
				PodName:     "unsecured-run",
				Secure:      false,
				HostNetwork: true,
			},
		})
		require.NoError(t, err)

		pod, err := deps.Client.CoreV1().Pods("default").Get(ctx, "unsecured-run", metav1.GetOptions{})
		require.NoError(t, err)
		assert.True(t, pod.Spec.HostNetwork)
		assert.Nil(t, pod.Spec.SecurityContext)
		assert.Nil(t, pod.Spec.Containers[0].SecurityContext)
	})
}

func TestDeps_ResolveImageOverride(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	deps := testDeps(fake.NewSimpleClientset())
	deps.ResolveImage = func(context.Context) string {
		return "ghcr.io/xenos76/netdrill:v0.3.1"
	}

	_, _, err := handlePodCreate(ctx, deps, podCreateInput{PodName: "refreshed-pod"})
	require.NoError(t, err)

	pod, err := deps.Client.CoreV1().Pods("default").Get(ctx, "refreshed-pod", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, "ghcr.io/xenos76/netdrill:v0.3.1", pod.Spec.Containers[0].Image)

	_, _, err = handleDeploymentCreate(ctx, deps, deploymentCreateInput{Name: "refreshed-deploy"})
	require.NoError(t, err)

	deploy, err := deps.Client.AppsV1().Deployments("default").Get(ctx, "refreshed-deploy", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, "ghcr.io/xenos76/netdrill:v0.3.1", deploy.Spec.Template.Spec.Containers[0].Image)
}
