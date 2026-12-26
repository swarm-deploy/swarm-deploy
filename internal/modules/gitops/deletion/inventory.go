package deletion

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strings"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// Plan is a safe view of expected Git changes or a live request.
type Plan struct {
	// BranchURL opens the pushed branch.
	BranchURL string
	// PullRequestURL opens the optional review.
	PullRequestURL string
	// PullRequestNumber labels the review artifact.
	PullRequestNumber int
	watched           []Resource
	// Stack identifies the exact namespace.
	Stack string
	// ID is empty until a removal is observed.
	ID string
	// Status distinguishes Git preview from live decisions.
	Status string
	// Revision identifies the sync which saw the change.
	Revision string
	// Fingerprint binds the review to its inputs.
	Fingerprint string
	// Resources contains live metadata only.
	Resources []Resource
	// Blockers prevent execution of the whole stack.
	Blockers []string
	// Files lists repository paths changed by the proposal.
	Files []string
	// Diff contains only allowlisted stack fields.
	Diff string
	// Note explains preserved files or partial publication.
	Note string
	// Branch is returned even if the PR failed.
	Branch string
	// URL opens the PR or branch.
	URL string
	// LastError is a safe failure code.
	LastError string
	// CanOpenPR is true for configured hosting.
	CanOpenPR bool
	// URLs lists known public routes.
	URLs []string
}

// Resource is the smallest approved unit of removal.
type Resource struct {
	// Kind selects a Swarm manager.
	Kind string
	// Name is the displayed Docker name.
	Name string
	// ID is the only allowed Docker removal argument.
	ID string
	// Remove marks an approved target.
	Remove bool
	// Reason identifies the ownership or preservation rule.
	Reason string
	// Tasks reports desired tasks for a service.
	Tasks int
	// Evidence binds the decision to ownership labels.
	Evidence string
}

type ownership struct {
	owned, external, rotated map[string]bool
}

func definitions(stack string, c compose.Compose) ownership {
	o := ownership{map[string]bool{}, map[string]bool{}, map[string]bool{}}
	add := func(kind, alias, name string, external bool) {
		if name == "" {
			name = alias
			if !external {
				name = stack + "_" + alias
			}
		}
		if external {
			o.external[kind+":"+name] = true
			return
		}
		o.owned[kind+":"+name] = true
		o.rotated[kind+":"+alias] = true
	}
	for alias, x := range c.Configs {
		if x != nil {
			add("config", alias, x.Name, x.External)
		}
	}
	for alias, x := range c.Secrets {
		if x != nil {
			add("secret", alias, x.Name, x.External || x.Driver != "")
		}
	}
	for alias, x := range c.Networks {
		add("network", alias, x.Name, x.External)
	}
	if _, ok := c.Networks["default"]; !ok && len(c.Services) > 0 {
		add("network", "default", "", false)
	}
	return o
}

func (s *Service) inventory(ctx context.Context, p *Plan, instance string) error {
	_, desired, err := s.deployments.Latest(ctx, p.Stack)
	if err != nil && !errors.Is(err, deploymentstore.ErrNotFound) {
		return err
	}
	var def compose.Compose
	if err == nil && desired.StackID == instance {
		def = desired.Definition.Compose
	}
	for _, service := range def.Services {
		raw, present := service.Deploy.Labels.Map[labelsdict.ServiceSyncPolicyPruneLabelKey]
		if present && !strings.EqualFold(raw, "true") {
			p.Blockers = append(p.Blockers, "prune=false · "+p.Stack+"_"+service.Name)
		}
	}
	return s.collect(ctx, p, def)
}

func (s *Service) collect(ctx context.Context, p *Plan, def compose.Compose) error {
	policy, err := s.pauses.Active(ctx, p.Stack)
	if err != nil {
		return err
	}
	if policy.StackPause != nil || len(policy.ServicePauses) > 0 {
		p.Blockers = append(p.Blockers, "paused")
	}
	services, err := s.swarm.Services.ListServices(ctx, swarm.ListServicesFilter{})
	if err != nil {
		return err
	}
	configs, err := s.swarm.Configs.List(ctx, swarm.ListConfigsFilter{})
	if err != nil {
		return err
	}
	secrets, err := s.swarm.Secrets.List(ctx, swarm.ListSecretsFilter{})
	if err != nil {
		return err
	}
	networks, err := s.swarm.Networks.List(ctx, swarm.ListNetworksFilter{})
	if err != nil {
		return err
	}
	o := definitions(p.Stack, def)
	used, err := s.otherReferences(ctx, p.Stack)
	if err != nil {
		return err
	}
	for _, service := range services {
		if p.service(service) {
			continue
		}
		if !references(used, &service.ServiceSpec) || !references(used, service.PreviousSpec) {
			return ErrInventory
		}
	}
	for _, cfg := range configs {
		p.dependency(o, used, "config", cfg.Name, cfg.ID, cfg.Labels, false)
	}
	for _, secret := range secrets {
		p.dependency(o, used, "secret", secret.Name, secret.ID, secret.Labels, secret.Driver != "")
	}
	for _, net := range networks {
		p.dependency(
			o,
			used,
			"network",
			net.Name,
			net.ID,
			net.Labels,
			net.Ingress || net.Scope != "swarm" || labelsdict.NetworkManaged(net.Labels),
		)
	}
	slices.SortFunc(
		p.Resources,
		func(a, b Resource) int { return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID)) },
	)
	slices.Sort(p.Blockers)
	p.Blockers = slices.Compact(p.Blockers)
	return nil
}

