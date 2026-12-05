package handlers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/livemanifest"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.yaml.in/yaml/v3"
)

const yamlOutputIndent = 2

func (h *handler) GetStackManifestos(
	ctx context.Context,
	params generated.GetStackManifestosParams,
) (*generated.StackManifestosResponse, error) {
	composeFile, found := h.resolveStackComposeFile(params.Stack)
	if !found {
		return nil, withStatusError(http.StatusNotFound, fmt.Errorf("stack %s not found", params.Stack))
	}

	revision, err := h.git.Head(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "[webserver] failed to resolve desired stack revision", "stack", params.Stack, "err", err)
		return nil, withStatusError(http.StatusInternalServerError, errors.New("unable to get stack desired manifest"))
	}

	desiredManifest, err := h.git.ReadFile(ctx, revision, composeFile)
	if err != nil {
		slog.ErrorContext(
			ctx,
			"[webserver] failed to read desired stack manifest",
			slog.String("stack", params.Stack),
			slog.String("compose_file", composeFile),
			slog.Any("err", err),
		)
		return nil, withStatusError(http.StatusInternalServerError, errors.New("unable to get stack desired manifest"))
	}

	desiredCompose, err := compose.Parse(desiredManifest)
	if err != nil {
		slog.ErrorContext(
			ctx,
			"[webserver] failed to load desired stack manifest",
			slog.String("stack", params.Stack),
			slog.String("compose_file", composeFile),
			slog.Any("err", err),
		)
		return nil, withStatusError(http.StatusInternalServerError, errors.New("unable to get stack desired manifest"))
	}

	services, err := h.serviceInspector.ListServices(ctx, swarm.ListServicesFilter{Stack: params.Stack})
	if err != nil {
		slog.ErrorContext(
			ctx,
			"[webserver] failed to list stack services",
			slog.String("stack", params.Stack),
			slog.String("compose_file", composeFile),
			slog.Any("err", err),
		)
		return nil, withStatusError(http.StatusInternalServerError, errors.New("unable to list stack services"))
	}

	sortStackServicesByDesiredState(services, desiredCompose.Services)

	liveCompose, err := livemanifest.NewComputer(h.serviceInspector, h.liveNetworks).ComputeStack(ctx, livemanifest.Stack{
		Name:     params.Stack,
		Services: services,
	})
	if err != nil {
		slog.ErrorContext(
			ctx,
			"[webserver] failed to compute stack live manifest",
			slog.String("stack", params.Stack),
			slog.Any("err", err),
		)

		return nil, withStatusError(http.StatusInternalServerError, errors.New("unable to get stack live manifest"))
	}

	liveManifest := bytes.NewBuffer(nil)

	yamlEncoder := yaml.NewEncoder(liveManifest)
	yamlEncoder.SetIndent(yamlOutputIndent)

	err = yamlEncoder.Encode(liveCompose)
	if err != nil {
		slog.ErrorContext(
			ctx,
			"[webserver] failed to marshal stack live manifest",
			slog.String("stack", params.Stack),
			slog.Any("err", err),
		)

		return nil, withStatusError(http.StatusInternalServerError, errors.New("unable to get stack live manifest"))
	}

	return &generated.StackManifestosResponse{
		Desired: string(desiredManifest),
		Live:    liveManifest.String(),
	}, nil
}

func sortStackServicesByDesiredState(services []swarm.StackService, desiredServices compose.Services) {
	desiredOrder := make(map[string]int, len(desiredServices))
	for index, service := range desiredServices {
		desiredOrder[service.Name] = index
	}

	sort.SliceStable(services, func(i, j int) bool {
		leftOrder, leftFound := desiredOrder[services[i].Name]
		rightOrder, rightFound := desiredOrder[services[j].Name]

		if leftFound != rightFound {
			return leftFound
		}

		return leftFound && leftOrder < rightOrder
	})
}

func (h *handler) resolveStackComposeFile(stackName string) (string, bool) {
	for _, stack := range h.stackProvider.Stacks() {
		if stack.Name == stackName {
			return stack.ComposeFile, true
		}
	}

	return "", false
}
