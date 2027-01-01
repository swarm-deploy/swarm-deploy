// Package envreader reads environment variables from inspected Swarm specs.
package envreader

import (
	"context"
	"log/slog"
	"strings"

	"github.com/artarts36/envmasker"
	"github.com/moby/swarmkit/v2/api"
	"github.com/moby/swarmkit/v2/template"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=reader.go -destination=mock_readers_test.go -package=envreader

// ServiceReader provides the latest saved service metadata.
type ServiceReader interface {
	// Find looks up a matching service.
	Find(context.Context, servicedomain.FindFilter) (*servicedomain.Info, error)
}

// NodeReader provides the latest saved node metadata.
type NodeReader interface {
	// ReadByID looks up a node by its Docker ID.
	ReadByID(context.Context, string) (clusterdomain.Node, bool, error)
}

// Variable holds raw values. Consumers control their presentation.
type Variable struct {
	// Name is the variable name in the container spec.
	Name string
	// Value is the original value, including any template.
	Value string
	// ResolvedValue is nil for literals and expansion errors. A successful expansion can be empty.
	ResolvedValue *string
	// Sensitive is determined from the original name and value.
	Sensitive bool
}

// Read preserves the order and original values of service or task environment entries.
func Read(entries []string) []Variable {
	variables := make([]Variable, 0, len(entries))
	for _, entry := range entries {
		name, value, _ := strings.Cut(entry, "=")
		_, sensitive := envmasker.Mask(name, value)
		variables = append(variables, Variable{Name: name, Value: value, Sensitive: sensitive})
	}
	return variables
}

// ReadTask shares one SwarmKit context across all templates in an inspected task.
func ReadTask(ctx context.Context, task swarm.ServiceTaskDetails, services ServiceReader, nodes NodeReader) []Variable {
	variables := Read(task.Environment)
	var expansion *template.Context
	for i, v := range variables {
		if !strings.Contains(v.Value, "{{") {
			continue
		}
		if expansion == nil {
			expansion = taskContext(ctx, task, services, nodes)
		}
		if value, err := expansion.Expand(v.Value); err == nil {
			variables[i].ResolvedValue = &value
		}
	}
	return variables
}

func taskContext(
	ctx context.Context, task swarm.ServiceTaskDetails, services ServiceReader, nodes NodeReader,
) *template.Context {
	t := api.Task{
		ID: task.ID, ServiceID: task.ServiceID, NodeID: task.NodeID,
		Slot: uint64(max(task.Slot, 0)), Annotations: api.Annotations{Name: task.Name},
	}
	if task.ServiceID != "" {
		service, err := services.Find(ctx, servicedomain.FindFilter{DockerID: task.ServiceID})
		if err != nil {
			slog.ErrorContext(ctx, "[envreader] failed to read task service metadata", "err", err)
		} else if service != nil {
			t.ServiceAnnotations = api.Annotations{Name: service.FullName, Labels: service.Spec.Labels}
		}
	}
	var description *api.NodeDescription
	if task.NodeID != "" {
		node, found, err := nodes.ReadByID(ctx, task.NodeID)
		if err != nil {
			slog.ErrorContext(ctx, "[envreader] failed to read task node metadata", "err", err)
		} else if found {
			description = &api.NodeDescription{
				Hostname: node.Hostname,
				Platform: &api.Platform{OS: node.PlatformOS, Architecture: node.PlatformArchitecture},
			}
		}
	}
	expansion := template.NewContext(description, &t)
	return &expansion
}
