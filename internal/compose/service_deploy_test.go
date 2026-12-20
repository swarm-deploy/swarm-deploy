package compose

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestServiceDeployIsJob(t *testing.T) {
	for _, tt := range []struct {
		mode string
		want bool
	}{
		{mode: ""},
		{mode: "replicated"},
		{mode: "global"},
		{mode: "replicated-job", want: true},
		{mode: "global-job", want: true},
		{mode: "unknown-job"},
	} {
		t.Run(tt.mode, func(t *testing.T) {
			deploy := ServiceDeploy{Mode: tt.mode}
			assert.Equal(t, tt.want, deploy.IsJob())
		})
	}
}
