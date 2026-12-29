package handlers

import (
	"context"
	"errors"
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

var errResourceProfilesDisabled = errors.New("node journal resource profiles are not configured")

// GetServiceResourceProfile returns a profile enriched with settings and eligible node headroom.
func (h *handler) GetServiceResourceProfile(
	ctx context.Context, params generated.GetServiceResourceProfileParams,
) (generated.GetServiceResourceProfileRes, error) {
	if h.profiles == nil {
		return nil, withStatusError(http.StatusNotFound, "node_journal_disabled",
			"node journal is not configured", errResourceProfilesDisabled)
	}
	window, err := domain.ParseResourceWindow(string(params.Window.Or("24h")))
	if err != nil {
		return nil, resourceProfileHTTPError(err)
	}
	profile, err := h.profiles.GetServiceResourceProfile(ctx, params.Service, window)
	if err != nil {
		return nil, resourceProfileHTTPError(err)
	}

	signals := profile.Signals
	headroom := profile.PlacementHeadroom
	result := &generated.EnrichedResourceProfile{
		ServiceName: profile.ServiceName,
		Configured:  generated.ConfiguredResources(profile.Configured),
		Usage:       generated.ResourceUsage(profile.Usage),
		Signals: generated.ResourceSignals{
			OomKillsTotal: signals.OOMKillsTotal, MemTrend: signals.MemTrend,
			MemSkewRatio: signals.MemSkewRatio, CPUSkewRatio: signals.CPUSkewRatio,
			LeakingContainers: make([]generated.LeakingContainer, 0, len(signals.LeakingContainers)),
		},
		PlacementHeadroom: generated.PlacementHeadroom{
			EligibleNodesCount: int32(headroom.EligibleNodesCount), //nolint:gosec // Bounded by node inventory.
			MinFreeMemMB:       headroom.MinFreeMemMB, MaxFreeMemMB: headroom.MaxFreeMemMB,
			MinFreeCPU: headroom.MinFreeCPU, MaxFreeCPU: headroom.MaxFreeCPU,
		},
		ObservedContainers: profile.ObservedContainers, ActiveTasksMax: profile.ActiveTasksMax,
		NodesHeadroom: make([]generated.LiveNodeHeadroom, 0, len(profile.NodesHeadroom)),
	}
	if profile.ContainerDetailFrom != nil {
		result.ContainerDetailFrom.SetTo(*profile.ContainerDetailFrom)
	}
	if profile.ContainerDetailThrough != nil {
		result.ContainerDetailThrough.SetTo(*profile.ContainerDetailThrough)
	}
	for _, leak := range signals.LeakingContainers {
		result.Signals.LeakingContainers = append(result.Signals.LeakingContainers, generated.LeakingContainer(leak))
	}
	for _, node := range profile.NodesHeadroom {
		result.NodesHeadroom = append(result.NodesHeadroom, generated.LiveNodeHeadroom{
			NodeID: node.NodeID, CollectedAt: node.CollectedAt, Headroom: generated.NodeHeadroom(node.Headroom),
		})
	}
	return result, nil
}

// GetTaskResourceTimeline returns the full retained five-minute timeline for a Swarm task.
func (h *handler) GetTaskResourceTimeline(
	ctx context.Context, params generated.GetTaskResourceTimelineParams,
) (generated.GetTaskResourceTimelineRes, error) {
	if h.profiles == nil {
		return nil, withStatusError(http.StatusNotFound, "node_journal_disabled",
			"node journal is not configured", errResourceProfilesDisabled)
	}
	window, err := domain.ParseResourceWindow(string(params.Window.Or("24h")))
	if err != nil {
		return nil, resourceProfileHTTPError(err)
	}
	response, err := h.profiles.GetContainerTimeline(ctx, params.TaskId, "", window)
	if err != nil {
		return nil, resourceProfileHTTPError(err)
	}
	result := &generated.ContainerTimeline{
		Container: generated.ContainerMetadata(response.Container),
		Points:    make([]generated.TimelinePoint, 0, len(response.Points)),
	}
	for _, p := range response.Points {
		result.Points = append(result.Points, generated.TimelinePoint{
			BucketTs: p.BucketTS, CPUAvg: p.CPUAvg, CPUMax: p.CPUMax, CPUThrottledRatio: p.CPUThrottledRatio,
			MemAvgMB: p.MemAvgMB, MemMaxMB: p.MemMaxMB, OomKills: p.OOMKills,
		})
	}
	return result, nil
}

// GetNodeTopConsumers returns the requested ranking of consumers on a Swarm node.
func (h *handler) GetNodeTopConsumers(
	ctx context.Context, params generated.GetNodeTopConsumersParams,
) (generated.GetNodeTopConsumersRes, error) {
	if h.profiles == nil {
		return nil, withStatusError(http.StatusNotFound, "node_journal_disabled",
			"node journal is not configured", errResourceProfilesDisabled)
	}
	window, err := domain.ParseResourceWindow(string(params.Window.Or("1h")))
	if err != nil {
		return nil, resourceProfileHTTPError(err)
	}
	response, err := h.profiles.GetNodeTopConsumers(
		ctx, params.NodeId, window, int(params.Limit.Or(domain.DefaultTopConsumersLimit)),
		domain.ConsumerSort(params.SortBy.Or("mem_max")),
	)
	if err != nil {
		return nil, resourceProfileHTTPError(err)
	}
	result := &generated.NodeTopConsumers{Containers: make([]generated.TopConsumer, 0, len(response.Containers))}
	if response.Headroom != nil {
		result.Headroom.SetTo(generated.NodeHeadroom(*response.Headroom))
	}
	for _, c := range response.Containers {
		result.Containers = append(result.Containers, generated.TopConsumer{
			Container: generated.ContainerMetadata(c.Container), MemMaxMB: c.MemMaxMB,
			CPUMax: c.CPUMax, OomKills: c.OOMKills,
		})
	}
	return result, nil
}

func resourceProfileHTTPError(err error) error {
	if errors.Is(err, swarm.ErrServiceNotFound) {
		return withStatusError(http.StatusNotFound, "service_not_found", "service not found", err)
	}
	if errors.Is(err, domain.ErrResourceProfileNotFound) {
		return withStatusError(http.StatusNotFound, "resource_profile_not_found", "resource profile not found", err)
	}
	return clusterJournalHTTPError(err)
}
