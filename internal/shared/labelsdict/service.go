package labelsdict

import "strings"

const (
	// InitJobName marks a temporary deployment Init Job service.
	InitJobName = "org.swarm-deploy.init-job.name"
	// InitJobStack records the Init Job's target stack.
	InitJobStack = "org.swarm-deploy.init-job.stack"
	// InitJobService records the Init Job's target application service.
	InitJobService = "org.swarm-deploy.init-job.service"

	ServiceManagedLabelKey   = "org.swarm-deploy.service.managed"
	ServiceManagedLabelValue = "true"

	ServiceSyncPolicyReplicasManagedLabelKey = "org.swarm-deploy.service.sync.policy.replicasManaged"

	ServiceSyncPolicyPruneLabelKey            = "org.swarm-deploy.service.sync.policy.prune"
	ServiceSyncPolicySelfHealLabelKey         = "org.swarm-deploy.service.sync.policy.selfHeal"
	ServiceSyncPolicySelfHealReplicasLabelKey = "org.swarm-deploy.service.sync.policy.selfHeal.replicas"

	ServiceType        = "org.swarm-deploy.service.type"
	ServiceDescription = "org.swarm-deploy.service.description"

	// CronScheduleLabelKey marks a service managed by Cron Controller.
	CronScheduleLabelKey = "org.swarm-deploy.cron.schedule"

	GrafanaURL = "org.swarm-deploy.grafana.url"
	OpenAPIURL = "org.swarm-deploy.service.openapi.url"
)

func ServiceManaged(labels map[string]string) bool {
	return strings.EqualFold(labels[ServiceManagedLabelKey], ServiceManagedLabelValue)
}
