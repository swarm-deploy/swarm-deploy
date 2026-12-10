package enrichment

import (
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
)

type LinksResolver struct {
	sources map[string]string
}

func NewLinksResolver() *LinksResolver {
	return &LinksResolver{
		sources: map[string]string{
			labelsdict.GrafanaURL: "Grafana",
			labelsdict.OpenAPIURL: "OpenAPI",
		},
	}
}

func (r *LinksResolver) Resolve(labels Labels, meta *domain.Metadata) {
	meta.Links = append(meta.Links, r.resolveLinks(labels.Service)...)
	meta.Links = append(meta.Links, r.resolveLinks(labels.Container)...)
}

func (r *LinksResolver) resolveLinks(labels map[string]string) []domain.Link {
	links := make([]domain.Link, 0)

	for key, title := range r.sources {
		val := labels[key]
		if val == "" {
			continue
		}

		links = append(links, domain.Link{
			Type: title,
			URL:  val,
		})
	}

	return links
}
