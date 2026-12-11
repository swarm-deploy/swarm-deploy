package rag

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	webroute "github.com/swarm-deploy/webroute/api"
)

// ServiceDocumentBuilder builds RAG document text from service metadata.
type ServiceDocumentBuilder struct{}

// NewServiceDocumentBuilder creates default service document builder.
func NewServiceDocumentBuilder() *ServiceDocumentBuilder {
	return &ServiceDocumentBuilder{}
}

// Build transforms service metadata into a searchable text document.
func (*ServiceDocumentBuilder) Build(serviceInfo servicedomain.Info) string {
	document := fmt.Sprintf(
		"stack=%s service=%s type=%s image=%s description=%s",
		serviceInfo.Stack,
		serviceInfo.Name,
		serviceInfo.Type,
		serviceInfo.Image,
		serviceInfo.Description,
	)
	document += fmt.Sprintf(" docker_id=%s full_name=%s managed=%t",
		serviceInfo.DockerID, serviceInfo.FullName, serviceInfo.Managed)
	webRoutesPart := webRoutesToDocumentPart(serviceInfo.WebRoutes)
	if webRoutesPart != "" {
		document += " " + webRoutesPart
	}

	return strings.TrimSpace(document)
}

// Hash returns the SHA-256 hash of the exact document text sent to the embedding provider.
func (*ServiceDocumentBuilder) Hash(document string) string {
	digest := sha256.Sum256([]byte(document))
	return hex.EncodeToString(digest[:])
}

func webRoutesToDocumentPart(routes []webroute.WebRoute) string {
	if len(routes) == 0 {
		return ""
	}

	parts := make([]string, 0, len(routes))
	for _, route := range routes {
		parts = append(
			parts,
			fmt.Sprintf(
				"web_route_domain=%s web_route_address=%s web_route_port=%s",
				route.From.Domain,
				route.From.Address,
				route.From.Port,
			),
		)
		if route.To != nil {
			parts = append(
				parts,
				fmt.Sprintf(
					"web_route_to_domain=%s web_route_to_address=%s web_route_to_port=%s",
					route.To.Domain,
					route.To.Address,
					route.To.Port,
				),
			)
		}
	}

	return strings.Join(parts, " ")
}
