// Command seednodeincident manages incident fixtures in the isolated experiment store.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/google/uuid"
	nodejournalv1 "github.com/swarm-deploy/node-journal/pkg/grpc-api/nodejournal/v1"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	alertrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	messengerAlertID      = "388ecff5-af5e-42af-92de-1ab545ca104a"
	defaultIncidentAge    = 48 * time.Hour
	recoveryDelay         = 2 * time.Second
	containerDieOffset    = 20 * time.Second
	containerStartOffset  = 30 * time.Second
	verifyPreWindow       = time.Minute
	verifyPostWindow      = 5 * time.Minute
	verifySearchLimit     = 20
	operationTimeout      = 15 * time.Second
	containerExitCodeKill = int32(137)
	fixtureEventsPerNode  = 4
	fixtureStackName      = "testenv-whoami"
	fixtureServiceName    = "testenv-whoami_whoami"
	fixtureImage          = "traefik/whoami:v1.11.0"
)

type fixtureNode struct {
	alertID  string
	nodeID   string
	nodeName string
	short    string
}

var fixtureNodes = []fixtureNode{
	{
		alertID:  "testenv-node-disconnect-manager",
		nodeID:   "testenv-node-manager",
		nodeName: "manager-1",
		short:    "mgr",
	},
	{
		alertID:  "testenv-node-disconnect-worker-a",
		nodeID:   "testenv-node-worker-a",
		nodeName: "worker-1",
		short:    "wka",
	},
	{
		alertID:  "testenv-node-disconnect-worker-b",
		nodeID:   "testenv-node-worker-b",
		nodeName: "worker-2",
		short:    "wkb",
	},
}

