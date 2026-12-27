package handlers

import (
	"context"
	"math"
	"sort"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/history"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	resourcegraph "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/graph"
	resourcenetwork "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/network"
	secretmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secretservice"
	servicemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	serviceType "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/stype"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/utils"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	webroute "github.com/swarm-deploy/webroute/api"
)

const (
	dockerLabelPrefix      = "com.docker."
	swarmDeployLabelPrefix = "org.swarm-deploy"
)

func (h *handler) listStacks(ctx context.Context, snapshot model.Runtime) ([]generated.StackView, error) {
	stacks := h.stackProvider.Stacks()
	mapped := make([]generated.StackView, 0, len(stacks))
	for _, stackCfg := range stacks {
		item, err := h.stackView(ctx, stackCfg, snapshot)
		if err != nil {
			return nil, err
		}
		mapped = append(mapped, item)
	}

	if h.deletions != nil {
		requests, err := h.deletions.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range requests {
			if _, ok := snapshot.Stacks[r.Stack]; !ok {
				continue
			}
			item, viewErr := h.stackView(ctx, config.StackSpec{Name: r.Stack}, snapshot)
			if viewErr != nil {
				return nil, viewErr
			}
			item.DeletionID = generated.NewOptString(r.ID)
			item.DeletionStatus = generated.NewOptString(r.Status)
			mapped = append(mapped, item)
		}
	}
	return mapped, nil
}

// stackView applies the same runtime and pause projection to list and detail reads.
func (h *handler) stackView(
	ctx context.Context, stackCfg config.StackSpec, snapshot model.Runtime,
) (generated.StackView, error) {
	stackSnapshot, exists := snapshot.Stacks[stackCfg.Name]
	item := toGeneratedStack(stackCfg, stackSnapshot, exists)
	paused := 0
	stackPauseActive := false
	if h.syncPauses != nil {
		pauseState, err := h.syncPauses.GetStack(ctx, stackCfg.Name)
		if err != nil {
			return generated.StackView{}, err
		}
		paused = len(pauseState.EffectivelyPausedServices)
		stackPauseActive = pauseState.StackPause != nil
		if stackCfg.ComposeFile == "" && !stackPauseActive {
			// A direct pause still blocks deletion after its service leaves runtime.
			paused = len(pauseState.ServicePauses)
		}
	}
	item.EffectivelyPausedServices = generated.NewOptInt(paused)
	item.StackPauseActive = generated.NewOptBool(stackPauseActive)
	return item, nil
}

func toGeneratedStack(stackCfg config.StackSpec, stack model.Stack, exists bool) generated.StackView {
	status := generated.StackStatus{}
	if exists {
		stackStatus := stack.Status
		if stackStatus.Synced == 0 && stackStatus.OutOfSynced == 0 && len(stack.Services) > 0 {
			stackStatus = model.NewStackStatus(stack.Services)
		}

		status = generated.StackStatus{
			Synced:      int64(stackStatus.Synced),
			OutOfSynced: int64(stackStatus.OutOfSynced),
		}
	}

	mapped := generated.StackView{
		Name:        stackCfg.Name,
		ComposeFile: stackCfg.ComposeFile,
		Status:      status,
		LastError:   httpresponse.OptString(stack.LastError),
		LastCommit:  httpresponse.OptString(stack.LastCommit),
		LastDeployAt: httpresponse.OptDateTime(
			stack.LastDeployAt,
		),
		SourceDigest: httpresponse.OptString(stack.SourceDigest),
	}

	return mapped
}

func toGeneratedServiceStatusFromInfo(
	serviceInfo servicemodel.Info,
	resolvedSecrets []secretservice.ResolvedSecret,
) *generated.ServiceStatusResponse {
	spec := serviceInfo.Spec
	if spec.Image == "" {
		spec.Image = serviceInfo.Image
	}

	return &generated.ServiceStatusResponse{
		Stack:   serviceInfo.Stack,
		Service: serviceInfo.Name,
		Spec:    toGeneratedServiceSpec(spec, resolvedSecrets),
		Links:   toGeneratedServiceLinks(serviceInfo.Links),
	}
}

