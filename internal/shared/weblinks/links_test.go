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
			assert.Equal(t, test.origin != "", router.HasOrigin())
			assert.Equal(t, test.prefix+"/overview", router.Overview())
			assert.Equal(t, test.prefix+"/overview?assistant=new", router.NewAssistantChat())
			assert.Equal(t, test.prefix+"/realtime", router.Realtime())
			assert.Equal(t, test.prefix+"/realtime?cronHistory=1&service=job%2Fone&stack=my+stack",
				router.CronHistory("my stack", "job/one"))
			assert.Equal(t, test.prefix+"/realtime?cronHistory=1&service=job%2Fone",
				router.CronHistory("", "job/one"))
			assert.Equal(t, test.prefix+"/events", router.Events())
			assert.Equal(t, test.prefix+"/events?alert_id=alert%2F1&tab=alerts", router.Alert("alert/1"))
			assert.Equal(t, test.prefix+"/deployments?deployment_id=deployment%2F1", router.Deployment("deployment/1"))
		})
	}
}
