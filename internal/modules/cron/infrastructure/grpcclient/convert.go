package grpcclient

import (
	"time"

	pb "github.com/swarm-deploy/cron-controller/pkg/grpc-api/croncontroller/v1"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
)

func mapListJobsResponse(msg *pb.ListJobsResponse) domain.ListJobsResult {
	return domain.ListJobsResult{
		Jobs:            convertSlice(msg.GetJobs(), mapJob),
		LastReconcileAt: timestamp(msg.GetLastReconcileAt()),
	}
}

func mapJob(msg *pb.Job) domain.Job {
	return domain.Job{
		JobID:            msg.GetJobId(),
		ServiceName:      msg.GetServiceName(),
		StackName:        msg.GetStackName(),
		CurrentServiceID: msg.GetCurrentServiceId(),
		ServiceExists:    msg.GetServiceExists(),
		Active:           msg.GetActive(),
		ScheduleExpr:     msg.GetScheduleExpr(),
		EffectiveTZ:      msg.GetEffectiveTz(),
		NextDueAt:        timestamp(msg.GetNextDueAt()),
		NextDueTimes:     convertSlice(msg.GetNextDueTimes(), timestampValue),
		SpecError:        msg.GetSpecError(),
		MappingError:     msg.GetMappingError(),
		Blocked:          msg.GetBlocked(),
		BlockReason:      msg.GetBlockReason(),
		BlockingRunID:    msg.GetBlockingRunId(),
		LastRun:          mapOptional(msg.GetLastRun(), mapRun),
		LastSuccessRun:   mapOptional(msg.GetLastSuccessRun(), mapRun),
		ObservedVersion:  msg.ObservedVersion,
		LastReconcileAt:  timestamp(msg.GetLastReconcileAt()),
	}
}

func mapRun(msg *pb.Run) domain.Run {
	return domain.Run{
		RunID:            msg.GetRunId(),
		JobID:            msg.GetJobId(),
		ServiceID:        msg.GetServiceId(),
		SpecSummary:      mapOptional(msg.GetSpecSummary(), mapSpecSummary),
		ScheduleExpr:     msg.GetScheduleExpr(),
		EffectiveTZ:      msg.GetEffectiveTz(),
		TriggerSource:    msg.GetTriggerSource(),
		Actor:            msg.GetActor(),
		RerunOf:          msg.GetRerunOf(),
		Stage:            msg.GetStage(),
		Status:           msg.GetStatus(),
		Reason:           msg.GetReason(),
		HoldsSlot:        msg.GetHoldsSlot(),
		BlockingRunID:    msg.GetBlockingRunId(),
		CollectionStatus: msg.GetCollectionStatus(),
		CollectionReason: msg.GetCollectionReason(),
		ScheduledAt:      timestamp(msg.GetScheduledAt()),
		StartedAt:        timestamp(msg.GetStartedAt()),
		FinishedAt:       timestamp(msg.GetFinishedAt()),
		CreatedAt:        timestamp(msg.GetCreatedAt()),
		UpdatedAt:        timestamp(msg.GetUpdatedAt()),
	}
}

func mapSpecSummary(msg *pb.SpecSummary) domain.SpecSummary {
	return domain.SpecSummary{
		ServiceID:              msg.GetServiceId(),
		ServiceVersion:         msg.GetServiceVersion(),
		Image:                  msg.GetImage(),
		ImageDigest:            msg.GetImageDigest(),
		Mode:                   msg.GetMode(),
		Replicas:               msg.Replicas,
		RestartPolicyCondition: msg.GetRestartPolicyCondition(),
		UpdateFailureAction:    msg.GetUpdateFailureAction(),
		Schedule:               msg.GetSchedule(),
		EffectiveTZ:            msg.GetEffectiveTz(),
		RulesSource:            msg.GetRulesSource(),
		OutputFields:           msg.GetOutputFields(),
		EnvCount:               msg.GetEnvCount(),
		ArgsCount:              msg.GetArgsCount(),
		MountsCount:            msg.GetMountsCount(),
		SecretsCount:           msg.GetSecretsCount(),
		ConfigsCount:           msg.GetConfigsCount(),
	}
}

