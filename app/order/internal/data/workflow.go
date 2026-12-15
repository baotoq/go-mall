package data

import (
	"log/slog"
	"net"
	"os"

	"github.com/dapr/durabletask-go/workflow"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// NewWorkflowClient creates a *workflow.Client connected to the Dapr sidecar
// gRPC port (DAPR_GRPC_PORT env var, default 50001).
// The workflow.Client is used by CheckoutUsecase to schedule and query sagas.
func NewWorkflowClient(logger *slog.Logger) (*workflow.Client, func(), error) {
	port := os.Getenv("DAPR_GRPC_PORT")
	if port == "" {
		port = "50001"
	}
	addr := net.JoinHostPort("127.0.0.1", port)
	// TODO: Add a startup health-check ping so a misconfigured sidecar address
	// fails fast at service start rather than on the first Schedule call.
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, nil, err
	}
	wfc := workflow.NewClient(conn)
	cleanup := func() {
		if cerr := conn.Close(); cerr != nil {
			logger.Error("close workflow gRPC connection", "err", cerr)
		}
	}
	return wfc, cleanup, nil
}
