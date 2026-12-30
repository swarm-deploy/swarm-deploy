package codec

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

type classifiedError struct {
	message   string
	temporary bool
}

func (e classifiedError) Error() string   { return e.message }
func (e classifiedError) Temporary() bool { return e.temporary }

func TestSensitiveFieldsAreNeverPersisted(t *testing.T) {
	const secret = "super-private-token"
	service := compose.Service{Name: "api", Image: "nginx:stable",
		Environment: compose.Environment{Map: map[string]string{"TOKEN": secret}},
	}
	for _, event := range []events.Event{
		&events.DeploySuccess{DeployEvent: events.DeployEvent{Services: []compose.Service{service}}},
		&events.DeployFailed{DeployEvent: events.DeployEvent{StackName: "stack", Commit: "revision", StackDefinition: compose.File{Path: secret}}, Error: errors.New(secret), Logs: []string{secret}},
		&events.DeployPreparationFailed{StackName: "stack", Commit: "revision", ErrorCode: "preparation_failed"},
		&events.DeployInterrupted{DeploymentID: "deployment", StackName: "stack", Commit: "revision", Reason: "process_interrupted"},
		&events.AssistantPromptInjectionDetected{Prompt: secret},
		&events.SendNotificationFailed{Error: errors.New(secret)},
	} {
		t.Run(event.Type().String(), func(t *testing.T) {
			payload, err := Encode(event)
			require.NoError(t, err)
			assert.NotContains(t, string(payload), secret)
			assert.NotContains(t, string(payload), "StackDefinition")
			assert.NotContains(t, string(payload), "Environment")
			decoded, err := Decode(event.Type().Name(), Version, payload)
			require.NoError(t, err)
			for _, value := range decoded.Details() {
				assert.NotContains(t, value, secret)
			}
		})
	}
}

func TestVersionAndPayloadValidation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		typ     events.TypeName
		version int
		payload string
	}{
		{"future version", events.TypeNameNodeJoined, 2, `{}`},
		{"unknown type", "unknown", 1, `{}`},
		{"unknown field", events.TypeNameNodeJoined, 1, `{"password":"secret"}`},
		{"duplicate field", events.TypeNameNodeJoined, 1, `{"id":"one","id":"two"}`},
		{"trailing data", events.TypeNameNodeJoined, 1, `{} {}`},
		{"null payload", events.TypeNameNodeJoined, 1, `null`},
	} {
		t.Run(tc.name, func(t *testing.T) { _, err := Decode(tc.typ, tc.version, []byte(tc.payload)); require.Error(t, err) })
	}
}

func TestConfigurationChangedCodecHasNoDomainPayload(t *testing.T) {
	payload, err := Encode(&events.ConfigurationChanged{})
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(payload))
	decoded, err := Decode(events.TypeNameConfigurationChanged, Version, payload)
	require.NoError(t, err)
	assert.IsType(t, &events.ConfigurationChanged{}, decoded)
	assert.Empty(t, decoded.Details())
}

func TestSyncPauseEventsRoundTripNullableExpiration(t *testing.T) {
	expires := time.Date(2026, time.November, 13, 20, 0, 0, 0, time.UTC)
	for _, original := range []events.Event{
		&events.SyncPaused{SyncPauseEvent: events.SyncPauseEvent{Scope: "stack", StackName: "app"}},
		&events.SyncPaused{SyncPauseEvent: events.SyncPauseEvent{
			Scope: "service", StackName: "app", ServiceName: "api", ExpiresAt: &expires,
		}},
		&events.SyncResumed{SyncPauseEvent: events.SyncPauseEvent{Scope: "service", StackName: "app", ServiceName: "api"}},
		&events.SyncPauseExpired{SyncPauseEvent: events.SyncPauseEvent{
			Scope: "service", StackName: "app", ServiceName: "api", ExpiresAt: &expires,
		}},
	} {
		payload, err := Encode(original)
		require.NoError(t, err)
		decoded, err := Decode(original.Type().Name(), Version, payload)
		require.NoError(t, err)
		assert.Equal(t, original, decoded)
	}
}