func mapListRunsResponse(msg *pb.ListRunsResponse) domain.ListRunsResult {
	return domain.ListRunsResult{
		Runs:            convertSlice(msg.GetRuns(), mapRun),
		NextCursor:      msg.GetNextCursor(),
		ScheduleGaps:    convertSlice(msg.GetScheduleGaps(), mapScheduleGap),
		Coverage:        mapOptional(msg.GetCoverage(), mapCoverage),
		LastReconcileAt: timestamp(msg.GetLastReconcileAt()),
	}
}

func mapScheduleGap(msg *pb.ScheduleGap) domain.ScheduleGap {
	return domain.ScheduleGap{
		JobID:  msg.GetJobId(),
		From:   timestamp(msg.GetFrom()),
		To:     timestamp(msg.GetTo()),
		Count:  msg.Count,
		Reason: msg.GetReason(),
	}
}

func mapCoverage(msg *pb.Coverage) domain.Coverage {
	return domain.Coverage{
		IncompleteObservations: msg.GetIncompleteObservations(),
		UnmappedJobs:           msg.GetUnmappedJobs(),
		PendingCollections:     msg.GetPendingCollections(),
		LastIncompleteAt:       timestamp(msg.GetLastIncompleteAt()),
	}
}

func mapGetRunResponse(msg *pb.GetRunResponse) domain.RunDetails {
	return domain.RunDetails{
		Run:                   mapOptional(msg.GetRun(), mapRun),
		Tasks:                 convertSlice(msg.GetTasks(), mapRunTask),
		Reruns:                convertSlice(msg.GetReruns(), mapRun),
		OriginalRun:           mapOptional(msg.GetOriginalRun(), mapRun),
		Artifacts:             convertSlice(msg.GetArtifacts(), mapArtifact),
		ArtifactsNextCursor:   msg.GetArtifactsNextCursor(),
		CanResolve:            msg.GetCanResolve(),
		ResolveBlockReason:    msg.GetResolveBlockReason(),
		CurrentServiceID:      msg.GetCurrentServiceId(),
		CurrentServiceVersion: msg.CurrentServiceVersion,
		ServiceRemoved:        msg.GetServiceRemoved(),
		SlotHeld:              msg.GetSlotHeld(),
		LastReconcileAt:       timestamp(msg.GetLastReconcileAt()),
	}
}

func mapRunTask(msg *pb.RunTask) domain.RunTask {
	return domain.RunTask{
		TaskID:             msg.GetTaskId(),
		RunID:              msg.GetRunId(),
		Slot:               msg.GetSlot(),
		DesiredState:       msg.GetDesiredState(),
		State:              msg.GetState(),
		NodeID:             msg.GetNodeId(),
		NodeOS:             msg.GetNodeOs(),
		NodeArch:           msg.GetNodeArch(),
		Image:              msg.GetImage(),
		ImageDigest:        msg.GetImageDigest(),
		ExitCode:           msg.ExitCode,
		ErrorMessage:       msg.GetErrorMessage(),
		CreatedAt:          timestamp(msg.GetCreatedAt()),
		StartedAt:          timestamp(msg.GetStartedAt()),
		FinishedAt:         timestamp(msg.GetFinishedAt()),
		Rules:              mapOptional(msg.GetRules(), mapRulesSnapshot),
		CollectionStatus:   msg.GetCollectionStatus(),
		CollectionReason:   msg.GetCollectionReason(),
		CollectionAttempts: msg.GetCollectionAttempts(),
		NextAttemptAt:      timestamp(msg.GetNextAttemptAt()),
		CollectionDeadline: timestamp(msg.GetCollectionDeadline()),
		Tty:                msg.GetTty(),
	}
}

func mapRulesSnapshot(msg *pb.RulesSnapshot) domain.RulesSnapshot {
	return domain.RulesSnapshot{
		Source:       msg.GetSource(),
		OutputFields: msg.GetOutputFields(),
	}
}

