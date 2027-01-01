package handlers

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"text/template/parse"

	"github.com/moby/swarmkit/v2/api"
	"github.com/moby/swarmkit/v2/template"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// Each lookup runs at most once per inspection, including misses and read errors.
type taskTemplates struct {
	task        api.Task
	description *api.NodeDescription
	service     func() (api.Annotations, bool)
	node        func() *api.NodeDescription
}

func (h *handler) taskTemplates(ctx context.Context, task swarm.ServiceTaskDetails) taskTemplates {
	return taskTemplates{
		task: api.Task{
			ID: task.ID, ServiceID: task.ServiceID, NodeID: task.NodeID,
			Slot: uint64(max(task.Slot, 0)), Annotations: api.Annotations{Name: task.Name},
		},
		service: sync.OnceValues(func() (api.Annotations, bool) {
			if task.ServiceID == "" {
				return api.Annotations{}, false
			}
			service, found, err := h.services.FindByDockerID(ctx, task.ServiceID)
			if err != nil {
				slog.ErrorContext(ctx, "[webserver] failed to read task service metadata", "err", err)
				return api.Annotations{}, false
			}
			return api.Annotations{Name: service.FullName, Labels: service.Spec.Labels}, found
		}),
		node: sync.OnceValue(func() *api.NodeDescription {
			if task.NodeID == "" {
				return nil
			}
			node, found, err := h.nodes.ReadByID(ctx, task.NodeID)
			if err != nil {
				slog.ErrorContext(ctx, "[webserver] failed to read task node metadata", "err", err)
				return nil
			}
			if !found {
				return nil
			}
			return &api.NodeDescription{
				Hostname: node.Hostname,
				Platform: &api.Platform{OS: node.PlatformOS, Architecture: node.PlatformArchitecture},
			}
		}),
	}
}

func (r *taskTemplates) expand(value string) (string, bool) {
	if !strings.Contains(value, "{{") {
		return "", false
	}
	// SwarmKit accepts zero-valued fields and synthesizes names even with missing
	// parts. Check the referenced inputs before expanding the entire value.
	tree := parse.New("expansion")
	tree.Mode = parse.SkipFuncCheck
	trees := make(map[string]*parse.Tree)
	if _, err := tree.Parse(value, "", "", trees); err != nil {
		return "", false
	}
	for _, t := range trees {
		if !r.available(t.Root) {
			return "", false
		}
	}
	ctx := template.NewContext(r.description, &r.task)
	output, err := ctx.Expand(value)
	return output, err == nil
}

func (r *taskTemplates) available(n parse.Node) bool {
	switch v := n.(type) {
	case *parse.ListNode:
		return v == nil || r.allAvailable(v.Nodes)
	case *parse.ActionNode:
		return r.available(v.Pipe)
	case *parse.PipeNode:
		if v != nil {
			for _, cmd := range v.Cmds {
				if !r.allAvailable(cmd.Args) || !r.hasLabel(cmd) {
					return false
				}
			}
		}
	case *parse.IfNode:
		return r.branchAvailable(v.BranchNode)
	case *parse.WithNode:
		return r.branchAvailable(v.BranchNode)
	case *parse.RangeNode:
		return r.branchAvailable(v.BranchNode)
	case *parse.TemplateNode:
		return r.available(v.Pipe)
	case *parse.ChainNode:
		return r.available(v.Node)
	case *parse.DotNode:
		return r.fieldAvailable("")
	case *parse.FieldNode:
		return r.fieldAvailable(v.String())
	case *parse.VariableNode:
		if v.Ident[0] == "$" {
			return r.fieldAvailable(strings.TrimPrefix(v.String(), "$"))
		}
	}
	return true
}

func (r *taskTemplates) allAvailable(nodes []parse.Node) bool {
	for _, n := range nodes {
		if !r.available(n) {
			return false
		}
	}
	return true
}

func (r *taskTemplates) branchAvailable(branch parse.BranchNode) bool {
	return r.available(branch.Pipe) && r.available(branch.List) && r.available(branch.ElseList)
}

// The built-in index function returns an empty string for a missing key,
// even with SwarmKit's missingkey=error option.
func (r *taskTemplates) hasLabel(cmd *parse.CommandNode) bool {
	const indexArgs = 3
	if len(cmd.Args) != indexArgs || cmd.Args[0].String() != "index" ||
		strings.TrimPrefix(cmd.Args[1].String(), "$") != ".Service.Labels" {
		return true
	}
	key, literal := cmd.Args[2].(*parse.StringNode)
	if !literal {
		return true
	}
	_, found := r.task.ServiceAnnotations.Labels[key.Text]
	return found
}

func (r *taskTemplates) fieldAvailable(field string) bool {
	switch field {
	case "":
		return r.fieldAvailable(".Task") && r.fieldAvailable(".Service") && r.fieldAvailable(".Node")
	case ".Task.ID":
		return r.task.ID != ""
	case ".Task.Slot":
		return r.task.Slot != 0 || r.task.NodeID != ""
	case ".Task.Name", ".Task":
		if r.task.Annotations.Name != "" {
			return true
		}
		return r.task.ID != "" && r.fieldAvailable(".Task.Slot") && r.fieldAvailable(".Service.Name")
	case ".Service.ID":
		return r.task.ServiceID != ""
	case ".Service.Name", ".Service":
		r.task.ServiceAnnotations, _ = r.service()
		return r.task.ServiceAnnotations.Name != ""
	case ".Node.ID":
		return r.task.NodeID != ""
	case ".Node", ".Node.Hostname", ".Node.Platform", ".Node.Platform.OS", ".Node.Platform.Architecture":
		r.description = r.node()
		return nodeFieldAvailable(r.description, field)
	}
	if strings.HasPrefix(field, ".Service.Labels") {
		var found bool
		r.task.ServiceAnnotations, found = r.service()
		return found
	}
	return true
}

func nodeFieldAvailable(node *api.NodeDescription, field string) bool {
	if node == nil {
		return false
	}
	switch field {
	case ".Node.Hostname":
		return node.Hostname != ""
	case ".Node.Platform.OS":
		return node.Platform.OS != ""
	case ".Node.Platform.Architecture":
		return node.Platform.Architecture != ""
	default:
		return true
	}
}
