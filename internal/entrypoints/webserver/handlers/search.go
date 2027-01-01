package handlers

import (
	"context"
	"strings"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	secretmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets/model"
	secretstore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets/modelstore"
	servicemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	webroute "github.com/swarm-deploy/webroute/api"
)

func (h *handler) Search(
	ctx context.Context,
	params generated.SearchParams,
) (*generated.SearchResponse, error) {
	query := strings.ToLower(strings.TrimSpace(params.Query))
	if query == "" {
		return &generated.SearchResponse{Results: []generated.SearchResult{}}, nil
	}

	results := make([]generated.SearchResult, 0)

	services, err := h.services.List(ctx, servicemodel.ListFilter{})
	if err != nil {
		return nil, err
	}
	results = append(results, searchServicesByName(services, query)...)
	results = append(results, searchServicesByWebRoute(services, query)...)

	if h.secrets != nil {
		secrets, readErr := h.secrets.List(ctx, secretstore.ListFilter{})
		if readErr != nil {
			return nil, internalError(readErr, "unable to list secrets")
		}
		results = append(results, searchSecretsByName(secrets, query)...)
	}

	results = append(results, h.searchStacksByName(query, services)...)

	return &generated.SearchResponse{Results: results}, nil
}

func searchServicesByName(services []servicemodel.Info, query string) []generated.SearchResult {
	results := make([]generated.SearchResult, 0, len(services))
	for _, serviceInfo := range services {
		if !strings.Contains(strings.ToLower(serviceInfo.Name), query) {
			continue
		}

		results = append(results, generated.SearchResult{
			Kind:    generated.SearchResultKindService,
			Match:   generated.SearchResultMatchServiceName,
			Label:   serviceInfo.Name,
			Stack:   generated.NewOptString(serviceInfo.Stack),
			Service: generated.NewOptString(serviceInfo.Name),
		})
	}

	return results
}

func searchServicesByWebRoute(services []servicemodel.Info, query string) []generated.SearchResult {
	results := make([]generated.SearchResult, 0, len(services))
	for _, serviceInfo := range services {
		if strings.Contains(strings.ToLower(serviceInfo.Name), query) {
			continue
		}
		if !containsWebRoute(serviceInfo.WebRoutes, query) {
			continue
		}

		results = append(results, generated.SearchResult{
			Kind:    generated.SearchResultKindService,
			Match:   generated.SearchResultMatchServiceWebRoute,
			Label:   serviceInfo.Name,
			Stack:   generated.NewOptString(serviceInfo.Stack),
			Service: generated.NewOptString(serviceInfo.Name),
		})
	}

	return results
}

func searchSecretsByName(secrets []secretmodel.Secret, query string) []generated.SearchResult {
	results := make([]generated.SearchResult, 0, len(secrets))
	for _, secret := range secrets {
		if !strings.Contains(strings.ToLower(secret.Name), query) {
			continue
		}

		results = append(results, generated.SearchResult{
			Kind:       generated.SearchResultKindSecret,
			Match:      generated.SearchResultMatchSecretName,
			Label:      secret.Name,
			SecretName: generated.NewOptString(secret.Name),
		})
	}

	return results
}

func (h *handler) searchStacksByName(query string, services []servicemodel.Info) []generated.SearchResult {
	stacks := h.stackProvider.Stacks()
	names := make([]string, 0, len(stacks)+len(services))
	for _, stack := range stacks {
		names = append(names, stack.Name)
	}
	for _, service := range services {
		names = append(names, service.Stack)
	}

	results := make([]generated.SearchResult, 0, len(stacks))
	seen := make(map[string]bool)
	for _, name := range names {
		if name == "" || seen[name] || !strings.Contains(strings.ToLower(name), query) {
			continue
		}
		seen[name] = true

		results = append(results, generated.SearchResult{
			Kind:  generated.SearchResultKindStack,
			Match: generated.SearchResultMatchStackName,
			Label: name,
			Stack: generated.NewOptString(name),
		})
	}

	return results
}

func containsWebRoute(routes []webroute.WebRoute, query string) bool {
	for _, route := range routes {
		parts := []string{route.From.Domain, route.From.Address, route.From.Port}
		if route.To != nil {
			parts = append(parts, route.To.Domain, route.To.Address, route.To.Port)
		}
		value := strings.ToLower(strings.Join(parts, " "))
		if strings.Contains(value, query) {
			return true
		}
	}

	return false
}
