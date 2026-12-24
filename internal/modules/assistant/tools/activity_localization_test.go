package tools

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/infrastructure/journal"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/infrastructure/grpcclient"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	"go.uber.org/mock/gomock"
)

func TestRegisteredToolsHaveActivityTitlesInBothLocales(t *testing.T) {
	ctrl := gomock.NewController(t)
	cron := &grpcclient.Client{}
	executor := NewExecutor(Dependencies{
		SelfHeal: &usecase.ServiceSelfHealChanger{}, ImagePinner: &usecase.ServiceImagePinner{},
		Journal: &journal.Client{}, Profiles: NewMockResourceProfileQuery(ctrl),
		Cron: cron, CronLauncher: cron, Releases: NewMockReleaseReader(ctrl),
		DeploymentTimeline: NewMockDeploymentTimelineBuilder(ctrl), IncidentDossier: &incidentdossier.Builder{},
		Artifacts: domain.NewMockArtifactRepository(ctrl), Postmortems: NewMockPostmortemService(ctrl),
	})
	english, err := texts.New("en")
	require.NoError(t, err)
	russian, err := texts.New("ru")
	require.NoError(t, err)
	for _, definition := range executor.Definitions() {
		name := string(definition.Name)
		t.Run(name, func(t *testing.T) {
			en := english.TextOr("tool."+name, "")
			ru := russian.TextOr("tool."+name, "")
			assert.NotEmpty(t, en)
			assert.NotEmpty(t, ru)
			assert.NotEqual(t, en, ru, "Russian title must come from the Russian catalog")
		})
	}
}
