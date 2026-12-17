package main

import (
	"encoding/json"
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
	name        string
	httpPort    int
	grpcPort    int
	daprHTTP    int
	daprGRPC    int
	dedicatedDB bool
}

func main() {
	daprd := daprRuntime()
	ownedE2E := os.Getenv("GOMALL_E2E_OWNED_STACK") == "1"
	if ownedE2E {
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
	temporalProfile := ownedE2E && profile == "temporal"
	components := "./dapr/components"
	if offset != 0 || temporalProfile {
		dir, err := os.MkdirTemp("", "gomall-dapr-e2e-")
		if err != nil {
			log.Fatal(err)
		}
		defer os.RemoveAll(dir)
		components = filepath.Join(dir, "components")
		if err := os.Mkdir(components, 0700); err != nil {
			log.Fatal(err)
		}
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
			text := replacement.Replace(string(data))
			if temporalProfile && src == "./dapr/dev-secrets.json" {
				var secrets struct {
					Secrets map[string]string `json:"secrets"`
				}
				if err := json.Unmarshal([]byte(text), &secrets); err != nil || secrets.Secrets == nil {
					log.Fatal("invalid isolated E2E secretstore file")
				}
				for _, service := range []string{"order", "payment", "catalog"} {
					secrets.Secrets[strings.ToUpper(service)+"_DATABASE_CONNECTION_STRING"] =
						"postgres://mall:mall@" + loopback(5432) + "/" + service + "-pilot?sslmode=disable"
				}
				encoded, err := json.Marshal(secrets)
				if err != nil {
					log.Fatal(err)
				}
				text = string(encoded)
			}
			destination := filepath.Join(components, filepath.Base(src))
			if src == "./dapr/dev-secrets.json" {
				destination = secrets
			}
			if err := os.WriteFile(destination, []byte(text), 0600); err != nil {
				log.Fatal(err)
			}
		}
	}
	orderConfig := "./app/order/configs"
	if profile == "saga" || profile == "recovery" || temporalProfile {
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

	realmFile := "../keycloak/realm-export.json"
	if ownedE2E {
		if fixtureRealm := os.Getenv("GOMALL_E2E_REALM_FILE"); fixtureRealm != "" {
			realmFile = fixtureRealm
		}
	}
	keycloak := builder.AddContainer("keycloak", "keycloak/keycloak").
		WithImageRegistry("quay.io").
		WithImageTag("26.3.3").
		WithArgs([]string{"start-dev", "--import-realm"}).
		WithEnvironment("KC_BOOTSTRAP_ADMIN_USERNAME", "admin").
		WithEnvironment("KC_BOOTSTRAP_ADMIN_PASSWORD", "admin").
		WithEnvironment("JAVA_OPTS_APPEND", "-Xms64m -Xmx256m").
		WithBindMount(realmFile, "/opt/keycloak/data/import/realm-export.json", aspire.BindMountIsReadOnly(true)).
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
	services := []service{
		{name: "catalog", httpPort: 8001, grpcPort: 9001, daprHTTP: 13501, daprGRPC: 15001},
		{name: "cart", httpPort: 8002, grpcPort: 9002, daprHTTP: 13502, daprGRPC: 15002},
		{name: "payment", httpPort: 8003, grpcPort: 9003, daprHTTP: 13503, daprGRPC: 15003},
		{name: "order", httpPort: 8004, grpcPort: 9004, daprHTTP: 13504, daprGRPC: 15004},
		{name: "identity", httpPort: 8005, daprHTTP: 13505, daprGRPC: 15007, dedicatedDB: true},
		{name: "shipping", httpPort: 8007, daprHTTP: 13507, daprGRPC: 15009, dedicatedDB: true},
		{name: "notification", httpPort: 8008, daprHTTP: 13508, daprGRPC: 15010, dedicatedDB: true},
		{name: "reviews", httpPort: 8013, daprHTTP: 13513, daprGRPC: 15015, dedicatedDB: true},
		{name: "wishlist", httpPort: 8014, daprHTTP: 13514, daprGRPC: 15017, dedicatedDB: true},
		{name: "recommendation", httpPort: 8015, daprHTTP: 13515, daprGRPC: 15019, dedicatedDB: true},
		{name: "returns", httpPort: 8016, daprHTTP: 13516, daprGRPC: 15018, dedicatedDB: true},
	}
	if os.Getenv("GOMALL_LOCAL_REPORTING") == "1" {
		services = append(services, service{name: "reporting", httpPort: 8024, daprHTTP: 13524, daprGRPC: 15024, dedicatedDB: true})
	}
	for _, svc := range services {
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
			WithHttpHealthCheck(aspire.HttpHealthCheckPath("/healthz")).
			WithEnvironment("DAPR_GRPC_PORT", strconv.Itoa(port(svc.daprGRPC))).
			WaitFor(sidecar).
			WaitFor(keycloak)
		if os.Getenv("GOMALL_E2E_OWNED_STACK") != "1" {
			if os.Getenv("GOMALL_LOCAL_METRICS") == "1" {
				app.WithEnvironment("GOMALL_METRICS_ADDR", loopback(20000+svc.httpPort-8000))
			}
			if endpoint := os.Getenv("GOMALL_OTLP_ENDPOINT"); endpoint != "" {
				app.WithEnvironment("GOMALL_OTLP_ENDPOINT", endpoint)
			}
		}
		if svc.grpcPort != 0 {
			app.WithEndpoint(aspire.EndpointName("grpc"), aspire.EndpointPort(port(svc.grpcPort)), aspire.EndpointIsProxied(false), aspire.EndpointEnv("GOMALL_GRPC_PORT"))
		}
		if svc.dedicatedDB {
			app.WaitFor(postgres.AddDatabase(svc.name+"-db")).
				WithEnvironment("KEYCLOAK_INTERNAL_URL", keycloak.GetEndpoint("http"))
		} else if temporalProfile && svc.name != "cart" {
			app.WaitFor(postgres.AddDatabase(svc.name + "-pilot"))
		} else {
			// Keep the original fixture DB for legacy service recovery tests.
			app.WaitFor(mall)
		}
		switch svc.name {
		case "catalog":
			if ownedE2E {
				app.WithEnvironment("CATALOG_DETAIL_CACHE_TTL", "30s").
					WithEnvironment("GOMALL_METRICS_ADDR", loopback(20001)).
					WithEnvironment("GOMALL_OTLP_ENDPOINT", "")
			}
			fixtures := "0"
			if ownedE2E {
				fixtures = "1"
			}
			app.WithEnvironment("GOMALL_ENABLE_LOCAL_FIXTURES", fixtures).
				WithEnvironment("KEYCLOAK_INTERNAL_URL", keycloak.GetEndpoint("http"))
			// Local fixture stack uses PostgreSQL; don't inherit a remote index.
			app.WithEnvironment("MEILISEARCH_URL", "").
				WithEnvironment("MEILISEARCH_API_KEY", "")
		case "payment":
			if ownedE2E {
				app.WithEnvironment("PAYMENT_GATEWAY", "ledger")
			}
		case "reviews", "returns":
			app.WithEnvironment("ORDER_GRPC_ADDR", loopback(9004)).WaitFor(apps["order"])
		case "identity":
			app.WithEnvironment("IDENTITY_ENABLE_RELAY", "true")
		case "shipping":
			app.WithEnvironment("SHIPPING_ENABLE_SIMULATOR", "true")
		case "notification":
			// Local capture only, even if the parent shell enables delivery.
			app.WithEnvironment("NOTIFICATION_ENABLE_SMTP", "false").
				WithEnvironment("NOTIFICATION_ENABLE_WEBHOOK", "false")
		}
		if svc.name == "order" {
			if ownedE2E {
				engine := "dapr"
				if temporalProfile {
					engine = "temporal"
					endpoint := os.Getenv("GOMALL_E2E_TEMPORAL_ADDR")
					if endpoint != loopback(7233) {
						log.Fatal("temporal E2E needs the owned loopback Temporal server")
					}
					app.WithEnvironment("GOMALL_TEMPORAL_ADDRESS", endpoint).
						WithEnvironment("GOMALL_TEMPORAL_NAMESPACE", "gomall-e2e").
						WithEnvironment("GOMALL_TEMPORAL_TASK_QUEUE", "gomall-e2e-checkout")
				}
				tax, shipping, currency, rates := "", "", "", ""
				if profile == "pricing" {
					tax, shipping, currency, rates = "1000", "400", "USD", os.Getenv("GOMALL_E2E_FIXED_RATES")
					if rates == "" {
						log.Fatal("pricing E2E needs isolated fixed rates")
					}
				}
				app.WithEnvironment("GOMALL_CHECKOUT_ENGINE", engine).
					WithEnvironment("ORDER_TAX_BPS", tax).
					WithEnvironment("ORDER_SHIPPING_CENTS", shipping).
					WithEnvironment("ORDER_SHIPPING_CURRENCY", currency).
					WithEnvironment("ORDER_FX_RATES_JSON", rates)
			}
			app.WithEnvironment("CATALOG_GRPC_ADDR", loopback(9001)).
				WithEnvironment("KEYCLOAK_INTERNAL_URL", keycloak.GetEndpoint("http")).
				WaitFor(apps["catalog"])
		}
		apps[svc.name] = app
	}

	if os.Getenv("GOMALL_LOCAL_GATEWAY") == "1" {
		gateway := builder.AddGoApp("gateway", "../..", aspire.AddGoAppPackagePath("./app/gateway/cmd/server")).
			WithHttpEndpoint(aspire.HttpEndpointPort(port(8017)), aspire.HttpEndpointIsProxied(false), aspire.HttpEndpointEnv("GOMALL_HTTP_PORT")).
			WithHttpHealthCheck(aspire.HttpHealthCheckPath("/healthz")).
			WithEnvironment("GATEWAY_KEYCLOAK_ORIGIN", "http://"+loopback(8080)).
			WithEnvironment("KEYCLOAK_INTERNAL_URL", keycloak.GetEndpoint("http")).
			WaitFor(keycloak)
		if os.Getenv("GOMALL_E2E_OWNED_STACK") != "1" {
			if os.Getenv("GOMALL_LOCAL_METRICS") == "1" {
				gateway.WithEnvironment("GOMALL_METRICS_ADDR", loopback(20017))
			}
			if endpoint := os.Getenv("GOMALL_OTLP_ENDPOINT"); endpoint != "" {
				gateway.WithEnvironment("GOMALL_OTLP_ENDPOINT", endpoint)
			}
		}
		for _, target := range []struct {
			name, env string
			base      int
		}{
			{"catalog", "CATALOG", 8001}, {"cart", "CART", 8002}, {"order", "ORDER", 8004},
			{"identity", "IDENTITY", 8005}, {"shipping", "SHIPPING", 8007}, {"reviews", "REVIEWS", 8013},
			{"wishlist", "WISHLIST", 8014}, {"recommendation", "RECOMMENDATION", 8015}, {"returns", "RETURNS", 8016},
		} {
			gateway.WithEnvironment("GATEWAY_"+target.env+"_ORIGIN", "http://"+loopback(target.base)).
				WaitFor(apps[target.name])
		}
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
		WithEnvironment("IDENTITY_API_URL", apps["identity"].GetEndpoint("http")).
		WithEnvironment("NOTIFICATION_API_URL", apps["notification"].GetEndpoint("http")).
		WithEnvironment("REVIEW_API_URL", apps["reviews"].GetEndpoint("http")).
		WithEnvironment("WISHLIST_API_URL", apps["wishlist"].GetEndpoint("http")).
		WithEnvironment("RECOMMENDATION_API_URL", apps["recommendation"].GetEndpoint("http")).
		WithEnvironment("RETURNS_API_URL", apps["returns"].GetEndpoint("http")).
		WithEnvironment("NEXT_TELEMETRY_DISABLED", "1").
		WaitFor(keycloak).
		WaitFor(apps["catalog"]).
		WaitFor(apps["cart"]).
		WaitFor(apps["order"]).
		WaitFor(apps["payment"]).
		WaitFor(apps["identity"]).
		WaitFor(apps["notification"]).
		WaitFor(apps["reviews"]).
		WaitFor(apps["wishlist"]).
		WaitFor(apps["recommendation"]).
		WaitFor(apps["returns"])

	if ownedE2E {
		web.WithEnvironment("GOMALL_E2E_OWNED_STACK", "1").
			WithEnvironment("GOMALL_FLAGS_FILE", os.Getenv("GOMALL_E2E_FLAGS_FILE")).
			WithEnvironment("GOMALL_FLAG_ENV", "test").
			WithEnvironment("GOMALL_FLAGS_ROLLOUT_KEY", "")
	}
	if reporting, ok := apps["reporting"]; ok {
		web.WithEnvironment("REPORTING_API_URL", reporting.GetEndpoint("http")).WaitFor(reporting)
	}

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