func mapListRunArtifactsResponse(msg *pb.ListRunArtifactsResponse) domain.ListArtifactsResult {
	return domain.ListArtifactsResult{
		Artifacts:    convertSlice(msg.GetArtifacts(), mapArtifact),
		OutputFields: msg.GetOutputFields(),
		NextCursor:   msg.GetNextCursor(),
	}
}

func mapArtifact(msg *pb.Artifact) domain.Artifact {
	return domain.Artifact{
		ArtifactID:      msg.GetArtifactId(),
		RunID:           msg.GetRunId(),
		TaskID:          msg.GetTaskId(),
		ObservedAt:      timestamp(msg.GetObservedAt()),
		Stream:          msg.GetStream(),
		Fields:          convertMap(msg.GetFields(), mapArtifactValue),
		SanitizedSource: msg.GetSanitizedSource(),
	}
}

func mapArtifactValue(msg *pb.ArtifactValue) domain.ArtifactValue {
	return domain.ArtifactValue{
		Type:  msg.GetType(),
		Value: msg.GetValue(),
	}
}

func mapGetTaskLogsResponse(msg *pb.GetTaskLogsResponse) domain.TaskLogs {
	return domain.TaskLogs{
		Availability: msg.GetAvailability(),
		Reason:       msg.GetReason(),
		Truncated:    msg.GetTruncated(),
		Lines:        convertSlice(msg.GetLines(), mapLogLine),
	}
}

func mapLogLine(msg *pb.LogLine) domain.LogLine {
	return domain.LogLine{
		Timestamp: timestamp(msg.GetTimestamp()),
		Stream:    msg.GetStream(),
		Text:      msg.GetText(),
	}
}

func mapGetLaunchPreviewResponse(msg *pb.GetLaunchPreviewResponse) domain.LaunchPreview {
	return domain.LaunchPreview{
		JobID:                     msg.GetJobId(),
		RerunOf:                   msg.GetRerunOf(),
		ServiceID:                 msg.GetServiceId(),
		ServiceVersion:            msg.ServiceVersion,
		Original:                  mapOptional(msg.GetOriginal(), mapSpecSummary),
		OriginalUnavailableReason: msg.GetOriginalUnavailableReason(),
		Current:                   mapOptional(msg.GetCurrent(), mapSpecSummary),
		ChangedFields:             convertMap(msg.GetChangedFields(), mapVisibleChange),
		ComparisonScope:           msg.GetComparisonScope(),
		NextDueAt:                 timestamp(msg.GetNextDueAt()),
		CanStart:                  msg.GetCanStart(),
		BlockReason:               msg.GetBlockReason(),
		BlockingRunID:             msg.GetBlockingRunId(),
	}
}

func mapVisibleChange(msg *pb.VisibleChange) domain.VisibleChange {
	return domain.VisibleChange{
		OriginalJSON: msg.GetOriginalJson(),
		CurrentJSON:  msg.GetCurrentJson(),
	}
}

func mapOptional[P, D any](source *P, convert func(*P) D) *D {
	if source == nil {
		return nil
	}
	result := convert(source)
	return &result
}

func convertSlice[P, D any](source []P, convert func(P) D) []D {
	result := make([]D, len(source))
	for i, value := range source {
		result[i] = convert(value)
	}
	return result
}

func convertMap[P, D any](source map[string]P, convert func(P) D) map[string]D {
	result := make(map[string]D, len(source))
	for key, value := range source {
		result[key] = convert(value)
	}
	return result
}

func timestamp(source *timestamppb.Timestamp) *time.Time {
	if source == nil {
		return nil
	}
	result := source.AsTime()
	return &result
}

func timestampValue(source *timestamppb.Timestamp) time.Time {
	return source.AsTime()
}

func wireTimestamp(source *time.Time) *timestamppb.Timestamp {
	if source == nil {
		return nil
	}
	return timestamppb.New(*source)
}