// A scaled-down or paused consumer can retain an external declaration even
// when no running task exposes that reference in Swarm.
func (s *Service) otherReferences(ctx context.Context, stack string) (map[string]bool, error) {
	used := map[string]bool{}
	for _, spec := range s.stacks.Stacks() {
		if spec.Name == stack {
			continue
		}
		_, snapshot, err := s.deployments.Latest(ctx, spec.Name)
		if errors.Is(err, deploymentstore.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		refs := definitions(spec.Name, snapshot.Definition.Compose)
		for key := range refs.external {
			used[key] = true
		}
		for key := range refs.owned {
			used[key] = true
		}
	}
	return used, nil
}

func (p *Plan) service(s swarm.StackService) bool {
	labels := s.Labels
	job := labels[labelsdict.InitJobStack] == p.Stack && labels[labelsdict.InitJobName] == s.FullName &&
		labels[labelsdict.InitJobService] != ""
	namespace := labels[labelsdict.StackNamespace]
	if namespace != p.Stack && !job && !p.watches(s.ID) {
		return false
	}
	r := Resource{
		Kind:   ServiceKind,
		ID:     s.ID,
		Name:   s.FullName,
		Tasks:  int(min(s.DesiredTasks, math.MaxInt)),
		Reason: "unmanaged",
		Evidence: fingerprint(
			namespace,
			labels[labelsdict.ServiceManagedLabelKey],
			labels[labelsdict.InitJobStack],
			labels[labelsdict.InitJobName],
			labels[labelsdict.InitJobService],
		),
	}
	if s.Replicas != nil {
		r.Tasks = int(min(*s.Replicas, math.MaxInt))
	}
	if job && (namespace == "" || namespace == p.Stack) {
		r.Kind = jobKind
		r.Reason = "init"
		r.Remove = true
	} else if namespace == p.Stack && labelsdict.ServiceManaged(labels) {
		r.Remove = true
		r.Reason = "managed"
	}
	if value, ok := labels[labelsdict.ServiceSyncPolicyPruneLabelKey]; ok && !strings.EqualFold(value, "true") &&
		r.Remove {
		p.Blockers = append(p.Blockers, "prune=false · "+s.FullName)
	}
	if s.ID == "" {
		r.Remove = false
		p.Blockers = append(p.Blockers, "missing_id")
	}
	p.Resources = append(p.Resources, r)
	return r.Remove
}

func references(used map[string]bool, spec *dockerswarm.ServiceSpec) bool {
	if spec == nil {
		return true
	}
	for _, n := range spec.TaskTemplate.Networks {
		if n.Target == "" {
			return false
		}
		used[n.Target] = true
	}
	for _, n := range spec.Networks { //nolint:staticcheck // Legacy services may retain pre-v1.44 references.
		if n.Target == "" {
			return false
		}
		used[n.Target] = true
	}
	if c := spec.TaskTemplate.ContainerSpec; c != nil {
		for _, x := range c.Configs {
			if x == nil || x.ConfigID == "" {
				return false
			}
			used[x.ConfigID] = true
		}
		for _, x := range c.Secrets {
			if x == nil || x.SecretID == "" {
				return false
			}
			used[x.SecretID] = true
		}
	}
	return true
}

func (p *Plan) dependency(
	o ownership,
	used map[string]bool,
	kind, name, id string,
	labels map[string]string,
	protected bool,
) {
	key := kind + ":" + name
	owner := labels[labelsdict.StackNamespace]
	logical := labels[labelsdict.RotatedResourceLogicalNameLabelKey]
	managed := labels[labelsdict.RotatedResourceManagedLabelKey]
	if owner != p.Stack && !o.external[key] && !o.owned[key] && !p.watches(id) {
		return
	}
	r := Resource{Kind: kind, Name: name, ID: id, Evidence: fingerprint(owner, logical, managed)}
	switch {
	case protected || o.external[key]:
		r.Reason = "external"
	case owner != p.Stack || id == "":
		r.Reason = "ambiguous"
	case used[id] || used[name] || used[key]:
		r.Reason = "shared"
	case managed == "true" && logical != "" && o.rotated[kind+":"+logical]:
		r.Reason = "rotated"
		r.Remove = true
	case o.owned[key]:
		r.Reason = "owned"
		r.Remove = true
	default:
		r.Reason = "ambiguous"
	}
	p.Resources = append(p.Resources, r)
}

func (p *Plan) watches(id string) bool {
	return slices.ContainsFunc(p.watched, func(r Resource) bool { return r.ID == id })
}