type seedEvidence struct {
	// AlertIDs lists the seeded resolved alerts.
	AlertIDs []string `json:"alert_ids"`
	// NodeIDs lists nodes in a disconnect fixture.
	NodeIDs []string `json:"node_ids,omitempty"`
	// OpenedAt is the UTC timestamp when the incident was detected.
	OpenedAt time.Time `json:"opened_at"`
	// ResolvedAt is the UTC timestamp when the incident resolved.
	ResolvedAt time.Time `json:"resolved_at"`
	// EventsPerNode reports how many journal events were appended and verified per node.
	EventsPerNode int `json:"events_per_node,omitzero"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		_, _ = os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("seednodeincident", flag.ContinueOnError)
	messenger := fs.Bool("messenger", false, "manage the messenger alert instead of the node incident")
	openedAt := fs.String("opened-at", "", "RFC3339 time of the observed bot exit for the messenger fixture")
	action := fs.String("action", "seed", "seed or cleanup")
	dataDir := fs.String("data-dir", "", "directory containing swarm-deploy.sqlite")
	journalEndpoint := fs.String("journal-endpoint", "127.0.0.1:19090", "Node Journal gRPC endpoint")
	age := fs.Duration("age", defaultIncidentAge, "how far in the past the simulated outage occurred")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*dataDir) == "" {
		return errors.New("data-dir is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()

	db, err := storage.OpenSQLite(ctx, *dataDir)
	if err != nil {
		return fmt.Errorf("open sqlite: %w", err)
	}
	defer func() {
		_, _ = db.Exec(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
		_ = db.Close()
	}()

	switch strings.TrimSpace(*action) {
	case "cleanup":
		if *messenger {
			return deleteAlerts(ctx, db, messengerAlertID)
		}
		return cleanupAlerts(ctx, db)
	case "seed":
		var evidence seedEvidence
		if *messenger {
			evidence, err = seedMessenger(ctx, db, *openedAt)
		} else {
			if *age <= 0 {
				return errors.New("age must be positive")
			}
			opened := time.Now().UTC().Add(-*age).Truncate(time.Second)
			evidence, err = seedAll(ctx, db, strings.TrimSpace(*journalEndpoint), opened)
		}
		if err != nil {
			return err
		}
		encoded, marshalErr := json.Marshal(evidence)
		if marshalErr != nil {
			return fmt.Errorf("encode evidence: %w", marshalErr)
		}
		_, writeErr := os.Stdout.Write(append(encoded, '\n'))
		return writeErr
	default:
		return fmt.Errorf("unsupported action %q", *action)
	}
}

func seedMessenger(ctx context.Context, db storage.Database, openedAt string) (seedEvidence, error) {
	opened, err := time.Parse(time.RFC3339Nano, openedAt)
	if err != nil {
		return seedEvidence{}, fmt.Errorf("parse opened-at: %w", err)
	}
	if err = deleteAlerts(ctx, db, messengerAlertID); err != nil {
		return seedEvidence{}, err
	}
	recovered := opened.Add(time.Second)
	const kind = alertdomain.AlertKindMessengerUnavailable
	err = alertrepository.NewSQLStore(db).Create(ctx, alertdomain.Alert{
		ID: messengerAlertID, Fingerprint: alertdomain.MessengerFingerprint(kind, "telegram"),
		Kind: kind, ResourceType: alertdomain.ResourceTypeMessenger, ResourceID: "telegram",
		Title: "Messenger unavailable", Message: "Messenger connection failed", ErrorCode: "connection_failed",
		Status: alertdomain.AlertStatusResolved, Occurrences: 1, OpenedAt: opened, UpdatedAt: recovered,
		ResolvedAt: &recovered, OpenEventID: "evt-telegram-open", LatestEventID: "evt-telegram-recovered",
		Resolution: &alertdomain.AlertResolution{
			Reason: alertdomain.ResolutionReasonRecovered, Message: "Messenger connectivity recovered",
		},
	})
	if err != nil {
		return seedEvidence{}, fmt.Errorf("create messenger alert: %w", err)
	}
	return seedEvidence{AlertIDs: []string{messengerAlertID}, OpenedAt: opened, ResolvedAt: recovered}, nil
}

func seedAll(
	ctx context.Context,
	db storage.Database,
	journalEndpoint string,
	opened time.Time,
) (seedEvidence, error) {
	recovered := opened.Add(recoveryDelay)
	if err := seedAlerts(ctx, db, opened, recovered); err != nil {
		return seedEvidence{}, err
	}
	if err := seedJournalEndpoint(ctx, journalEndpoint, opened, recovered); err != nil {
		return seedEvidence{}, err
	}
	alertIDs := make([]string, 0, len(fixtureNodes))
	nodeIDs := make([]string, 0, len(fixtureNodes))
	for _, node := range fixtureNodes {
		alertIDs = append(alertIDs, node.alertID)
		nodeIDs = append(nodeIDs, node.nodeID)
	}
	return seedEvidence{
		AlertIDs:      alertIDs,
		NodeIDs:       nodeIDs,
		OpenedAt:      opened,
		ResolvedAt:    recovered,
		EventsPerNode: fixtureEventsPerNode,
	}, nil
}

func seedAlerts(ctx context.Context, db storage.Database, opened, recovered time.Time) error {
	if err := cleanupAlerts(ctx, db); err != nil {
		return err
	}
	store := alertrepository.NewSQLStore(db)
	for _, node := range fixtureNodes {
		resolvedAt := recovered
		alert := alertdomain.Alert{
			ID:            node.alertID,
			Fingerprint:   alertdomain.NodeDisconnectedFingerprint(node.nodeID),
			Kind:          alertdomain.AlertKindNodeDisconnected,
			ResourceType:  alertdomain.ResourceTypeNode,
			ResourceID:    node.nodeID,
			Status:        alertdomain.AlertStatusResolved,
			Title:         "Node disconnected",
			Message:       "Swarm node is not ready",
			Occurrences:   1,
			OpenedAt:      opened,
			UpdatedAt:     recovered,
			OpenEventID:   "evt-open-" + node.short,
			LatestEventID: "evt-resolve-" + node.short,
			ResolvedAt:    &resolvedAt,
			Resolution: &alertdomain.AlertResolution{
				Reason:  alertdomain.ResolutionReasonRecovered,
				Message: "Swarm node reconnected",
			},
		}
		if err := store.Create(ctx, alert); err != nil {
			return fmt.Errorf("create alert %s: %w", node.alertID, err)
		}
	}
	return nil
}

func cleanupAlerts(ctx context.Context, db storage.Database) error {
	ids := make([]any, 0, len(fixtureNodes))
	for _, node := range fixtureNodes {
		ids = append(ids, node.alertID)
	}
	return deleteAlerts(ctx, db, ids...)
}

func deleteAlerts(ctx context.Context, db storage.Database, ids ...any) error {
	query, args, err := db.Dialect().Delete("alerts").Prepared(true).
		Where(goqu.C("id").In(ids...)).ToSQL()
	if err != nil {
		return fmt.Errorf("build cleanup query: %w", err)
	}
	if _, err = db.Exec(ctx, query, args...); err != nil {
		return fmt.Errorf("delete fixture alerts: %w", err)
	}
	return nil
}

func seedJournalEndpoint(ctx context.Context, endpoint string, opened, recovered time.Time) error {
	if endpoint == "" {
		return errors.New("journal-endpoint is required")
	}
	conn, err := grpc.NewClient(endpoint, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("connect node journal: %w", err)
	}
	defer func() { _ = conn.Close() }()

	writer := nodejournalv1.NewJournalWriteServiceClient(conn)
	reader := nodejournalv1.NewJournalReadServiceClient(conn)
	return seedJournal(ctx, writer, reader, opened, recovered)
}

func seedJournal(
	ctx context.Context,
	writer nodejournalv1.JournalWriteServiceClient,
	reader nodejournalv1.JournalReadServiceClient,
	opened, recovered time.Time,
) error {
	for _, node := range fixtureNodes {
		producerID := uuid.NewString()
		events := buildNodeEvents(producerID, node, opened, recovered)
		_, err := writer.AppendEvents(ctx, &nodejournalv1.AppendEventsRequest{
			Producer: &nodejournalv1.ProducerMetadata{
				Id:           producerID,
				NodeId:       node.nodeID,
				NodeName:     node.nodeName,
				EngineId:     "testenv-engine-" + node.short,
				AgentVersion: "0.2.2",
			},
			Events: events,
		})
		if err != nil {
			return fmt.Errorf("append journal events for %s: %w", node.nodeID, err)
		}
		if err = verifyNodeEvents(ctx, reader, node.nodeID, opened, recovered); err != nil {
			return err
		}
	}
	return nil
}

func buildNodeEvents(
	producerID string,
	node fixtureNode,
	opened, recovered time.Time,
) []*nodejournalv1.IncomingEvent {
	exitCode := containerExitCodeKill
	events := []*nodejournalv1.IncomingEvent{
		{
			OccurredAt: timestamppb.New(opened),
			Source:     "docker_events",
			Scope:      "swarm",
			ObjectType: "node",
			Action:     "disconnected",
			ActorId:    node.nodeID,
			ActorName:  node.nodeName,
			Attributes: map[string]string{"previous_status": "ready", "status": "down"},
		},
		{
			OccurredAt: timestamppb.New(recovered),
			Source:     "docker_events",
			Scope:      "swarm",
			ObjectType: "node",
			Action:     "connected",
			ActorId:    node.nodeID,
			ActorName:  node.nodeName,
			Attributes: map[string]string{"previous_status": "down", "status": "ready"},
		},
		{
			OccurredAt:  timestamppb.New(opened.Add(containerDieOffset)),
			Source:      "docker_events",
			Scope:       "local",
			ObjectType:  "container",
			Action:      "die",
			ActorId:     "ctr-old-" + node.short,
			ActorName:   fixtureServiceName + ".1." + node.short,
			StackName:   fixtureStackName,
			ServiceName: fixtureServiceName,
			TaskId:      "task-old-" + node.short,
			TaskName:    fixtureServiceName + ".1",
			ContainerId: "ctr-old-" + node.short,
			Image:       fixtureImage,
			ExitCode:    &exitCode,
		},
		{
			OccurredAt:  timestamppb.New(opened.Add(containerStartOffset)),
			Source:      "docker_events",
			Scope:       "local",
			ObjectType:  "container",
			Action:      "start",
			ActorId:     "ctr-new-" + node.short,
			ActorName:   fixtureServiceName + ".1.new-" + node.short,
			StackName:   fixtureStackName,
			ServiceName: fixtureServiceName,
			TaskId:      "task-new-" + node.short,
			TaskName:    fixtureServiceName + ".1",
			ContainerId: "ctr-new-" + node.short,
			Image:       fixtureImage,
		},
	}
	for i, event := range events {
		seq := uint64(i + 1)
		event.Sequence = seq
		event.SourceEventId = sourceEventHash(producerID, seq)
	}
	return events
}

func verifyNodeEvents(
	ctx context.Context,
	reader nodejournalv1.JournalReadServiceClient,
	nodeID string,
	opened, recovered time.Time,
) error {
	resp, err := reader.SearchEvents(ctx, &nodejournalv1.SearchEventsRequest{
		From:        timestamppb.New(opened.Add(-verifyPreWindow)),
		To:          timestamppb.New(recovered.Add(verifyPostWindow)),
		NodeIds:     []string{nodeID},
		ObjectTypes: []string{"node", "container"},
		SortOrder:   nodejournalv1.SortOrder_SORT_ORDER_ASC,
		Limit:       verifySearchLimit,
	})
	if err != nil {
		return fmt.Errorf("verify journal events for %s: %w", nodeID, err)
	}
	if len(resp.GetEvents()) < fixtureEventsPerNode {
		return fmt.Errorf(
			"expected at least %d journal events for %s, got %d",
			fixtureEventsPerNode, nodeID, len(resp.GetEvents()),
		)
	}
	return nil
}

func sourceEventHash(producerID string, seq uint64) *string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s:%d", producerID, seq))
	encoded := hex.EncodeToString(sum[:])
	return &encoded
}
