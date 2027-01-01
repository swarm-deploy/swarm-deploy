// Package secretservice resolves relations between persisted service and secret snapshots.
package secretservice

import (
	"context"
	"fmt"
	"sort"
	"strings"

	secretmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets/model"
	secretstore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets/modelstore"
	servicemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// ResolvedSecret keeps service-specific usage data together with optional persisted metadata.
type ResolvedSecret struct {
	// Reference is the secret reference stored in the service snapshot.
	Reference swarm.ServiceSecret
	// Secret is persisted metadata, or nil when the reference is stale.
	Secret *secretmodel.Secret
}

// ServiceUsage identifies a service that consumes a secret.
type ServiceUsage struct {
	// Stack is the stack containing the service.
	Stack string
	// Service is the service name inside the stack.
	Service string
	// Target is the target file path inside the service container.
	Target string
}

// SecretWithUsage combines secret metadata with services derived from the service snapshot.
type SecretWithUsage struct {
	// Secret is persisted secret metadata.
	Secret secretmodel.Secret
	// UsedBy contains services consuming the secret.
	UsedBy []ServiceUsage
}

// Resolver joins persisted service and secret snapshots without querying Docker.
type Resolver struct {
	services servicestore.Store
	secrets  secretstore.Store
}

// NewResolver creates a service-secret relation resolver.
func NewResolver(services servicestore.Store, secrets secretstore.Store) *Resolver {
	return &Resolver{services: services, secrets: secrets}
}

// ResolveServiceSecrets resolves persisted metadata for all secret references of a service.
func (r *Resolver) ResolveServiceSecrets(ctx context.Context, info servicemodel.Info) ([]ResolvedSecret, error) {
	resolved := make([]ResolvedSecret, len(info.Spec.Secrets))
	var ids []string
	for i, ref := range info.Spec.Secrets {
		resolved[i].Reference = ref
		if id := strings.TrimSpace(ref.SecretID); id != "" {
			ids = append(ids, id)
		}
	}

	// Resolve Docker identities first. Only missing or stale references need a name lookup.
	if len(ids) > 0 {
		secrets, err := r.secrets.List(ctx, secretstore.ListFilter{IDs: ids})
		if err != nil {
			return resolved, fmt.Errorf("get secrets by id: %w", err)
		}
		byID := make(map[string]*secretmodel.Secret, len(secrets))
		for i := range secrets {
			byID[secrets[i].ID] = &secrets[i]
		}
		for i, ref := range info.Spec.Secrets {
			resolved[i].Secret = byID[strings.TrimSpace(ref.SecretID)]
		}
	}
	return resolved, r.resolveMissingByName(ctx, resolved)
}

func (r *Resolver) resolveMissingByName(ctx context.Context, resolved []ResolvedSecret) error {
	var names []string
	for _, item := range resolved {
		if name := strings.TrimSpace(item.Reference.SecretName); item.Secret == nil && name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	secrets, err := r.secrets.List(ctx, secretstore.ListFilter{Names: names})
	if err != nil {
		return fmt.Errorf("get secrets by name: %w", err)
	}
	byName := make(map[string]*secretmodel.Secret, len(secrets))
	for i := range secrets {
		byName[secrets[i].Name] = &secrets[i]
	}
	for i, item := range resolved {
		if item.Secret == nil {
			resolved[i].Secret = byName[strings.TrimSpace(item.Reference.SecretName)]
		}
	}
	return nil
}

// ServicesUsingSecret returns services that reference the supplied secret.
func (r *Resolver) ServicesUsingSecret(ctx context.Context, secret secretmodel.Secret) ([]ServiceUsage, error) {
	secrets, err := r.ListSecretsWithUsage(ctx)
	if err != nil {
		return nil, err
	}
	for _, candidate := range secrets {
		if candidate.Secret.ID == secret.ID || candidate.Secret.Name == secret.Name {
			return candidate.UsedBy, nil
		}
	}
	return nil, nil
}

// ListSecretsWithUsage returns all secrets enriched with locally derived service usage.
func (r *Resolver) ListSecretsWithUsage(ctx context.Context) ([]SecretWithUsage, error) {
	secrets, err := r.secrets.List(ctx, secretstore.ListFilter{})
	if err != nil {
		return nil, fmt.Errorf("list secrets: %w", err)
	}
	result := make([]SecretWithUsage, 0, len(secrets))
	for _, secret := range secrets {
		result = append(result, SecretWithUsage{Secret: secret})
	}

	services, err := r.services.List(ctx, servicemodel.ListFilter{})
	if err != nil {
		return result, fmt.Errorf("list services: %w", err)
	}

	secretIndexes := indexSecrets(secrets)

	usages := make([][]ServiceUsage, len(secrets))
	for _, info := range services {
		for _, reference := range info.Spec.Secrets {
			secretIndex, found := referencedSecretIndex(reference, secretIndexes.byID, secretIndexes.byName)
			if !found {
				continue
			}

			usage := ServiceUsage{
				Stack:   info.Stack,
				Service: info.Name,
				Target:  reference.Target,
			}
			for _, relatedIndex := range relatedSecretIndexes(secretIndex, secrets, secretIndexes.byLogicalPath) {
				usages[relatedIndex] = append(usages[relatedIndex], usage)
			}
		}
	}

	for index := range result {
		sortServiceUsages(usages[index])
		result[index].UsedBy = usages[index]
	}

	return result, nil
}

type secretIndex struct {
	byID          map[string]int
	byName        map[string]int
	byLogicalPath map[string][]int
}

func indexSecrets(secrets []secretmodel.Secret) secretIndex {
	indexed := secretIndex{
		byID:          make(map[string]int, len(secrets)),
		byName:        make(map[string]int, len(secrets)),
		byLogicalPath: make(map[string][]int),
	}
	for index, secret := range secrets {
		indexed.byID[secret.ID] = index
		indexed.byName[secret.Name] = index
		if logicalPath := strings.TrimSpace(secret.LogicalPath); logicalPath != "" {
			indexed.byLogicalPath[logicalPath] = append(indexed.byLogicalPath[logicalPath], index)
		}
	}

	return indexed
}

func relatedSecretIndexes(
	referencedIndex int,
	secrets []secretmodel.Secret,
	byLogicalPath map[string][]int,
) []int {
	logicalPath := strings.TrimSpace(secrets[referencedIndex].LogicalPath)
	if logicalPath == "" {
		return []int{referencedIndex}
	}

	return byLogicalPath[logicalPath]
}

func referencedSecretIndex(
	reference swarm.ServiceSecret,
	byID map[string]int,
	byName map[string]int,
) (int, bool) {
	if id := strings.TrimSpace(reference.SecretID); id != "" {
		if index, found := byID[id]; found {
			return index, true
		}
	}

	name := strings.TrimSpace(reference.SecretName)
	if name == "" {
		return 0, false
	}

	index, found := byName[name]
	return index, found
}

func sortServiceUsages(usages []ServiceUsage) {
	sort.Slice(usages, func(i, j int) bool {
		if usages[i].Stack != usages[j].Stack {
			return usages[i].Stack < usages[j].Stack
		}
		if usages[i].Service != usages[j].Service {
			return usages[i].Service < usages[j].Service
		}
		return usages[i].Target < usages[j].Target
	})
}
