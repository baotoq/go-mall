package app_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestAdminIssuer_BaseDeployments_configureKeycloakRealm(t *testing.T) {
	for _, name := range []string{"catalog", "order"} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f, err := os.Open(name + ".yaml")
			require.NoError(t, err)
			defer f.Close()
			dec := yaml.NewDecoder(f)
			var deployment struct {
				Spec struct {
					Template struct {
						Spec struct {
							Containers []struct {
								Name string
								Env  []struct{ Name, Value string }
							}
						}
					}
				}
			}
			// Act
			require.NoError(t, dec.Decode(new(any))) // Service
			require.NoError(t, dec.Decode(&deployment))
			// Assert
			containers := deployment.Spec.Template.Spec.Containers
			require.NotEmpty(t, containers)
			require.Equal(t, name, containers[0].Name)
			var issuer string
			for _, env := range containers[0].Env {
				if env.Name == "ADMIN_KEYCLOAK_ISSUER" {
					issuer = env.Value
				}
			}
			assert.Equal(t, "http://keycloak/realms/gomall", issuer)
		})
	}
}
