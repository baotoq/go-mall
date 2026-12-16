package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"apphost/modules/aspire"
)

const daprVersion = "1.19.3"

type service struct {
	name     string
	httpPort int
	grpcPort int
	daprHTTP int
	daprGRPC int
}

func main() {
	daprd := daprRuntime()
	if os.Getenv("GOMALL_E2E_OWNED_STACK") == "1" {
		version, err := exec.Command(daprd, "--version").Output()
		if err != nil || strings.TrimSpace(string(version)) != daprVersion {
			log.Fatalf("E2E requires daprd %s; install the matching runtime or set DAPRD_PATH", daprVersion)
		}
	}
	builder, err := aspire.CreateBuilder()
	if err != nil {
		log.Fatal(aspire.FormatError(err))
	}
	profile := os.Getenv("GOMALL_E2E_PROFILE")
	offset := 0
	if raw := os.Getenv("GOMALL_E2E_PORT_OFFSET"); raw != "" {
		offset, err = strconv.Atoi(raw)
		if err != nil || offset < 0 || offset > 40000 {
			log.Fatal("invalid GOMALL_E2E_PORT_OFFSET")
		}
	}
	port := func(base int) int { return base + offset }
	loopback := func(base int) string { return "127.0.0.1:" + strconv.Itoa(port(base)) }
	components := "./dapr/components"
	if offset != 0 {
		dir, err := os.MkdirTemp("", "gomall-dapr-e2e-")
		if err != nil {
			log.Fatal(err)
		}
		defer os.RemoveAll(dir)
		secrets := filepath.Join(dir, "dev-secrets.json")
		for src, replacement := range map[string]*strings.Replacer{
			"./dapr/dev-secrets.json":              strings.NewReplacer("127.0.0.1:5432", loopback(5432), "127.0.0.1:8080", loopback(8080)),
			"./dapr/components/secretstore.yaml":   strings.NewReplacer("./dapr/dev-secrets.json", secrets),
			"./dapr/components/pubsub.yaml":        strings.NewReplacer("127.0.0.1:6379", loopback(6379)),
			"./dapr/components/workflowstore.yaml": strings.NewReplacer(),
		} {
			data, err := os.ReadFile(src)
			if err != nil {
				log.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, filepath.Base(src)), []byte(replacement.Replace(string(data))), 0600); err != nil {
				log.Fatal(err)
			}
		}
		components = dir
	}
	orderConfig := "./app/order/configs"
	if profile == "saga" || profile == "recovery" {
		dir, err := os.MkdirTemp("", "gomall-order-e2e-")
		if err != nil {
			log.Fatal(err)
		}
		defer os.RemoveAll(dir)
		base, err := os.ReadFile("../../app/order/configs/config.yaml")
		if err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "00-config.yaml"), base, 0600); err != nil {
			log.Fatal(err)
		}
		override := "saga:\n  enabled: true\n  max_payment_attempts: 2\n  payment_initial_delay: 0.1s\n  payment_backoff_max: 1s\n"
		if profile == "recovery" {
			override += "  mark_paid_retry_max: 2\n  mark_paid_budget: 10s\n  drain_timeout: 1s\n  per_attempt_timeout: 90s\n  purge_interval: 2s\n"
		} else {
			override += "  per_attempt_timeout: 15s\n"
		}
		if err := os.WriteFile(filepath.Join(dir, "99-e2e.yaml"), []byte(override), 0600); err != nil {
			log.Fatal(err)
		}
		orderConfig = dir
	}

	dbUser := builder.AddParameter("postgres-user", aspire.AddParameterValue("mall"))
	dbPassword := builder.AddParameter("postgres-password", aspire.AddParameterValue("mall"), aspire.AddParameterSecret(true))
	postgres := builder.AddPostgres("postgres", aspire.AddPostgresPort(port(5432)),
		aspire.AddPostgresUserName(dbUser), aspire.AddPostgresPassword(dbPassword)).
		WithImageTag("17.6").
		WithEnvironment("POSTGRES_DB", "postgres").
		WithPgAdmin(aspire.PgAdminConfigureContainer(func(admin aspire.PgAdminContainerResource) {
			adminPort := port(5050)
			admin.WithHostPort(&adminPort)
		}))
	mall := postgres.AddDatabase("mall")
	workflow := postgres.AddDatabase("workflow")

	redisPassword := builder.AddParameter("redis-password", aspire.AddParameterValue("mall"), aspire.AddParameterSecret(true))
	redis := builder.AddRedis("redis", aspire.AddRedisPort(port(6379)), aspire.AddRedisPassword(redisPassword)).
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
		WithHttpEndpoint(aspire.HttpEndpointPort(port(8080)), aspire.HttpEndpointTargetPort(8080)).
		WithHttpHealthCheck(aspire.HttpHealthCheckPath("/realms/gomall/protocol/openid-connect/certs"))

	placement := builder.AddContainer("dapr-placement", "dapr/placement").
		WithImageRegistry("ghcr.io").
		WithImageTag(daprVersion).
		WithEntrypoint("/placement").
		WithEndpoint(aspire.EndpointName("grpc"), aspire.EndpointPort(port(15005)), aspire.EndpointTargetPort(50005)).
		WithHttpEndpoint(aspire.HttpEndpointName("health"), aspire.HttpEndpointTargetPort(8080)).
		WithHttpHealthCheck(aspire.HttpHealthCheckEndpointName("health"), aspire.HttpHealthCheckPath("/healthz"))

	scheduler := builder.AddContainer("dapr-scheduler", "dapr/scheduler").
		WithImageRegistry("ghcr.io").
		WithImageTag(daprVersion).
		WithEntrypoint("/scheduler").
		WithArgs([]string{"--etcd-data-dir=/tmp/dapr-etcd", "--override-broadcast-host-port=" + loopback(15006)}).
		WithEndpoint(aspire.EndpointName("grpc"), aspire.EndpointPort(port(15006)), aspire.EndpointTargetPort(50006)).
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
			"--app-port", strconv.Itoa(port(svc.httpPort)),
			"--dapr-http-port", strconv.Itoa(port(svc.daprHTTP)),
			"--dapr-grpc-port", strconv.Itoa(port(svc.daprGRPC)),
			"--dapr-listen-addresses", "127.0.0.1",
			"--dapr-internal-grpc-listen-address", "127.0.0.1",
			"--enable-metrics=false",
			"--placement-host-address", loopback(15005),
			"--scheduler-host-address", loopback(15006),
			"--resources-path", components,
			"--config", "../k8s/base/infra/dapr/workflow-config.yaml",
		}).WithHttpEndpoint(aspire.HttpEndpointPort(port(svc.daprHTTP)), aspire.HttpEndpointIsProxied(false)).
			WithHttpHealthCheck(aspire.HttpHealthCheckPath("/v1.0/healthz/outbound"), aspire.HttpHealthCheckStatusCode(204)).
			WaitFor(redis).
			WaitFor(placement).
			WaitFor(scheduler)
		if svc.name == "order" {
			sidecar.WaitFor(workflow)
		}

		// The apps need Dapr secrets before opening their HTTP listener. The
		// sidecar can start independently and discovers the app once it listens.
		configDir := "./app/" + svc.name + "/configs"
		if svc.name == "order" {
			configDir = orderConfig
		}
		app := builder.AddGoApp(svc.name, "../..", aspire.AddGoAppPackagePath("./app/"+svc.name+"/cmd/server")).
			WithAppArgs([]any{"-conf", configDir}).
			WithHttpEndpoint(aspire.HttpEndpointPort(port(svc.httpPort)), aspire.HttpEndpointIsProxied(false), aspire.HttpEndpointEnv("GOMALL_HTTP_PORT")).
			WithEndpoint(aspire.EndpointName("grpc"), aspire.EndpointPort(port(svc.grpcPort)), aspire.EndpointIsProxied(false), aspire.EndpointEnv("GOMALL_GRPC_PORT")).
			WithHttpHealthCheck(aspire.HttpHealthCheckPath("/healthz")).
			WithEnvironment("DAPR_GRPC_PORT", strconv.Itoa(port(svc.daprGRPC))).
			WaitFor(mall).
			WaitFor(sidecar)
		if svc.name == "catalog" || svc.name == "payment" || svc.name == "order" {
			app.WaitFor(keycloak)
		}
		apps[svc.name] = app
	}

	web := builder.AddNextJsApp("web", "../../app/web").
		WithNpm(aspire.NpmInstallCommand("ci"), aspire.NpmInstall(os.Getenv("GOMALL_E2E_OWNED_STACK") != "1")).
		WithHttpEndpoint(aspire.HttpEndpointPort(port(3000)), aspire.HttpEndpointEnv("PORT")).
		WithHttpHealthCheck(aspire.HttpHealthCheckPath("/")).
		WithEnvironment("KEYCLOAK_INTERNAL_URL", keycloak.GetEndpoint("http")).
		WithEnvironment("KEYCLOAK_CLIENT_ID", "gomall-frontend").
		WithEnvironment("KEYCLOAK_CLIENT_SECRET", "dev-secret-change-in-prod").
		WithEnvironment("AUTH_URL", "http://localhost:"+strconv.Itoa(port(3000))).
		WithEnvironment("NEXT_PUBLIC_API_URL", apps["catalog"].GetEndpoint("http")).
		WithEnvironment("NEXT_PUBLIC_CART_API_URL", apps["cart"].GetEndpoint("http")).
		WaitFor(keycloak).
		WaitFor(apps["catalog"]).
		WaitFor(apps["cart"]).
		WaitFor(apps["order"]).
		WaitFor(apps["payment"])

	var webOrderEndpoint any = apps["order"].GetEndpoint("http")
	if proxy := os.Getenv("GOMALL_E2E_ORDER_PROXY_URL"); profile == "recovery" && proxy != "" {
		webOrderEndpoint = proxy
	}
	web.WithEnvironment("ORDER_API_URL", webOrderEndpoint)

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
		WithEnvironment("GOMALL_E2E_PAYMENT_URL", apps["payment"].GetEndpoint("http")).
		WithEnvironment("GOMALL_E2E_KEYCLOAK_URL", keycloak.GetEndpoint("http")).
		WithEnvironment("GOMALL_E2E_PROFILE", profile).
		WithEnvironment("GOMALL_E2E_PORT_OFFSET", strconv.Itoa(offset)).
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
