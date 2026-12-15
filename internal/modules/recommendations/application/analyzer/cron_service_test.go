package analyzer

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
)

func TestScheduledServiceRecommendations(t *testing.T) {
	cfg := &config.Config{}
	cfg.Spec.GitOps.Sync.Policy.SelfHeal = true
	analyzer := Composite(NewRestartPolicyUnspecifiedAnalyzer(),
		NewScheduledServiceSelfHealAnalyzer(cfg), NewCronServiceAnalyzer())

	cron := map[string]string{labelsdict.CronScheduleLabelKey: ""}
	for _, tt := range []struct {
		name         string
		deploy       compose.ServiceDeploy
		want         []domain.Type
		wantPolicies bool
	}{
		{
			name: "legacy only",
			deploy: compose.ServiceDeploy{
				Labels:       *compose.NewLabels(map[string]string{swarmCronjobEnableLabel: "true"}),
				UpdateConfig: &compose.ServiceDeployUpdateConfig{FailureAction: "rollback"},
			},
			want: []domain.Type{domain.TypeServiceSelfHealScheduledService}, wantPolicies: true,
		},
		{
			name: "Cron only even if schedule value is empty",
			deploy: compose.ServiceDeploy{
				Labels:       *compose.NewLabels(cron),
				UpdateConfig: &compose.ServiceDeployUpdateConfig{FailureAction: "rollback"},
			},
			want: []domain.Type{domain.TypeServiceSelfHealScheduledService, domain.TypeServiceCronRestartPolicy,
				domain.TypeServiceCronAutomaticRollback},
			wantPolicies: true,
		},
		{
			name: "Cron requires restart condition none",
			deploy: compose.ServiceDeploy{
				Labels: *compose.NewLabels(cron), RestartPolicy: &compose.ServiceDeployRestartPolicy{Condition: "on-failure"},
			},
			want: []domain.Type{domain.TypeServiceSelfHealScheduledService, domain.TypeServiceCronRestartPolicy},
		},
		{
			name: "configured Cron contract",
			deploy: compose.ServiceDeploy{
				Labels: *compose.NewLabels(map[string]string{
					labelsdict.CronScheduleLabelKey:                     "@daily",
					labelsdict.ServiceSyncPolicyReplicasManagedLabelKey: "false",
					labelsdict.ServiceSyncPolicySelfHealLabelKey:        "false",
				}),
				RestartPolicy: &compose.ServiceDeployRestartPolicy{Condition: "none"},
				UpdateConfig:  &compose.ServiceDeployUpdateConfig{FailureAction: "pause"},
			},
		},
		{
			name: "dual schedulers",
			deploy: compose.ServiceDeploy{
				Labels:       *compose.NewLabels(map[string]string{labelsdict.CronScheduleLabelKey: "", swarmCronjobEnableLabel: "true"}),
				UpdateConfig: &compose.ServiceDeployUpdateConfig{FailureAction: "rollback"},
			},
			want: []domain.Type{domain.TypeServiceCronDualScheduler},
		},
		{name: "ordinary", want: []domain.Type{domain.TypeServiceRestartPolicyUnspecified}},
		{name: "native replicated job", deploy: compose.ServiceDeploy{Mode: "replicated-job"}},
		{name: "native global job", deploy: compose.ServiceDeploy{Mode: "global-job"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stack := recommendationTestStack(compose.Service{Name: "worker", Deploy: tt.deploy})
			var got []domain.Type
			for _, rec := range analyzer.Analyze(t.Context(), stack) {
				got = append(got, rec.Type)
				if tt.wantPolicies && rec.Type == domain.TypeServiceSelfHealScheduledService {
					assert.Contains(t, rec.Recommendation, labelsdict.ServiceSyncPolicyReplicasManagedLabelKey+`: "false"`)
					assert.Contains(t, rec.Recommendation, labelsdict.ServiceSyncPolicySelfHealLabelKey+`: "false"`)
				}
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