func TestStackDeletionReplaysLegacyActorAsUsername(t *testing.T) {
	event, err := Decode(events.TypeNameStackDeleted, Version,
		[]byte(`{"stack":"app","revision":"abc","request_id":"r1","actor":"alice"}`))
	require.NoError(t, err)
	assert.Equal(t, "alice", event.Details()["username"])
	payload, err := Encode(event)
	require.NoError(t, err)
	assert.JSONEq(t, `{"stack":"app","revision":"abc","request_id":"r1","username":"alice"}`, string(payload))
}

func TestServiceDriftEventsRoundTrip(t *testing.T) {
	for _, original := range []events.Event{
		&events.ServiceMissed{StackName: "app", ServiceName: "api", Commit: "abc", Resolved: true},
		&events.ServiceDrifted{
			StackName: "app", ServiceName: "api", Commit: "abc", Reason: "replicas differ", Resolved: true,
		},
		&events.ServiceDriftFixed{StackName: "app", ServiceName: "api", Commit: "abc"},
		&events.ServiceRemovedFromDesired{StackName: "app", ServiceName: "worker", Commit: "abc"},
	} {
		t.Run(original.Type().String(), func(t *testing.T) {
			payload, err := Encode(original)
			require.NoError(t, err)
			decoded, err := Decode(original.Type().Name(), Version, payload)
			require.NoError(t, err)
			assert.Equal(t, original, decoded)
		})
	}
}

func TestServiceMissedCodecDecodesLegacyPayloadAsUnresolved(t *testing.T) {
	decoded, err := Decode(events.TypeNameServiceMissed, Version,
		[]byte(`{"stack":"app","name":"api","commit":"abc"}`))
	require.NoError(t, err)
	assert.Equal(t, &events.ServiceMissed{StackName: "app", ServiceName: "api", Commit: "abc"}, decoded)
}

func TestConfigurationChangedCodecCarriesSafeRepositoryTransition(t *testing.T) {
	event := &events.ConfigurationChanged{
		PreviousRepository: "git.example.com/team/old", Repository: "git.example.com/team/new",
	}
	payload, err := Encode(event)
	require.NoError(t, err)
	decoded, err := Decode(events.TypeNameConfigurationChanged, Version, payload)
	require.NoError(t, err)
	assert.Equal(t, event, decoded)

	_, err = Encode(&events.ConfigurationChanged{
		PreviousRepository: "https://user:secret@git.example.com/old", Repository: "git.example.com/team/new",
	})
	require.Error(t, err)
}

func TestAlertLifecycleCodecCarriesDeploymentID(t *testing.T) {
	event := &events.AlertOpened{Alert: events.AlertSnapshot{
		ID: "alert", Kind: "sync_failed", ResourceType: "stack", ResourceID: "app",
		DeploymentID: "deployment-1",
	}}
	payload, err := Encode(event)
	require.NoError(t, err)
	assert.Contains(t, string(payload), `"deploymentId":"deployment-1"`)

	decoded, err := Decode(events.TypeNameAlertOpened, Version, payload)
	require.NoError(t, err)
	assert.Equal(t, "deployment-1", decoded.(*events.AlertOpened).Alert.DeploymentID)
}

func TestMessengerHealthCodec(t *testing.T) {
	for _, event := range []events.Event{
		&events.MessengerUnavailable{ResourceID: "telegram", ErrorCode: "dns_error",
			Description: "Messenger DNS lookup failed"},
		&events.MessengerAvailable{ResourceID: "telegram"},
		&events.MessengerMisconfigured{ResourceID: "telegram:production", ErrorCode: "chat_not_found",
			Description: "Messenger chat was not found"},
		&events.MessengerDeliverySucceeded{ResourceID: "telegram:production"},
	} {
		t.Run(event.Type().String(), func(t *testing.T) {
			payload, err := Encode(event)
			require.NoError(t, err)
			decoded, err := Decode(event.Type().Name(), Version, payload)
			require.NoError(t, err)
			assert.Equal(t, event, decoded)
		})
	}
}

