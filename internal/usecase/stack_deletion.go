package usecase

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/controller"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/deletion"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
)

// StackDeletion coordinates the two independent reviews shared by HTTP and Assistant.
type StackDeletion struct {
	service    *deletion.Service
	controller *controller.Controller
	catalog    servicestore.Store
}

func NewStackDeletion(
	service *deletion.Service,
	control *controller.Controller,
	catalog servicestore.Store,
) *StackDeletion {
	return &StackDeletion{service: service, controller: control, catalog: catalog}
}

// StackDecision never accepts Docker targets from the caller.
type StackDecision struct {
	// Stack identifies the exact namespace.
	Stack string `json:"stack"`
	// ID is empty exclusively for a Git proposal.
	ID string `json:"id"`
	// Action separates proposal, confirmation, retry and orphaning.
	Action string `json:"action"`
	// Fingerprint identifies the reviewed state.
	Fingerprint string `json:"fingerprint"`
}

func (u *StackDeletion) List(ctx context.Context) ([]deletion.Plan, error) {
	return u.service.List(ctx)
}

// Current resolves an exact pending target even if no services remain in the catalog.
func (u *StackDeletion) Current(ctx context.Context, stack string) (deletion.Plan, error) {
	requests, err := u.List(ctx)
	if err != nil {
		return deletion.Plan{}, err
	}
	for _, r := range requests {
		if r.Stack == stack {
			return u.Preview(ctx, stack, r.ID)
		}
	}
	return u.Preview(ctx, stack, "")
}

func (u *StackDeletion) Preview(ctx context.Context, stack, id string) (deletion.Plan, error) {
	var p deletion.Plan
	var err error
	if id == "" {
		p, err = u.service.Proposal(ctx, stack, "", "", "")
	} else {
		p, err = u.service.Review(ctx, stack, id)
	}
	if err != nil {
		return deletion.Plan{}, err
	}
	services, err := u.catalog.ReadByStack(ctx, stack)
	if err != nil {
		return deletion.Plan{}, deletion.ErrInventory
	}
	p.URLs = publicStackURLs(services)
	return p, nil
}

func publicStackURLs(services []servicedomain.Info) []string {
	var urls []string
	for _, svc := range services {
		for _, route := range servicedomain.PublicRouteAddresses(svc.WebRoutes) {
			endpoint := route.Address
			if endpoint == "" {
				endpoint = route.Domain
			}
			if !strings.Contains(endpoint, "://") {
				endpoint = "https://" + endpoint
			}
			addr, parseErr := url.Parse(endpoint)
			if parseErr != nil || addr.Host == "" || addr.User != nil ||
				addr.Scheme != "http" && addr.Scheme != "https" {
				continue
			}
			if addr.Port() == "" && route.Port != "" {
				addr.Host += ":" + route.Port
			}
			urls = append(urls, addr.Scheme+"://"+addr.Host)
		}
	}
	slices.Sort(urls)
	return slices.Compact(urls)
}

func (u *StackDeletion) Execute(ctx context.Context, d StackDecision) (deletion.Plan, error) {
	user, _ := security.UserFromContext(ctx)
	if d.ID == "" {
		if d.Action != "branch" && d.Action != "pull_request" {
			return deletion.Plan{}, deletion.ErrConflict
		}
		author := strings.Join(strings.Fields(user.Name), " ")
		if author == "" {
			author = "swarm-deploy"
		}
		return u.service.Proposal(ctx, d.Stack, d.Action, d.Fingerprint, author)
	}
	p, err := u.service.Decide(ctx, d.Stack, d.ID, d.Action, d.Fingerprint, user.Name)
	if err == nil && p.Status == "confirmed" {
		u.controller.ScheduleDeletion(ctx)
	}
	return p, err
}
