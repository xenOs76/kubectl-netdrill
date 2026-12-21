package mcp

import (
	"context"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// Deps bundles dependencies for MCP tool handlers.
type Deps struct {
	// Client is the Kubernetes API client used by tool handlers.
	Client kubernetes.Interface
	// Config is the REST config for attach/exec streaming.
	Config *rest.Config
	// Cfg holds MCP server defaults from CLI flags.
	Cfg Config
	// Guard enforces owner/ticket authorization on managed resources.
	Guard Guard
	// ResolveImage optionally returns the current netdrill image for create/debug tools.
	// When nil or returning empty, Cfg.Image is used.
	ResolveImage func(ctx context.Context) string
}

func (d *Deps) resolveImage(ctx context.Context) string {
	if d.ResolveImage != nil {
		if img := d.ResolveImage(ctx); img != "" {
			return img
		}
	}

	return d.Cfg.Image
}
