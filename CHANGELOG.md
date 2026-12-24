# Changelog

## 0.3.3 (2026-12-23)

### Fix

    paginate OCI /v2/<repo>/tags/list responses via RFC 8288 Link headers (with same-origin check, 401 token refresh, and max-page guard) so :latest resolution sees releases past the 100-tag boundary
    refresh :latest image resolution and Cosign verification in MCP server on a 10-minute TTL instead of freezing the startup digest

### CI

    add pre-release snapshot, Linux package, Krew, and macOS arm64 smoke tests to release workflow

## 0.3.2 (2026-12-16)

### Fix

    update golang.org/x/net to v0.64.0 (and golang.org/x/crypto to v0.60.0) to resolve CVE-2026-97044 and CVE-2026-97047

### CI

    bump Go version to 1.27.5

## 0.3.1 (2026-11-26)

### Feat

    add --secure flag to run, pod, and deployment commands (with MCP parity) to enforce Kubernetes Restricted Pod Security Standards and hardening defaults
    suggest /bin/bash --rcfile /etc/bashrc_local when attaching to --secure pods

### Fix

    mount writable emptyDir volumes at /tmp and /root and export SECURE=true and HOME=/root under --secure
    harden cloned security contexts (privileged, runAsUser=0, seccomp, sysctls, AppArmor, SELinux), avoid non-emptyDir volume collisions, and pair CPU/memory resource defaults
    apply --secure hardening in MCP netdrill_run_create and preserve image entrypoint/empty args in run command

## 0.3.0 (2026-11-25)

### Feat

    add Cosign image signature verification (--verify default true, --cosign-key, --cosign-identity, --cosign-oidc-issuer) with GitHub Actions OIDC defaults and shell completions
    add --image-pull-policy persistent flag (Always, IfNotPresent, Never; default IfNotPresent) with autocompletion
    add --dry-run (none|client) and -o/--output (yaml|json) persistent flags to preview rendered Kubernetes manifests
    add dynamic shell completion for --node-selector flag across pod, deployment, and run commands
    add dynamic shell completion for --service-account flag across pod and deployment commands
    add dynamic shell completion for --namespace (-n) persistent flag across all commands
    add static shell completion with sample values and units for replicas, cpu, memory, port, and labels flags
    add native kubectl plugin autocompletion via kubectl_complete-netdrill executable

### Fix

    upgrade bash completion to V2 to resolve token repetition on flags containing '='
    stop node-selector autocompletion on comma to prevent shell Readline recursion
    add missing dist/kubectl-netdrill alias wrapper to fish completion

### Docs

    clarify that node-selector, labels, env, and port flags can be specified multiple times
    fix code span formatting for port and env in options tables

### CI

    bump Go version to 1.27.4 in codeChecks workflow
    bump Go version to 1.27.2 in codeChecks workflow
    update golang.org/x/net to v0.60.0

### Refactor

    extract flag completion and node label aggregation into dedicated internal/cmd/flag_completion.go

## 0.2.6 (2026-09-28)

### Feat

    add labels option to pod command and MCP create tools

### Fix

    initialize Labels as writable map on reset to prevent panic on subsequent executions
    strip reserved owner/ticket labels when absent from standard protected labels

## 0.2.5 (2026-07-23)

### CI

    update golang.org/x/net to v0.58.0

## 0.2.4 (2026-07-22)

### CI

    switch to Go 1.26.7

## 0.2.3 (2026-07-23)

### Feat

    improve kubectl plugin's feature coverage in MCP

## 0.2.2 (2026-07-22)

### CI

    Update Go version to 1.26.5

## 0.2.1 (2026-06-06)

### Feat

    Added --resolve-image flag to auto-resolve container :latest to semver-tagged releases
    Added MCP resource netdrill://container-tools with prompts for AWS creds, HTTPS/TLS checks, and network diagnostics

### Documentation

    Updated README with MCP configuration, image resolution behavior, and new MCP resources
    Added container-tools guide with bundled CLI utilities and usage examples

### Tests

    Added unit tests covering image resolution and MCP container-tools registration

### Chores / Dependencies

    Declared semver library as a direct dependency

### Refactor

    Minor internal label/env handling improvements

## 0.2.0 (2026-05-31)

### New Features

    Added MCP (Model Context Protocol) server support with kubectl netdrill mcp command for AI/LLM integration.
    Added pod command execution capability with stdout/stderr capture and exit code reporting.
    Added deployment management operations.
    Added bash completion support for new MCP command.

### Documentation

    Expanded README with comprehensive MCP usage guide, configuration examples, and security guardrails.

### Chores

    Updated dependencies to include MCP SDK support.
    Updated .gitignore to exclude vendor directory.

## 0.1.9 (2026-05-30)

### Chore

    Update Go dependencies

## 0.1.8 (2026-05-29)

### Fix

    Trigger new release for fix version number detection at build time

## 0.1.7 (2026-05-12)

    New Features

        Automatic AWS EKS token support for Pods and Deployments when AWS identity env vars are present, injecting a projected service-account token and mount so IAM roles can be assumed.

    Tests

        Added unit tests validating EKS token volume and mount wiring for Pods and Deployments.

    Chores

        Adjusted a dependency declaration to indirect.

## 0.1.6 (2026-04-30)

    Refactor

        move code to internal folder

## 0.1.5 (2026-04-24)

    New Features

        Added shell completion support for bash, zsh, fish and a CLI command to emit them.
        Added generated man page documentation for the CLI; manpages included in releases.

    Chores

        Release pipeline updated to build and package completions and manpages across targets.
        CI/workflow added for code checks and automated releases.
        Added dependency to support manpage generation.

## 0.1.4 (2026-04-23)

    New Features

        Added deployment subcommand to create persistent troubleshooting deployments with configurable replicas, resource limits, and labels.
        Added global flags (--service-account, --port, --env, --host-network) for shared configuration across commands.

    Documentation

        Updated README with deployment subcommand reference and detailed usage examples.

    Tests

        Added comprehensive tests for deployment creation functionality.

    Refactor

        Consolidated pod configuration flags to root command level.

## 0.1.3 (2026-04-15)

    New Features
        Added pod subcommand with support for custom ports, environment variables, and service accounts.

    Improvements
        Updated image pull policy to PullIfNotPresent for more efficient deployments.
        Clarified command descriptions for better user guidance.

    Documentation
        Removed AGENTS.md documentation file.

    Testing
        Added comprehensive unit test coverage across all command modules.

    Configuration
        Added SBOM generation for release artifacts.
        Updated project dependencies.

## 0.1.2 (2026-04-07)

    CI: add Krew pluging manifest generation to Goreleaser's config

## 0.1.1 (2026-04-07)

    New Features

        Added --node-selector flag to specify Kubernetes node labels for scheduling pods to specific nodes.

## 0.0.1 (2026-04-01)

### Feat

- initial import