func TestGitPullLifecycleCodec(t *testing.T) {
	failed := &events.GitPullFailed{
		Repository: "git.example.com/team/app", Category: events.GitFailureAuthentication,
		Code: events.GitFailureCodeAuthentication, Description: "token=must-not-be-copied", TriggerReason: "webhook",
	}
	payload, err := Encode(failed)
	require.NoError(t, err)
	assert.NotContains(t, string(payload), `"code"`, "keep the version 1 payload shape stable")
	assert.NotContains(t, string(payload), "must-not-be-copied")
	assert.Contains(t, string(payload), "Git repository authentication failed")
	decoded, err := Decode(events.TypeNameGitPullFailed, Version, payload)
	require.NoError(t, err)
	assert.Equal(t, "git.example.com/team/app", decoded.(*events.GitPullFailed).Repository)
	assert.Equal(t, events.GitFailureAuthentication, decoded.(*events.GitPullFailed).Category)
	assert.Equal(t, events.GitFailureCodeAuthentication, decoded.(*events.GitPullFailed).Code)
	assert.Equal(t, "webhook", decoded.(*events.GitPullFailed).TriggerReason)

	succeeded := &events.GitPullSucceeded{Repository: "git.example.com/team/app", TriggerReason: "poll"}
	payload, err = Encode(succeeded)
	require.NoError(t, err)
	decoded, err = Decode(events.TypeNameGitPullSucceeded, Version, payload)
	require.NoError(t, err)
	assert.Equal(t, succeeded, decoded)
}

func TestGitPullCodecRejectsUnsafePayloads(t *testing.T) {
	for _, event := range []events.Event{
		&events.GitPullFailed{Repository: "https://user:secret@git.example.com/team/app", Category: events.GitFailureOther},
		&events.GitPullFailed{Repository: "https://user:secret%zz@git.example.com/team/app", Category: events.GitFailureOther},
		&events.GitPullFailed{Repository: "git.example.com/team/app", Category: "unclassified"},
		&events.GitPullFailed{Repository: "git.example.com/team/app", Category: events.GitFailureNetwork,
			Code: events.GitFailureCodeTLS},
		&events.GitPullSucceeded{Repository: "https://git.example.com/team/app?token=secret"},
	} {
		_, err := Encode(event)
		require.Error(t, err)
	}
	_, err := Decode(events.TypeNameGitPullFailed, Version,
		[]byte(`{"repository":"git.example.com/team/app","category":"authentication","description":"secret"}`))
	require.Error(t, err)
}

func TestDeploymentLifecycleCodesSurviveCodec(t *testing.T) {
	for _, code := range []string{"", "init_failed", "future_code"} {
		for _, event := range []events.Event{
			&events.DeployFailed{ErrorCode: code, Error: errors.New("apply_failed")},
			&events.DeployPreparationFailed{ErrorCode: code},
			&events.DeployInterrupted{Reason: code},
		} {
			t.Run(event.Type().String()+"/code="+code, func(t *testing.T) {
				payload, err := Encode(event)
				require.NoError(t, err)
				assert.Contains(t, string(payload), `"code":"`+code+`"`)

				decoded, err := Decode(event.Type().Name(), Version, payload)
				require.NoError(t, err)
				assert.Equal(t, code, decoded.Details()[events.AttributeErrorCode])
			})
		}
	}
}

