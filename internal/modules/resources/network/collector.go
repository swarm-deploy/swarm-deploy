package network

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	dockernetwork "github.com/docker/docker/api/types/network"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

const (
	defaultRefreshInterval = time.Minute
	defaultDebounceDelay   = 250 * time.Millisecond
	defaultRetryDelay      = time.Second
	defaultMaxRetryDelay   = 30 * time.Second
	retryDelayMultiplier   = 2
)

// Collector keeps the persisted network snapshot synchronized with Docker events.
type Collector struct {
	manager      swarm.NetworkManager
	repository   Repository
	subscription swarm.EventSubscription[swarm.NetworkEvent]

	debounceDelay   time.Duration
	retryDelay      time.Duration
	maxRetryDelay   time.Duration
	refreshInterval time.Duration
}

// NewCollector creates an observed Docker network collector.
func NewCollector(
	manager swarm.NetworkManager,
	repository Repository,
	subscription swarm.EventSubscription[swarm.NetworkEvent],
) *Collector {
	return &Collector{
		manager: manager, repository: repository, subscription: subscription,
		debounceDelay: defaultDebounceDelay, retryDelay: defaultRetryDelay, maxRetryDelay: defaultMaxRetryDelay,
		refreshInterval: defaultRefreshInterval,
	}
}

// Run refreshes initially, on network events, and periodically until cancellation.
func (c *Collector) Run(ctx context.Context) error {
	defer c.subscription.Close()

	initialErr := c.refresh(ctx)
	if initialErr != nil {
		slog.WarnContext(ctx, "[networks] initial refresh failed", slog.Any("err", initialErr))
	}
	return c.watch(ctx, initialErr != nil)
}

func (c *Collector) watch(ctx context.Context, retryPending bool) error {
	// Remote endpoint and peer changes do not necessarily emit events on this daemon.
	periodic := time.NewTicker(c.refreshInterval)
	defer periodic.Stop()
	debounce := newTimerState()
	retry := newTimerState()
	defer debounce.stop()
	defer retry.stop()

	nextRetryDelay := c.retryDelay
	if retryPending {
		retry.reset(nextRetryDelay)
	}

	refresh := func(message string, reason swarm.ResyncReason) {
		if ctx.Err() != nil {
			return
		}
		if err := c.refresh(ctx); err != nil {
			attributes := []any{slog.Any("err", err)}
			if reason != "" {
				attributes = append(attributes, slog.String("reason", string(reason)))
			}
			slog.WarnContext(ctx, message, attributes...)
			retry.reset(nextRetryDelay)
			nextRetryDelay = min(nextRetryDelay*retryDelayMultiplier, c.maxRetryDelay)
			return
		}
		retry.stop()
		nextRetryDelay = c.retryDelay
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-periodic.C:
			debounce.stop()
			refresh("[networks] periodic refresh failed", "")
		case _, ok := <-c.subscription.Events:
			if !ok {
				return closedNetworkSubscription(ctx, "docker network events channel closed")
			}
			debounce.reset(c.debounceDelay)
		case resync, ok := <-c.subscription.Resync:
			if !ok {
				return closedNetworkSubscription(ctx, "docker events resync channel closed")
			}
			debounce.stop()
			refresh("[networks] refresh after event stream resync failed", resync.Reason)
		case <-debounce.channel():
			debounce.fired()
			refresh("[networks] refresh after event failed", "")
		case <-retry.channel():
			retry.fired()
			refresh("[networks] snapshot retry failed", "")
		}
	}
}

func (c *Collector) refresh(ctx context.Context) error {
	summaries, err := c.manager.List(ctx, swarm.ListNetworksFilter{})
	if err != nil {
		return fmt.Errorf("list Docker networks: %w", err)
	}

	snapshot := make([]Info, 0, len(summaries))
	for _, summary := range summaries {
		inspected, inspectErr := c.manager.Get(ctx, summary.ID, dockernetwork.InspectOptions{
			Verbose: true,
			Scope:   "swarm",
		})
		if inspectErr != nil {
			return fmt.Errorf("inspect Docker network %q: %w", summary.ID, inspectErr)
		}
		snapshot = append(snapshot, mapNetworkInfo(inspected))
	}
	if err = c.repository.ReplaceSnapshot(ctx, snapshot); err != nil {
		return fmt.Errorf("save network snapshot: %w", err)
	}
	slog.InfoContext(ctx, "[networks] snapshot refreshed", slog.Int("count", len(snapshot)))
	return nil
}

func closedNetworkSubscription(ctx context.Context, message string) error {
	if ctx.Err() != nil {
		return nil //nolint:nilerr // Context cancellation is the expected collector shutdown path.
	}
	return errors.New(message)
}

func mapNetworkInfo(source swarm.Network) Info {
	labels := cloneMap(source.Labels)
	stack := labelsdict.GetStackName(labels)
	managed := labelsdict.NetworkManaged(labels)
	delete(labels, labelsdict.NetworkManagedKey)
	delete(labels, labelsdict.StackNamespace)

	ipam := make([]IPAMConfig, len(source.IPAM))
	for index, pool := range source.IPAM {
		ipam[index] = IPAMConfig{
			Subnet: pool.Subnet, Gateway: pool.Gateway, IPRange: pool.IPRange,
			AuxAddresses: cloneMap(pool.AuxAddress),
		}
	}

	services := make([]ServiceEndpoint, 0, len(source.Services))
	for name, service := range source.Services {
		services = append(services, ServiceEndpoint{Name: name, VIP: service.VIP})
	}
	sort.Slice(services, func(i, j int) bool { return services[i].Name < services[j].Name })

	peers := make([]Peer, len(source.Peers))
	for index, peer := range source.Peers {
		peers[index] = Peer{Name: peer.Name, IP: peer.IP}
	}
	sort.Slice(peers, func(i, j int) bool {
		if peers[i].Name != peers[j].Name {
			return peers[i].Name < peers[j].Name
		}
		return peers[i].IP < peers[j].IP
	})

	return Info{
		ID: source.ID, Name: source.Name, Stack: stack, Scope: source.Scope, Driver: source.Driver,
		CreatedAt: source.CreatedAt, Internal: source.Internal, Attachable: source.Attachable,
		Ingress: source.Ingress, Managed: managed, EnableIPv4: source.EnableIPv4, EnableIPv6: source.EnableIPv6,
		ConfigOnly: source.ConfigOnly, ConfigFrom: source.ConfigFrom, IPAMDriver: source.IPAMDriver,
		Labels: labels, Options: cloneMap(source.Options), IPAM: ipam, Services: services, Peers: peers,
	}
}

func cloneMap(source map[string]string) map[string]string {
	if source == nil {
		return nil
	}
	cloned := make(map[string]string, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

type timerState struct {
	timer *time.Timer
	wait  <-chan time.Time
}

func newTimerState() *timerState { return &timerState{} }

func (s *timerState) reset(delay time.Duration) {
	if s.timer == nil {
		s.timer = time.NewTimer(delay)
		s.wait = s.timer.C
		return
	}
	if !s.timer.Stop() {
		select {
		case <-s.timer.C:
		default:
		}
	}
	s.timer.Reset(delay)
	s.wait = s.timer.C
}

func (s *timerState) channel() <-chan time.Time { return s.wait }

func (s *timerState) fired() { s.wait = nil }

func (s *timerState) stop() {
	if s.timer != nil {
		s.timer.Stop()
	}
	s.wait = nil
}