func toGeneratedServiceLinks(links []servicemodel.Link) []generated.ServiceLink {
	mapped := make([]generated.ServiceLink, 0, len(links))
	for _, link := range links {
		mapped = append(mapped, generated.ServiceLink{
			Type: link.Type,
			URL:  link.URL,
		})
	}

	return mapped
}

func toGeneratedServiceRealtimeTasks(
	tasks []swarm.ServiceTask,
	nodeMap map[string]clusterdomain.Node,
) []generated.ServiceRealtimeTask {
	mapped := make([]generated.ServiceRealtimeTask, 0, len(tasks))
	for _, task := range tasks {
		item := generated.ServiceRealtimeTask{
			ID:           task.ID,
			Slot:         int64(task.Slot),
			Node:         task.Node,
			DesiredState: string(task.DesiredState),
			CurrentState: string(task.CurrentState),
			ContainerID:  task.ContainerID,
		}
		if !task.CreatedAt.IsZero() {
			item.CreatedAt = generated.NewOptDateTime(task.CreatedAt)
		}
		if !task.UpdatedAt.IsZero() {
			item.UpdatedAt = generated.NewOptDateTime(task.UpdatedAt)
		}
		if node, nodeExists := nodeMap[task.Node]; nodeExists {
			item.NodeName = generated.NewOptString(node.Hostname)
		}
		if task.Error != "" {
			item.Error = generated.NewOptString(task.Error)
		}
		if task.ExitCode != nil {
			item.ExitCode = generated.NewOptInt64(int64(*task.ExitCode))
		}
		mapped = append(mapped, item)
	}

	return mapped
}

func toGeneratedServiceSpec(
	spec swarm.ServiceSpec,
	resolvedSecrets []secretservice.ResolvedSecret,
) generated.ServiceSpecResponse {
	mapped := generated.ServiceSpecResponse{
		Image:             spec.Image,
		Mode:              spec.Mode,
		Replicas:          toInt64FromUint64(spec.Replicas),
		RequestedRAMBytes: spec.RequestedRAMBytes,
		RequestedCPUNano:  spec.RequestedCPUNano,
		LimitRAMBytes:     spec.LimitRAMBytes,
		LimitCPUNano:      spec.LimitCPUNano,
		Secrets:           toGeneratedServiceSpecSecrets(resolvedSecrets),
		Network:           toGeneratedServiceSpecNetworks(spec.Network),
	}
	for _, config := range spec.Configs {
		mapped.Configs = append(mapped.Configs, generated.ServiceSpecResponseConfigsItem{
			ConfigID:   httpresponse.OptString(config.ConfigID),
			ConfigName: config.ConfigName,
			Target:     httpresponse.OptString(config.Target),
		})
	}

	if len(spec.Labels) > 0 { //nolint:nestif // nn
		dockerLabels := make(generated.ServiceSpecLabelGroupResponse)
		swarmDeployLabels := make(generated.ServiceSpecLabelGroupResponse)
		customLabels := make(generated.ServiceSpecLabelGroupResponse)

		for key, value := range spec.Labels {
			if strings.HasPrefix(key, dockerLabelPrefix) {
				dockerLabels[key] = value
				continue
			}
			if strings.HasPrefix(key, swarmDeployLabelPrefix) {
				swarmDeployLabels[key] = value
				continue
			}

			customLabels[key] = value
		}

		groupedLabels := generated.ServiceSpecLabelsResponse{}
		if len(dockerLabels) > 0 {
			groupedLabels.Docker = generated.NewOptServiceSpecLabelGroupResponse(dockerLabels)
		}
		if len(swarmDeployLabels) > 0 {
			groupedLabels.SwarmDeploy = generated.NewOptServiceSpecLabelGroupResponse(swarmDeployLabels)
		}
		if len(customLabels) > 0 {
			groupedLabels.Custom = generated.NewOptServiceSpecLabelGroupResponse(customLabels)
		}
		if groupedLabels.Docker.IsSet() || groupedLabels.SwarmDeploy.IsSet() || groupedLabels.Custom.IsSet() {
			mapped.Labels = generated.NewOptServiceSpecLabelsResponse(groupedLabels)
		}
	}

	return mapped
}