func TestDeploymentFailureDiagnosticIsActionableAndMasked(t *testing.T) {
	event := &events.DeployFailed{
		DeployEvent: events.DeployEvent{DeploymentID: "deployment", AttemptID: "attempt-2", StackName: "app", Commit: "sha"},
		ErrorCode:   "apply_failed",
		Stage:       "apply",
		Error: fmt.Errorf("update service api: pull https://user:password@registry.example/image: %w (token=private-value)",
			swarm.ErrImageNotFound),
	}
	payload, err := Encode(event)
	require.NoError(t, err)
	assert.NotContains(t, string(payload), "password")
	assert.NotContains(t, string(payload), "private-value")
	decoded, err := Decode(events.TypeNameDeployFailed, Version, payload)
	require.NoError(t, err)
	failure := decoded.(*events.DeployFailed)
	assert.Equal(t, "deployment", failure.DeploymentID)
	assert.Equal(t, "attempt-2", failure.AttemptID)
	assert.Equal(t, "apply", failure.Stage)
	assert.Equal(t, "apply_failed", failure.ErrorCode)
	var coded faults.Coded
	require.ErrorAs(t, failure.Error, &coded)
	assert.Equal(t, faults.CodeImageNotFound, coded.FaultCode())
	assert.Equal(t, "image not found", coded.FaultSummary())
	assert.NotErrorIs(t, failure.Error, swarm.ErrImageNotFound)
	assert.Contains(t, failure.Error.Error(), "update service api")
	assert.Contains(t, failure.Error.Error(), "image not found")
	assert.Contains(t, failure.Error.Error(), "****")
}

func TestPreparationFailureFaultDetailsSurviveCodec(t *testing.T) {
	event := &events.DeployPreparationFailed{
		StackName: "app", ErrorCode: "preparation_failed",
		Error: faults.NewSafeError("prepare app: image not found", true, faults.CodeImageNotFound, "No such image: app:1"),
	}
	payload, err := Encode(event)
	require.NoError(t, err)
	assert.Contains(t, string(payload), `"causes":[{"code":"image_not_found","summary":"No such image: app:1","temporary":true}]`)
	assert.NotContains(t, string(payload), "fault_code")
	assert.NotContains(t, string(payload), "fault_summary")
	decoded, err := Decode(events.TypeNameDeployPreparationFailed, Version, payload)
	require.NoError(t, err)
	failure := decoded.(*events.DeployPreparationFailed)
	var coded faults.Coded
	require.ErrorAs(t, failure.Error, &coded)
	assert.Equal(t, faults.CodeImageNotFound, coded.FaultCode())
	assert.Equal(t, "No such image: app:1", coded.FaultSummary())
	assert.True(t, failure.Error.(faults.Error).Temporary())
	assert.Equal(t, event.ErrorCode, failure.ErrorCode)
	require.EqualError(t, failure.Error, event.Error.Error())
}

func TestAbsentFaultCodesAreOmitted(t *testing.T) {
	for _, diagnostic := range []error{
		swarm.ErrNetworkNotFound,
		faults.NewSafeError("unclassified failure", false, "", "unused summary"),
	} {
		payload, err := Encode(&events.DeployFailed{ErrorCode: "apply_failed", Error: diagnostic})
		require.NoError(t, err)
		assert.NotContains(t, string(payload), "fault_code")
		assert.NotContains(t, string(payload), "fault_summary")
		assert.NotContains(t, string(payload), "causes")
		event, err := Decode(events.TypeNameDeployFailed, Version, payload)
		require.NoError(t, err)
		var coded faults.Coded
		assert.NotErrorAs(t, event.(*events.DeployFailed).Error, &coded)
	}
}

