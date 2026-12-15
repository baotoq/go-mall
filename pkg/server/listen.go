package server

import (
	"net"
	"os"
)

// ListenAddress binds a locally orchestrated service to loopback when the
// launcher supplies a port. Otherwise it uses the service configuration.
func ListenAddress(configuredAddress, portEnv string) string {
	if port := os.Getenv(portEnv); port != "" {
		return net.JoinHostPort("127.0.0.1", port)
	}
	return configuredAddress
}
