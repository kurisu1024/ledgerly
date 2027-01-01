package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/kurisu1024/ledgerly/service"
)

func main() {
	if err := runService(""); err != nil {
		fmt.Fprintf(os.Stderr, "service failed to start: %v\n", err)
		os.Exit(1)
	}
}

// runService runs the service until a signal arrives or the service fails. An
// empty listenAddr means the service's default address.
func runService(listenAddr string) error {
	// Create context that can be cancelled
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Setup signal handling for graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	// Channel to capture service errors
	errChan := make(chan error, 1)

	// Start service in goroutine
	go func() {
		// This program is the dev composition, so it explicitly opts in to
		// unverified JWTs to keep `make load-events` working without a
		// signing key.
		svc, err := service.New(ctx, service.Config{
			ListenAddr:         listenAddr,
			PostgresDSN:        os.Getenv(service.EnvPostgresDSN),
			AllowUnverifiedJWT: true,
		})
		if err != nil {
			errChan <- err
			return
		}
		errChan <- svc.Run(ctx)
	}()

	// Wait for signal or error
	select {
	case sig := <-sigChan:
		fmt.Printf("\nReceived signal %v, shutting down gracefully...\n", sig)
		cancel() // Cancel context to trigger graceful shutdown
		// Wait for service to finish shutdown
		return <-errChan
	case err := <-errChan:
		return err
	}
}