func TestFaultCodesAndSanitizedSummariesSurviveCodec(t *testing.T) {
	for _, code := range []faults.Code{
		faults.CodeImageNotFound, faults.CodeNoSuitableNode, faults.CodeImagePullDenied, faults.CodeMountFailed,
		"future_docker_fault",
	} {
		t.Run(string(code), func(t *testing.T) {
			const diagnostic = "deploy app: Docker failure token=private-value"
			const summary = "Docker failure password=private-value"
			cause := faults.NewSafeError(diagnostic, true, code, summary)
			for _, event := range []events.Event{
				&events.DeployFailed{ErrorCode: "convergence_failed", Error: cause},
				&events.DeployPreparationFailed{ErrorCode: "preparation_failed", Error: cause},
				&events.DeployInterrupted{Reason: "verification_unknown", Error: cause},
			} {
				payload, err := Encode(event)
				require.NoError(t, err)
				assert.NotContains(t, string(payload), "private-value")
				decoded, err := Decode(event.Type().Name(), Version, payload)
				require.NoError(t, err)
				failure := deploymentFailureError(decoded)
				var coded faults.Coded
				require.ErrorAs(t, failure, &coded)
				assert.Equal(t, code, coded.FaultCode())
				assert.Equal(t, "Docker failure password=****", coded.FaultSummary())
				assert.EqualError(t, failure, "deploy app: Docker failure token=****")
				var temporary faults.Error
				require.ErrorAs(t, failure, &temporary)
				assert.True(t, temporary.Temporary())
			}
		})
	}
}

func TestFutureFaultSummaryIsSanitizedOnDecode(t *testing.T) {
	payload := []byte(`{"stack":"app","code":"apply_failed","diagnostic":"deployment context","fault_code":"future_docker_fault","fault_summary":"registry token=private-value"}`)
	event, err := Decode(events.TypeNameDeployFailed, Version, payload)
	require.NoError(t, err)
	var coded faults.Coded
	require.ErrorAs(t, event.(*events.DeployFailed).Error, &coded)
	assert.Equal(t, faults.Code("future_docker_fault"), coded.FaultCode())
	assert.Equal(t, "registry token=****", coded.FaultSummary())
}

func TestLegacyDeploymentFailurePayloadHasNoFaultCode(t *testing.T) {
	payload := []byte(`{"stack":"app","code":"apply_failed","diagnostic":"image not found","temporary":true}`)
	event, err := Decode(events.TypeNameDeployFailed, Version, payload)
	require.NoError(t, err)
	failure := event.(*events.DeployFailed)
	assert.Equal(t, "apply_failed", failure.ErrorCode)
	assert.EqualError(t, failure.Error, "image not found")
	var classified faults.Error
	require.ErrorAs(t, failure.Error, &classified)
	assert.True(t, classified.Temporary())
	var coded faults.Coded
	assert.NotErrorAs(t, failure.Error, &coded)
}

func TestLegacyDeploymentFailurePayloadWithFaultCodeHasNoSummary(t *testing.T) {
	payload := []byte(`{"stack":"app","code":"apply_failed","diagnostic":"deployment context","fault_code":"image_not_found"}`)
	event, err := Decode(events.TypeNameDeployFailed, Version, payload)
	require.NoError(t, err)
	failure := event.(*events.DeployFailed)
	require.EqualError(t, failure.Error, "deployment context")
	var coded faults.Coded
	require.ErrorAs(t, failure.Error, &coded)
	assert.Equal(t, faults.CodeImageNotFound, coded.FaultCode())
	assert.Empty(t, coded.FaultSummary())
}

func TestLegacyDeploymentFailurePayloadKeepsTemporaryCause(t *testing.T) {
	payload := []byte(`{"stack":"app","code":"apply_failed","diagnostic":"deploy api","fault_code":"image_not_found","fault_summary":"missing","temporary":true}`)
	event, err := Decode(events.TypeNameDeployFailed, Version, payload)
	require.NoError(t, err)
	cause := event.(*events.DeployFailed).Error
	assert.Equal(t, []faults.Cause{{Code: faults.CodeImageNotFound, Summary: "missing", Temporary: true}}, faults.Causes(cause))
}

