package enrichment

import (
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	serviceType "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/stype"
)

// Extractor resolves service metadata using labels and image dictionary.
type Extractor struct {
	typeResolve *serviceType.Resolver

	resolvers []LabelResolver
}

// NewExtractor creates metadata extractor with custom image dictionary.
func NewExtractor() *Extractor {
	return &Extractor{
		typeResolve: serviceType.NewResolver(),
		resolvers: []LabelResolver{
			NewDescriptionResolver(),
			NewRepositoryResolver(),
			NewLinksResolver(),
			NewKnownAppResolver(),
		},
	}
}

// Extract resolves service description and type from labels and image name.
func (r *Extractor) Extract(image string, labels Labels) domain.Metadata {
	meta := &domain.Metadata{
		Type: r.resolveType(image, labels),
	}

	for _, resolver := range r.resolvers {
		resolver.Resolve(labels, meta)
	}

	return *meta
}

func (r *Extractor) resolveType(image string, labels Labels) serviceType.Type {
	resolvedTypeLabel := r.typeResolve.Resolve(image, serviceType.Labels{
		Service:   labels.Service,
		Container: labels.Container,
	})
	resolvedType, ok := serviceType.NormalizeTypeName(string(resolvedTypeLabel))
	if !ok {
		return serviceType.Application
	}
	return resolvedType
}
