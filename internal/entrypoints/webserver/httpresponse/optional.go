package httpresponse

import (
	"time"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
)

// OptString leaves empty strings unset.
func OptString(value string) generated.OptString {
	if value == "" {
		return generated.OptString{}
	}

	return generated.NewOptString(value)
}

// OptDateTime leaves zero timestamps unset.
func OptDateTime(value time.Time) generated.OptDateTime {
	if value.IsZero() {
		return generated.OptDateTime{}
	}

	return generated.NewOptDateTime(value)
}