func TestDeploymentFailureTemporaryClassificationSurvivesCodec(t *testing.T) {
	tests := []struct {
		name          string
		event         events.Event
		wantTemporary bool
	}{
		{
			name: "deploy failed temporary",
			event: &events.DeployFailed{
				DeployEvent: events.DeployEvent{StackName: "app"},
				Error:       classifiedError{message: "registry unavailable", temporary: true},
			},
			wantTemporary: true,
		},
		{
			name: "preparation failed permanent",
			event: &events.DeployPreparationFailed{
				StackName: "app", ErrorCode: "preparation_failed",
				Error: classifiedError{message: "invalid compose", temporary: false},
			},
			wantTemporary: false,
		},
		{
			name: "deploy interrupted temporary",
			event: &events.DeployInterrupted{
				StackName: "app", Reason: "verification_unknown",
				Error: classifiedError{message: "Docker API unavailable", temporary: true},
			},
			wantTemporary: true,
		},
		{
			name: "unclassified error defaults to permanent",
			event: &events.DeployFailed{
				DeployEvent: events.DeployEvent{StackName: "app"},
				Error:       errors.New("deployment failed"),
			},
			wantTemporary: false,
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			payload, err := Encode(testCase.event)
			require.NoError(t, err)
			assert.NotContains(t, string(payload), "classifiedError")
			assert.Contains(t, string(payload), `"temporary":`)

			decoded, err := Decode(testCase.event.Type().Name(), Version, payload)
			require.NoError(t, err)
			var classified faults.Error
			require.ErrorAs(t, deploymentFailureError(decoded), &classified)
			assert.Equal(t, testCase.wantTemporary, classified.Temporary())
			assert.Equal(t, faults.SafeDiagnostic(deploymentFailureError(testCase.event)), classified.Error())
		})
	}
}

func deploymentFailureError(event events.Event) error {
	switch failure := event.(type) {
	case *events.DeployFailed:
		return failure.Error
	case *events.DeployPreparationFailed:
		return failure.Error
	case *events.DeployInterrupted:
		return failure.Error
	default:
		return nil
	}
}
func TestGitAlertSnapshotDetailsSurviveCodec(t *testing.T) {
	resolvedAt := time.Now().UTC()
	alert := events.AlertSnapshot{
		ID: "git-alert", Kind: "git_repository_unavailable", ResourceType: "repository",
		ResourceID: "git.example.com/team/repo", Message: "Git repository connection timed out",
		ErrorCode: "network", Occurrences: 7, Duration: "2m14s",
		OpenedAt: resolvedAt.Add(-134 * time.Second), ResolvedAt: &resolvedAt,
	}
	for _, event := range []events.Event{
		&events.AlertOpened{Alert: alert},
		&events.AlertResolved{Alert: alert},
	} {
		payload, err := Encode(event)
		require.NoError(t, err)
		decoded, err := Decode(event.Type().Name(), Version, payload)
		require.NoError(t, err)
		var got events.AlertSnapshot
		switch e := decoded.(type) {
		case *events.AlertOpened:
			got = e.Alert
		case *events.AlertResolved:
			got = e.Alert
		}
		assert.Equal(t, alert, got)
	}
}

func TestGitNetworkDiagnosticsSurviveDurableCodec(t *testing.T) {
	for code, description := range map[events.GitFailureCode]string{
		events.GitFailureCodeNetworkUnavailable: "Git repository is temporarily unreachable",
		events.GitFailureCodeConnectionRefused:  "Git repository connection refused",
		events.GitFailureCodeConnectionReset:    "Git repository connection was reset",
		events.GitFailureCodeTimeout:            "Git repository connection timed out",
		events.GitFailureCodeDNS:                "Git repository DNS lookup failed",
		events.GitFailureCodeHostUnreachable:    "Git repository host unreachable",
		events.GitFailureCodeNetworkUnreachable: "Git repository network unreachable",
		events.GitFailureCodeHTTP408:            "Git remote returned HTTP 408 (Request Timeout)",
		events.GitFailureCodeHTTP429:            "Git remote returned HTTP 429 (Too Many Requests)",
		events.GitFailureCodeHTTP500:            "Git remote returned HTTP 500 (Internal Server Error)",
		events.GitFailureCodeHTTP502:            "Git remote returned HTTP 502 (Bad Gateway)",
		events.GitFailureCodeHTTP503:            "Git remote returned HTTP 503 (Service Unavailable)",
		events.GitFailureCodeHTTP504:            "Git remote returned HTTP 504 (Gateway Timeout)",
		events.GitFailureCodeUnexpectedEOF:      "Git remote closed the connection unexpectedly",
	} {
		t.Run(string(code), func(t *testing.T) {
			original := &events.GitPullFailed{
				Repository: "git.example.com/team/app", Category: events.GitFailureNetwork,
				Code: code, Description: description, TriggerReason: "manual",
			}
			payload, err := Encode(original)
			require.NoError(t, err)
			decoded, err := Decode(events.TypeNameGitPullFailed, Version, payload)
			require.NoError(t, err)
			failure := decoded.(*events.GitPullFailed)
			assert.Equal(t, code, failure.Code)
			assert.Equal(t, description, failure.Description)
		})
	}
}