func toGeneratedServiceSpecSecrets(secrets []secretservice.ResolvedSecret) []generated.ServiceSpecSecretResponse {
	if len(secrets) == 0 {
		return nil
	}

	mapped := make([]generated.ServiceSpecSecretResponse, 0, len(secrets))
	for _, resolved := range secrets {
		secret := resolved.Reference
		item := generated.ServiceSpecSecretResponse{
			SecretName: secret.SecretName,
		}
		if secret.SecretID != "" {
			item.SecretID = generated.NewOptString(secret.SecretID)
		}
		if secret.Target != "" {
			item.Target = generated.NewOptString(secret.Target)
		}
		if resolved.Secret != nil {
			item.Secret = generated.NewOptSecretInfo(toGeneratedSecret(*resolved.Secret, nil))
		}
		mapped = append(mapped, item)
	}

	return mapped
}

func toGeneratedServiceSpecNetworks(networks []swarm.ServiceNetwork) []generated.ServiceSpecNetworkResponse {
	if len(networks) == 0 {
		return nil
	}

	mapped := make([]generated.ServiceSpecNetworkResponse, 0, len(networks))
	for _, network := range networks {
		mapped = append(mapped, generated.ServiceSpecNetworkResponse{
			Target:  network.Target,
			Aliases: cloneStringSlice(network.Aliases),
		})
	}

	return mapped
}

func toGeneratedEvents(entries []history.Entry) []generated.EventHistoryItem {
	mapped := make([]generated.EventHistoryItem, 0, len(entries))
	for _, entry := range entries {
		mapped = append(mapped, toGeneratedEvent(entry))
	}

	return mapped
}

func toGeneratedEvent(entry history.Entry) generated.EventHistoryItem {
	item := generated.EventHistoryItem{
		ID: entry.ID, Type: entry.Type.String(), Severity: toGeneratedEventSeverity(entry.Severity),
		Category: toGeneratedEventCategory(entry.Category), CreatedAt: entry.CreatedAt, Message: entry.Message,
	}
	if len(entry.Details) > 0 {
		details := make(map[string]string, len(entry.Details))
		for key, value := range entry.Details {
			details[key] = value
		}
		item.Details = generated.NewOptEventHistoryItemDetails(details)
	}
	return item
}

func toGeneratedEventSeverity(severity events.Severity) generated.EventSeverity {
	switch severity {
	case events.SeverityWarn:
		return generated.EventSeverityWarn
	case events.SeverityError:
		return generated.EventSeverityError
	case events.SeverityAlert:
		return generated.EventSeverityAlert
	case events.SeverityInfo:
		fallthrough
	default:
		return generated.EventSeverityInfo
	}
}

func toGeneratedEventCategory(category events.Category) generated.EventCategory {
	switch category {
	case events.CategorySecurity:
		return generated.EventCategorySecurity
	case events.CategorySwarm:
		return generated.EventCategorySwarm
	case events.CategorySync:
		fallthrough
	default:
		return generated.EventCategorySync
	}
}

func toGeneratedGraph(graph resourcegraph.Graph) *generated.GraphResponse {
	return &generated.GraphResponse{
		Nodes: toGeneratedGraphNodes(graph.Nodes),
	}
}

func toGeneratedGraphNodes(nodes []resourcegraph.Node) []generated.GraphNode {
	if len(nodes) == 0 {
		return []generated.GraphNode{}
	}

	mapped := make([]generated.GraphNode, 0, len(nodes))
	for _, node := range nodes {
		mapped = append(mapped, toGeneratedGraphNode(node))
	}

	return mapped
}

