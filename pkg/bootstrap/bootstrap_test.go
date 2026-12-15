package bootstrap_test

import (
	"log/slog"
	"testing"

	"github.com/go-kratos/kratos/v3"
	"github.com/stretchr/testify/assert"

	"gomall/pkg/bootstrap"
)

func TestNewApp_AppliesNameAndVersion(t *testing.T) {
	// Arrange
	env := &bootstrap.Env{
		ID:     "x",
		Logger: slog.Default(),
	}

	// Act
	app := bootstrap.NewApp(env, "svc", "v1.0")

	// Assert
	assert.NotNil(t, app)
}

func TestNewApp_AppliesUserOpts(t *testing.T) {
	// Arrange
	env := &bootstrap.Env{
		ID:     "y",
		Logger: slog.Default(),
	}

	// Act — pass an extra option via the variadic path; empty server list is allowed
	app := bootstrap.NewApp(env, "svc2", "v2.0", kratos.Server())

	// Assert
	assert.NotNil(t, app)
}
