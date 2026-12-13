// Package grpcclient adapts the Cron Controller gRPC service to the Cron domain ports.
package grpcclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	pb "github.com/swarm-deploy/cron-controller/pkg/grpc-api/croncontroller/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
)

const rpcTimeout = 10 * time.Second
const logsTimeout = 30 * time.Second

// Client implements the Cron domain ports over a gRPC connection.
type Client struct {
	conn *grpc.ClientConn
	api  pb.CronControllerServiceClient
}

var _ domain.Client = (*Client)(nil)

// New validates optional TLS material and creates a non-blocking gRPC channel.
func New(cfg config.CronSpec) (*Client, error) {
	creds := insecure.NewCredentials()
	if cfg.TLS.Enabled() {
		tlsConfig, err := clientTLS(cfg.TLS)
		if err != nil {
			return nil, err
		}
		creds = credentials.NewTLS(tlsConfig)
	}
	conn, err := grpc.NewClient(cfg.Endpoint, grpc.WithTransportCredentials(creds))
	if err != nil {
		return nil, fmt.Errorf("create cron gRPC channel: %w", err)
	}
	return &Client{conn: conn, api: pb.NewCronControllerServiceClient(conn)}, nil
}

func clientTLS(cfg config.CronTLSSpec) (*tls.Config, error) {
	serverName := strings.TrimSpace(cfg.ServerName)
	if serverName == "" {
		return nil, errors.New("cron.tls.serverName is required")
	}
	ca, err := os.ReadFile(cfg.CAFile) // #nosec G304 -- The operator configures the trust bundle location.
	if err != nil {
		return nil, fmt.Errorf("read cron.tls.caFile: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("cron.tls.caFile does not contain a valid CA certificate")
	}
	pair, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("load cron.tls.certFile and cron.tls.keyFile: %w", err)
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		RootCAs:      roots,
		ServerName:   serverName,
		Certificates: []tls.Certificate{pair},
	}, nil
}

// Close releases the gRPC channel.
func (c *Client) Close() error { return c.conn.Close() }

// ListJobs returns discovered jobs and their latest run summaries.
func (c *Client) ListJobs(ctx context.Context) (domain.ListJobsResult, error) {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	response, err := c.api.ListJobs(ctx, &pb.ListJobsRequest{})
	if err != nil {
		return domain.ListJobsResult{}, translateError(err)
	}
	return mapListJobsResponse(response), nil
}

// ListRuns returns matching history, coverage, and a query-bound cursor.
func (c *Client) ListRuns(ctx context.Context, query domain.ListRunsQuery) (domain.ListRunsResult, error) {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	response, err := c.api.ListRuns(ctx, &pb.ListRunsRequest{
		JobId: query.JobID, StackName: query.StackName, ServiceName: query.ServiceName,
		Statuses: query.Statuses, TriggerSources: query.TriggerSources, From: wireTimestamp(query.From),
		To: wireTimestamp(query.To), FieldName: query.FieldName, FieldType: query.FieldType,
		FieldValue: query.FieldValue, PageSize: query.PageSize, Cursor: query.Cursor,
	})
	if err != nil {
		return domain.ListRunsResult{}, translateError(err)
	}
	return mapListRunsResponse(response), nil
}

// GetRun returns a run with tasks, rerun links, and its first artifact page.
func (c *Client) GetRun(ctx context.Context, runID string) (domain.RunDetails, error) {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	response, err := c.api.GetRun(ctx, &pb.GetRunRequest{RunId: runID})
	if err != nil {
		return domain.RunDetails{}, translateError(err)
	}
	return mapGetRunResponse(response), nil
}

// ListRunArtifacts returns a filtered page of projected fields and artifact origins.
func (c *Client) ListRunArtifacts(
	ctx context.Context,
	runID string,
	query domain.ArtifactsQuery,
) (domain.ListArtifactsResult, error) {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	response, err := c.api.ListRunArtifacts(ctx, &pb.ListRunArtifactsRequest{
		RunId: runID, FieldName: query.FieldName, FieldType: query.FieldType,
		FieldValue: query.FieldValue, PageSize: query.PageSize, Cursor: query.Cursor,
	})
	if err != nil {
		return domain.ListArtifactsResult{}, translateError(err)
	}
	return mapListRunArtifactsResponse(response), nil
}

// GetTaskLogs returns a bounded log tail for an attributed task.
func (c *Client) GetTaskLogs(ctx context.Context, runID, taskID string, tail int32) (domain.TaskLogs, error) {
	ctx, cancel := context.WithTimeout(ctx, logsTimeout)
	defer cancel()
	response, err := c.api.GetTaskLogs(ctx, &pb.GetTaskLogsRequest{RunId: runID, TaskId: taskID, Tail: tail})
	if err != nil {
		return domain.TaskLogs{}, translateError(err)
	}
	return mapGetTaskLogsResponse(response), nil
}

// GetLaunchPreview returns allowlisted launch inputs and the admission decision.
func (c *Client) GetLaunchPreview(ctx context.Context, jobID, rerunOf string) (domain.LaunchPreview, error) {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	response, err := c.api.GetLaunchPreview(ctx, &pb.GetLaunchPreviewRequest{JobId: jobID, RerunOf: rerunOf})
	if err != nil {
		return domain.LaunchPreview{}, translateError(err)
	}
	return mapGetLaunchPreviewResponse(response), nil
}

// StartRun submits an idempotent launch using the previewed service revision.
func (c *Client) StartRun(ctx context.Context, request domain.StartRunRequest) (domain.Run, error) {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	response, err := c.api.StartRun(ctx, &pb.StartRunRequest{
		JobId: request.JobID, RerunOf: request.RerunOf, ServiceId: request.ServiceID,
		ServiceVersion: request.ServiceVersion, Actor: request.Actor, Source: request.Source,
		IdempotencyKey: request.IdempotencyKey,
	})
	if err != nil {
		return domain.Run{}, translateError(err)
	}
	return mapRun(response.GetRun()), nil
}

// ResolveRun submits an idempotent release of an uncertain slot.
func (c *Client) ResolveRun(ctx context.Context, request domain.ResolveRunRequest) (domain.Run, error) {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	response, err := c.api.ResolveRun(ctx, &pb.ResolveRunRequest{
		RunId: request.RunID, ServiceId: request.ServiceID, ServiceVersion: request.ServiceVersion,
		ServiceRemoved: request.ServiceRemoved, Actor: request.Actor, Reason: request.Reason,
		IdempotencyKey: request.IdempotencyKey,
	})
	if err != nil {
		return domain.Run{}, translateError(err)
	}
	return mapRun(response.GetRun()), nil
}