func toGeneratedGraphNode(node resourcegraph.Node) generated.GraphNode {
	mapped := generated.GraphNode{
		Name: node.Name,
		Kind: toGeneratedGraphNodeKind(node.Kind),
	}

	if len(node.Endpoints) > 0 {
		mapped.Endpoints = append(mapped.Endpoints, node.Endpoints...)
	}
	if len(node.Depends) > 0 {
		mapped.Depends = append(mapped.Depends, node.Depends...)
	}

	return mapped
}

func toGeneratedGraphNodeKind(kind resourcegraph.Kind) generated.GraphNodeKind {
	switch kind {
	case resourcegraph.KindApplication:
		return generated.GraphNodeKindApplication
	case resourcegraph.KindMonitoring:
		return generated.GraphNodeKindMonitoring
	case resourcegraph.KindDelivery:
		return generated.GraphNodeKindDelivery
	case resourcegraph.KindReverseProxy:
		return generated.GraphNodeKindReverseProxy
	case resourcegraph.KindDatabase:
		return generated.GraphNodeKindDatabase
	case resourcegraph.KindSecretManager:
		return generated.GraphNodeKindSecretManager
	case resourcegraph.KindCronManager:
		return generated.GraphNodeKindCronManager
	case resourcegraph.KindDeploymentManagementSystem:
		return generated.GraphNodeKindDeploymentManagementSystem
	case resourcegraph.KindMCP:
		return generated.GraphNodeKindMcp
	default:
		return generated.GraphNodeKindApplication
	}
}

func toGeneratedServiceInfos(services []servicemodel.Info, runtime model.Runtime) []generated.ServiceInfo {
	mapped := make([]generated.ServiceInfo, 0, len(services))
	for _, serviceInfo := range services {
		mapped = append(mapped, toGeneratedServiceInfo(serviceInfo, runtime))
	}
	return mapped
}

func toGeneratedServiceInfo(serviceInfo servicemodel.Info, runtime model.Runtime) generated.ServiceInfo {
	return generated.ServiceInfo{
		DockerID: serviceInfo.DockerID, FullName: serviceInfo.FullName, Managed: serviceInfo.Managed,
		Name:          serviceInfo.Name,
		Stack:         serviceInfo.Stack,
		SyncStatus:    toGeneratedServiceSyncStatus(serviceInfo, runtime),
		SyncError:     toGeneratedServiceSyncError(serviceInfo, runtime),
		Type:          toGeneratedServiceType(serviceInfo.Type),
		TypeTitle:     serviceType.Title(serviceInfo.Type),
		Image:         serviceInfo.Image,
		ImageVersion:  utils.ImageVersion(serviceInfo.Image),
		RepositoryURL: httpresponse.OptString(serviceInfo.RepositoryURL),
		Description:   httpresponse.OptString(serviceInfo.Description),
		WebRoutes:     toGeneratedWebRoutes(serviceInfo.WebRoutes),
	}
}

func toGeneratedServiceSyncStatus(serviceInfo servicemodel.Info, runtime model.Runtime) generated.ServiceSyncStatus {
	stackState, exists := runtime.Stacks[serviceInfo.Stack]
	if !exists {
		return generated.ServiceSyncStatusUnknown
	}

	serviceState, exists := stackState.Services[serviceInfo.Name]
	if !exists {
		return generated.ServiceSyncStatusUnknown
	}

	switch serviceState.SyncStatus {
	case model.SyncStatusSynced:
		return generated.ServiceSyncStatusSynced
	case model.SyncStatusOutOfSync:
		return generated.ServiceSyncStatusOutOfSync
	default:
		return generated.ServiceSyncStatusUnknown
	}
}

