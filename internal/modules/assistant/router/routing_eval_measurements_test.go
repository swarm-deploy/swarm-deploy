package router

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
	"unicode/utf8"
)

func TestRoutingEvalRouterMeasurements(t *testing.T) {
	currentTime := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	reportRouterEvalSize("router_system_prompt_static", routerSystemPrompt)
	reportRouterEvalSize("router_system_prompt_request", routerPrompt(currentTime, time.UTC))

	schema, err := json.Marshal(routeDecisionSchema())
	if err != nil {
		t.Fatalf("marshal router schema: %v", err)
	}
	fmt.Printf(
		"ROUTING_EVAL router_response_schema bytes=%d chars=%d\n",
		len(schema), utf8.RuneCount(schema),
	)
}

func reportRouterEvalSize(name, value string) {
	fmt.Printf("ROUTING_EVAL %s bytes=%d chars=%d\n", name, len(value), utf8.RuneCountInString(value))
}
