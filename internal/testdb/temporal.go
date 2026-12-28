package testdb

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/thereisnotime/vitalsink/internal/config"
)

// Temporal gives the test its own namespace. It skips without VITALSINK_TEST_TEMPORAL.
func Temporal(t *testing.T) config.Temporal {
	t.Helper()
	address := os.Getenv("VITALSINK_TEST_TEMPORAL")
	if address == "" {
		t.Skip("VITALSINK_TEST_TEMPORAL is not set, run: just test-temporal")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := client.NewNamespaceClient(client.Options{HostPort: address})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	name := "t-" + strings.ToLower(rand.Text())
	if err := c.Register(ctx, &workflowservice.RegisterNamespaceRequest{
		Namespace: name, WorkflowExecutionRetentionPeriod: durationpb.New(24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	return config.Temporal{Address: address, Namespace: name}
}