func toGeneratedServiceSyncError(serviceInfo servicemodel.Info, runtime model.Runtime) generated.OptString {
	stackState, exists := runtime.Stacks[serviceInfo.Stack]
	if !exists {
		return generated.OptString{}
	}

	serviceState, exists := stackState.Services[serviceInfo.Name]
	if !exists {
		return generated.OptString{}
	}

	syncError := strings.TrimSpace(serviceState.SyncError)
	if syncError == "" {
		return generated.OptString{}
	}

	return generated.NewOptString(syncError)
}

func toGeneratedWebRoutes(routes []webroute.WebRoute) []generated.WebRoute {
	if len(routes) == 0 {
		return nil
	}

	mapped := make([]generated.WebRoute, 0, len(routes))
	for _, address := range servicemodel.PublicRouteAddresses(routes) {
		mapped = append(mapped, generated.WebRoute{
			Domain:  address.Domain,
			Address: address.Address,
			Port:    address.Port,
		})
	}

	return mapped
}

func toGeneratedNodes(nodes []clusterdomain.Node) []generated.NodeInfo {
	mapped := make([]generated.NodeInfo, 0, len(nodes))
	for _, node := range nodes {
		mapped = append(mapped, generated.NodeInfo{
			ID:                   node.ID,
			Hostname:             node.Hostname,
			Status:               node.Status,
			Availability:         node.Availability,
			ManagerStatus:        string(node.ManagerStatus),
			EngineVersion:        node.EngineVersion,
			PlatformOs:           node.PlatformOS,
			PlatformArchitecture: node.PlatformArchitecture,
			Addr:                 node.Addr,
			CPUNano:              node.CPUNano,
			MemoryBytes:          node.MemoryBytes,
		})
		last := &mapped[len(mapped)-1]
		if len(node.Labels) > 0 {
			last.Labels = generated.NewOptNodeInfoLabels(cloneStringMap(node.Labels))
		}
	}

	return mapped
}

func toGeneratedNetworks(networks []resourcenetwork.Info) []generated.NetworkInfo {
	mapped := make([]generated.NetworkInfo, 0, len(networks))
	for _, network := range networks {
		mapped = append(mapped, toGeneratedNetwork(network))
	}

	return mapped
}

func toGeneratedNetwork(network resourcenetwork.Info) generated.NetworkInfo {
	item := generated.NetworkInfo{
		ID:         network.ID,
		Name:       network.Name,
		Scope:      network.Scope,
		Driver:     network.Driver,
		Internal:   network.Internal,
		Attachable: network.Attachable,
		Ingress:    network.Ingress,
		CreatedAt:  httpresponse.OptDateTime(network.CreatedAt),
		EnableIpv4: generated.NewOptBool(network.EnableIPv4),
		EnableIpv6: generated.NewOptBool(network.EnableIPv6),
		ConfigOnly: generated.NewOptBool(network.ConfigOnly),
		ConfigFrom: httpresponse.OptString(network.ConfigFrom),
		IpamDriver: httpresponse.OptString(network.IPAMDriver),
	}
	if network.Stack != "" {
		item.SetStackName(generated.NewOptString(network.Stack))
	}
	item.Managed = network.Managed
	if network.Labels != nil {
		item.Labels = generated.NewOptNetworkInfoLabels(cloneStringMap(network.Labels))
	}
	if len(network.Options) > 0 {
		item.Options = generated.NewOptNetworkInfoOptions(cloneStringMap(network.Options))
	}
	for _, pool := range network.IPAM {
		mappedPool := generated.NetworkInfoIpamItem{
			Subnet:  httpresponse.OptString(pool.Subnet),
			Gateway: httpresponse.OptString(pool.Gateway),
			IPRange: httpresponse.OptString(pool.IPRange),
		}
		if len(pool.AuxAddresses) > 0 {
			mappedPool.AuxAddresses = generated.NewOptNetworkInfoIpamItemAuxAddresses(cloneStringMap(pool.AuxAddresses))
		}
		item.Ipam = append(item.Ipam, mappedPool)
	}

	for _, service := range network.Services {
		item.Services = append(item.Services, generated.NetworkServiceInfo{
			Name: service.Name,
			Vip:  httpresponse.OptString(service.VIP),
		})
	}

	peers := append([]resourcenetwork.Peer(nil), network.Peers...)
	sort.Slice(peers, func(i, j int) bool {
		if peers[i].Name == peers[j].Name {
			return peers[i].IP < peers[j].IP
		}
		return peers[i].Name < peers[j].Name
	})
	for _, peer := range peers {
		item.Peers = append(item.Peers, generated.NetworkPeerInfo{Name: peer.Name, IP: peer.IP})
	}

	return item
}

