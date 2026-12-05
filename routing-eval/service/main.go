package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"
)

const (
	controlledFailureExit = 42
	heartbeatInterval     = 5 * time.Second
	headerTimeout         = 2 * time.Second
)

func main() {
	mode := "serve"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	switch mode {
	case "healthcheck":
		healthcheck()
	case "fail":
		log.Printf("routing-eval controlled failure role=%s", role())
		os.Exit(controlledFailureExit)
	default:
		serve()
	}
}

func serve() {
	serviceRole := role()
	startedAt := time.Now().UTC()
	log.Printf("routing-eval service started role=%s", serviceRole)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"status": "ok", "role": serviceRole, "started_at": startedAt,
		})
	})
	mux.HandleFunc("/", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]string{
			"service": serviceRole, "message": "routing evaluation fixture",
		})
	})

	go func() {
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for tick := range ticker.C {
			log.Printf("routing-eval heartbeat role=%s at=%s", serviceRole, tick.UTC().Format(time.RFC3339))
		}
	}()

	server := &http.Server{
		Addr:              ":8080",
		Handler:           mux,
		ReadHeaderTimeout: headerTimeout,
	}
	log.Fatal(server.ListenAndServe())
}

func healthcheck() {
	client := &http.Client{Timeout: time.Second}
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://127.0.0.1:8080/healthz", nil)
	if err != nil {
		os.Exit(1)
	}
	response, err := client.Do(request)
	if err != nil {
		os.Exit(1)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		os.Exit(1)
	}
}

func role() string {
	if value := os.Getenv("ROUTING_EVAL_ROLE"); value != "" {
		return value
	}
	return "routing-eval-service"
}
