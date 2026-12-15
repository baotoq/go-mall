package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"apphost/modules/aspire"
)

const daprVersion = "1.17.6"

type service struct {
	name     string
	httpPort int
	grpcPort int
	daprHTTP int
	daprGRPC int
}

func main() {
	daprd := daprRuntime()
	builder, err := aspire.CreateBuilder()
	if err != nil {
		log.Fatal(aspire.FormatError(err))
	}

	dbUser := builder.AddParameter("postgres-user", aspire.AddParameterValue("mall"))
	dbPassword := builder.AddParameter("postgres-password", aspire.AddParameterValue("mall"), aspire.AddParameterSecret(true))
	postgres := builder.AddPostgres("postgres", aspire.AddPostgresPort(5432),
		aspire.AddPostgresUserName(dbUser), aspire.AddPostgresPassword(dbPassword)).
		WithImageTag("17.6").
		WithEnvironment("POSTGRES_DB", "postgres").
		WithPgAdmin(aspire.PgAdminConfigureContainer(func(admin aspire.PgAdminContainerResource) {
			port := 5050
			admin.WithHostPort(&port)
		}))
	mall := postgres.AddDatabase("mall")
	workflow := postgres.AddDatabase("workflow")

	redisPassword := builder.AddParameter("redis-password", aspire.AddParameterValue("mall"), aspire.AddParameterSecret(true))
	redis := builder.AddRedis("redis", aspire.AddRedisPort(6379), aspire.AddRedisPassword(redisPassword)).
		WithImageTag("7-alpine").
		WithoutHttpsCertificate()

	keycloak := builder.AddContainer("keycloak", "keycloak/keycloak").
		WithImageRegistry("quay.io").
		WithImageTag("26.3.3").
		WithArgs([]string{"start-dev", "--import-realm"}).
		WithEnvironment("KC_BOOTSTRAP_ADMIN_USERNAME", "admin").
		WithEnvironment("KC_BOOTSTRAP_ADMIN_PASSWORD", "admin").
		WithEnvironment("JAVA_OPTS_APPEND", "-Xms64m -Xmx256m").
		WithBindMount("../keycloak/realm-export.json", "/opt/keycloak/data/import/realm-export.json", aspire.BindMountIsReadOnly(true)).
		WithHttpEndpoint(aspire.HttpEndpointPort(8080), aspire.HttpEndpointTargetPort(8080)).
		WithHttpHealthCheck(aspire.HttpHealthCheckPath("/realms/gomall/protocol/openid-connect/certs"))

	placement := builder.AddContainer("dapr-placement", "dapr/placement").
		WithImageRegistry("ghcr.io").
		WithImageTag(daprVersion).
		WithEntrypoint("/placement").
		WithEndpoint(aspire.EndpointName("grpc"), aspire.EndpointPort(15005), aspire.EndpointTargetPort(50005)).
		WithHttpEndpoint(aspire.HttpEndpointName("health"), aspire.HttpEndpointTargetPort(8080)).
		WithHttpHealthCheck(aspire.HttpHealthCheckEndpointName("health"), aspire.HttpHealthCheckPath("/healthz"))

	scheduler := builder.AddContainer("dapr-scheduler", "dapr/scheduler").
		WithImageRegistry("ghcr.io").
		WithImageTag(daprVersion).
		WithEntrypoint("/scheduler").
		WithArgs([]string{"--etcd-data-dir=/tmp/dapr-etcd", "--override-broadcast-host-port=127.0.0.1:15006"}).
		WithEndpoint(aspire.EndpointName("grpc"), aspire.EndpointPort(15006), aspire.EndpointTargetPort(50006)).
		WithHttpEndpoint(aspire.HttpEndpointName("health"), aspire.HttpEndpointTargetPort(8080)).
		WithHttpHealthCheck(aspire.HttpHealthCheckEndpointName("health"), aspire.HttpHealthCheckPath("/healthz"))

	apps := make(map[string]aspire.GoAppResource)
	for _, svc := range []service{
		{name: "catalog", httpPort: 8001, grpcPort: 9001, daprHTTP: 13501, daprGRPC: 15001},
		{name: "cart", httpPort: 8002, grpcPort: 9002, daprHTTP: 13502, daprGRPC: 15002},
		{name: "payment", httpPort: 8003, grpcPort: 9003, daprHTTP: 13503, daprGRPC: 15003},
		{name: "order", httpPort: 8004, grpcPort: 9004, daprHTTP: 13504, daprGRPC: 15004},
	} {
		sidecar := builder.AddExecutable(svc.name+"-dapr", daprd, ".", []string{
			"--app-id", svc.name,
			"--app-port", strconv.Itoa(svc.httpPort),
			"--dapr-http-port", strconv.Itoa(svc.daprHTTP),
			"--dapr-grpc-port", strconv.Itoa(svc.daprGRPC),
			"--dapr-listen-addresses", "127.0.0.1",
			"--dapr-internal-grpc-listen-address", "127.0.0.1",
			"--enable-metrics=false",
			"--placement-host-address", "127.0.0.1:15005",
			"--scheduler-host-address", "127.0.0.1:15006",
			"--resources-path", "./dapr/components",
			"--config", "../k8s/base/infra/dapr/workflow-config.yaml",
		}).WithHttpEndpoint(aspire.HttpEndpointPort(svc.daprHTTP), aspire.HttpEndpointIsProxied(false)).
			WithHttpHealthCheck(aspire.HttpHealthCheckPath("/v1.0/healthz/outbound"), aspire.HttpHealthCheckStatusCode(204)).
			WaitFor(redis).
			WaitFor(placement).
			WaitFor(scheduler)
		if svc.name == "order" {
			sidecar.WaitFor(workflow)
		}

		// The apps need Dapr secrets before opening their HTTP listener. The
		// sidecar can start independently and discovers the app once it listens.
		app := builder.AddGoApp(svc.name, "../..", aspire.AddGoAppPackagePath("./app/"+svc.name+"/cmd/server")).
			WithAppArgs([]any{"-conf", "./app/" + svc.name + "/configs"}).
			WithHttpEndpoint(aspire.HttpEndpointPort(svc.httpPort), aspire.HttpEndpointIsProxied(false), aspire.HttpEndpointEnv("GOMALL_HTTP_PORT")).
			WithEndpoint(aspire.EndpointName("grpc"), aspire.EndpointPort(svc.grpcPort), aspire.EndpointIsProxied(false), aspire.EndpointEnv("GOMALL_GRPC_PORT")).
			WithHttpHealthCheck(aspire.HttpHealthCheckPath("/healthz")).
			WithEnvironment("DAPR_GRPC_PORT", strconv.Itoa(svc.daprGRPC)).
			WaitFor(mall).
			WaitFor(sidecar)
		if svc.name == "catalog" {
			app.WaitFor(keycloak)
		}
		apps[svc.name] = app
	}

	web := builder.AddNextJsApp("web", "../../app/web").
		WithNpm(aspire.NpmInstallCommand("ci")).
		WithHttpEndpoint(aspire.HttpEndpointPort(3000), aspire.HttpEndpointEnv("PORT")).
		WithHttpHealthCheck(aspire.HttpHealthCheckPath("/")).
		WithEnvironment("KEYCLOAK_INTERNAL_URL", keycloak.GetEndpoint("http")).
		WithEnvironment("KEYCLOAK_CLIENT_ID", "gomall-frontend").
		WithEnvironment("KEYCLOAK_CLIENT_SECRET", "dev-secret-change-in-prod").
		WithEnvironment("AUTH_URL", "http://localhost:3000").
		WithEnvironment("NEXT_PUBLIC_API_URL", apps["catalog"].GetEndpoint("http")).
		WithEnvironment("NEXT_PUBLIC_CART_API_URL", apps["cart"].GetEndpoint("http")).
		WithEnvironment("ORDER_API_URL", apps["order"].GetEndpoint("http")).
		WaitFor(keycloak).
		WaitFor(apps["catalog"]).
		WaitFor(apps["cart"]).
		WaitFor(apps["order"]).
		WaitFor(apps["payment"])

	if secret := os.Getenv("AUTH_SECRET"); secret != "" {
		web.WithEnvironment("AUTH_SECRET", secret)
	}

	builder.AddExecutable("web-e2e", "npm", "../../app/web", []string{"run", "test:e2e", "--", "--workers=2"}).
		WithExplicitStart().
		WithParentRelationship(web).
		WithEnvironment("GOMALL_E2E_USE_RUNNING_STACK", "1").
		WithEnvironment("GOMALL_E2E_WEB_URL", web.GetEndpoint("http")).
		WithEnvironment("GOMALL_E2E_CATALOG_URL", apps["catalog"].GetEndpoint("http")).
		WithEnvironment("GOMALL_E2E_CART_URL", apps["cart"].GetEndpoint("http")).
		WithEnvironment("GOMALL_E2E_ORDER_URL", apps["order"].GetEndpoint("http")).
		WaitFor(web)

	application, err := builder.Build()
	if err != nil {
		log.Fatal(aspire.FormatError(err))
	}
	if err := application.Run(); err != nil {
		log.Fatal(aspire.FormatError(err))
	}
}

func daprRuntime() string {
	path := os.Getenv("DAPRD_PATH")
	if path == "" {
		if installed, err := exec.LookPath("daprd"); err == nil {
			return installed
		}
		home, err := os.UserHomeDir()
		if err != nil {
			log.Fatal(err)
		}
		path = filepath.Join(home, ".dapr", "bin", "daprd")
		if os.PathSeparator == '\\' {
			path += ".exe"
		}
	}
	resolved, err := exec.LookPath(path)
	if err != nil {
		log.Fatalf("daprd is required; run dapr init --slim or set DAPRD_PATH: %v", err)
	}
	return resolved
}