func toGeneratedSecrets(secrets []secretservice.SecretWithUsage) []generated.SecretInfo {
	mapped := make([]generated.SecretInfo, 0, len(secrets))
	for _, item := range secrets {
		mapped = append(mapped, toGeneratedSecret(item.Secret, item.UsedBy))
	}

	return mapped
}

func toGeneratedSecret(secret secretmodel.Secret, usedBy []secretservice.ServiceUsage) generated.SecretInfo {
	return generated.SecretInfo{
		ID:          secret.ID,
		Name:        secret.Name,
		Description: httpresponse.OptString(secret.Description),
		VersionID:   toInt64FromUint64(secret.VersionID),
		CreatedAt:   secret.CreatedAt,
		External:    toGeneratedSecretExternal(secret.ExternalPath, secret.ExternalVersionID),
		UsedBy:      toGeneratedSecretServiceUsages(usedBy),
	}
}

func toGeneratedSecretServiceUsages(usages []secretservice.ServiceUsage) []generated.SecretServiceUsage {
	mapped := make([]generated.SecretServiceUsage, 0, len(usages))
	for _, usage := range usages {
		item := generated.SecretServiceUsage{
			Stack:   usage.Stack,
			Service: usage.Service,
		}
		if usage.Target != "" {
			item.Target = generated.NewOptString(usage.Target)
		}
		mapped = append(mapped, item)
	}

	return mapped
}

func toGeneratedSecretExternal(path string, versionID string) generated.OptSecretExternalInfo {
	external := generated.SecretExternalInfo{}
	hasExternalData := false

	if path != "" {
		external.Path = generated.NewOptString(path)
		hasExternalData = true
	}

	if versionID != "" {
		external.VersionID = generated.NewOptString(versionID)
		hasExternalData = true
	}

	if !hasExternalData {
		return generated.OptSecretExternalInfo{}
	}

	return generated.NewOptSecretExternalInfo(external)
}

func toGeneratedServiceType(typ serviceType.Type) generated.ServiceInfoType {
	switch typ {
	case serviceType.Application:
		return generated.ServiceInfoTypeApplication
	case serviceType.Monitoring:
		return generated.ServiceInfoTypeMonitoring
	case serviceType.Delivery:
		return generated.ServiceInfoTypeDelivery
	case serviceType.ReverseProxy:
		return generated.ServiceInfoTypeReverseProxy
	case serviceType.Database:
		return generated.ServiceInfoTypeDatabase
	case serviceType.SecretManager:
		return generated.ServiceInfoTypeSecretManager
	case serviceType.CronManager:
		return generated.ServiceInfoTypeCronManager
	case serviceType.DeploymentManagementSystem:
		return generated.ServiceInfoTypeDeploymentManagementSystem
	case serviceType.MCP:
		return generated.ServiceInfoTypeMcp
	default:
		return generated.ServiceInfoTypeApplication
	}
}

func cloneStringSlice(values []string) []string {
	if len(values) == 0 {
		return nil
	}

	out := make([]string, len(values))
	copy(out, values)

	return out
}

func cloneStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}

	out := make(map[string]string, len(values))
	for key, value := range values {
		out[key] = value
	}

	return out
}

func toInt64FromUint64(value uint64) int64 {
	if value > math.MaxInt64 {
		return math.MaxInt64
	}

	return int64(value)
}