func TestGitLocalDiagnosticsSurviveDurableCodec(t *testing.T) {
	for code, description := range map[events.GitFailureCode]string{
		events.GitFailureCodeLocalRepositoryOpen: "Local Git repository could not be opened",
		events.GitFailureCodeLocalWorktreeOpen:   "Local Git worktree could not be opened",
		events.GitFailureCodeLocalHeadRead:       "Local Git repository HEAD could not be read",
		events.GitFailureCodeLocalIndexRead:      "Local Git repository index could not be read",
	} {
		t.Run(string(code), func(t *testing.T) {
			original := &events.GitPullFailed{
				Repository: "git.example.com/team/app", Category: events.GitFailureOther,
				Code: code, Description: description, TriggerReason: "manual",
			}
			payload, err := Encode(original)
			require.NoError(t, err)
			decoded, err := Decode(events.TypeNameGitPullFailed, Version, payload)
			require.NoError(t, err)
			failure := decoded.(*events.GitPullFailed)
			assert.Equal(t, code, failure.Code)
			assert.Equal(t, description, failure.Description)
		})
	}
}

func TestGitPullCodecInfersCodeForLegacyPayload(t *testing.T) {
	decoded, err := Decode(events.TypeNameGitPullFailed, Version, []byte(
		`{"repository":"git.example.com/team/app","category":"network","description":"Git repository connection timed out"}`,
	))
	require.NoError(t, err)
	assert.Equal(t, events.GitFailureCodeTimeout, decoded.(*events.GitPullFailed).Code)
}

func TestGitNetworkDiagnosticsDoNotPersistUnsafeDescriptions(t *testing.T) {
	const secret = "must-not-leak"
	original := &events.GitPullFailed{
		Repository: "git.example.com/team/app", Category: events.GitFailureNetwork,
		Description: "Git repository connection refused; token=" + secret,
	}
	payload, err := Encode(original)
	require.NoError(t, err)
	assert.NotContains(t, string(payload), secret)
	decoded, err := Decode(events.TypeNameGitPullFailed, Version, payload)
	require.NoError(t, err)
	assert.Equal(t, "Git repository is temporarily unreachable", decoded.(*events.GitPullFailed).Description)
	_, err = Decode(events.TypeNameGitPullFailed, Version, []byte(
		`{"repository":"git.example.com/team/app","category":"network","description":"Git repository connection refused; token=must-not-leak"}`,
	))
	require.Error(t, err)
}

func TestServiceCatalogRefreshCodecScopes(t *testing.T) {
	for _, stack := range []string{"", "app"} {
		t.Run("stack="+stack, func(t *testing.T) {
			event := &events.ServiceCatalogUpdated{StackName: stack}
			payload, err := Encode(event)
			require.NoError(t, err)
			decoded, err := Decode(events.TypeNameServiceCatalogUpdated, Version, payload)
			require.NoError(t, err)
			assert.Equal(t, event, decoded)
		})
	}
}
