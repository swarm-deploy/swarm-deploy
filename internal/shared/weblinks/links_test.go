package weblinks

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRouter(t *testing.T) {
	tests := []struct {
		name     string
		origin   string
		basePath string
		prefix   string
	}{
		{name: "public root", origin: "https://swarm.example", basePath: "/", prefix: "https://swarm.example"},
		{
			name: "public mount", origin: "https://swarm.example:8443/", basePath: "/infrastructure/swarm/",
			prefix: "https://swarm.example:8443/infrastructure/swarm",
		},
		{name: "mounted path", basePath: "/infrastructure/swarm", prefix: "/infrastructure/swarm"},
		{name: "application path"},
		{name: "manifest relative", basePath: ".", prefix: "."},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			router := NewRouter(test.origin, test.basePath)
			assert.Equal(t, test.prefix+"/overview", router.Overview())
			assert.Equal(t, test.prefix+"/overview?assistant=new", router.NewAssistantChat())
			assert.Equal(t, test.prefix+"/overview?assistant=chat%2F1", router.AssistantChat("chat/1"))
			assert.Equal(t, test.prefix+"/overview?artifact=a%2Bb&assistant=c", router.AssistantArtifact("c", "a+b"))
			assert.Equal(t, test.prefix+"/realtime", router.Realtime())
			assert.Equal(t, test.prefix+"/realtime?tab=1", router.Resolve("/realtime?tab=1"))
			assert.Equal(t, test.prefix+"/realtime", router.Resolve(router.Realtime()))
			assert.Equal(t, "https://example.com/pr", router.Resolve("https://example.com/pr"))
			assert.Equal(t, test.prefix+"/realtime?cronHistory=1&cronRun=run%2B1&service=job%2Fone&stack=my+stack",
				router.CronHistory("my stack", "job/one", "run+1"))
			assert.Equal(t, test.prefix+"/realtime?cronHistory=1&service=job%2Fone",
				router.CronHistory("", "job/one", ""))
			assert.Equal(t, test.prefix+"/events", router.Events())
			assert.Equal(t, test.prefix+"/events?alert_id=alert%2F1&tab=alerts", router.Alert("alert/1"))
			assert.Equal(t, test.prefix+"/deployments?deployment_id=deployment%2F1", router.Deployment("deployment/1"))
		})
	}
}
