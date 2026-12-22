package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"flow-analytics-backend/internal/alert"
	"flow-analytics-backend/internal/auth"
	"flow-analytics-backend/internal/billing"
	"flow-analytics-backend/internal/controller"
	"flow-analytics-backend/internal/ingest"
	"flow-analytics-backend/internal/librenms"
	"flow-analytics-backend/internal/middleware"
	"flow-analytics-backend/internal/model"
	"flow-analytics-backend/internal/netbox"
	"flow-analytics-backend/internal/repository"
	"flow-analytics-backend/internal/syncer"
	"flow-analytics-backend/internal/system"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

func securityHeadersMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Frame-Options", "DENY")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Header("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self' data:; img-src 'self' data: blob:; connect-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'self'")
		c.Next()
	}
}

func buildCORSMiddleware(rawOrigins string) gin.HandlerFunc {
	var allowed []string
	allowAll := false
	for _, item := range strings.Split(rawOrigins, ",") {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		if trimmed == "*" {
			allowAll = true
		}
		allowed = append(allowed, trimmed)
	}
	if len(allowed) == 0 {
		return nil
	}

	cfg := cors.Config{
		AllowMethods:  []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:  []string{"Origin", "Content-Type", "Accept", "Authorization"},
		ExposeHeaders: []string{"Content-Length"},
	}
	if allowAll {
		cfg.AllowAllOrigins = true
		cfg.AllowCredentials = false
	} else {
		cfg.AllowOrigins = allowed
		cfg.AllowCredentials = true
	}
	return cors.New(cfg)
}

func main() {
	listenHost := flag.String("listen", "0.0.0.0", "HTTP Server Bind Host (set 127.0.0.1 behind Nginx)")
	port := flag.String("port", "8080", "HTTP Server Port")
	chAddr := flag.String("ch-addr", "127.0.0.1:9000", "ClickHouse Native Address")
	chDB := flag.String("ch-db", "ntopng", "ClickHouse Database")
	chUser := flag.String("ch-user", "default", "ClickHouse Username")
	chPass := flag.String("ch-pass", "", "ClickHouse Password")
	kafkaBrokers := flag.String("kafka-brokers", "", "Comma-separated Kafka broker addresses (e.g. 127.0.0.1:9092)")
	kafkaTopic := flag.String("kafka-topic", "netflow-raw", "Kafka topic for flow ingestion")
	kafkaGroup := flag.String("kafka-group", "flow-backend-clickhouse-ingestor", "Kafka consumer group ID")
	flag.Parse()

	if envHost := os.Getenv("LISTEN_HOST"); envHost != "" {
		*listenHost = envHost
	}
	if envPort := os.Getenv("PORT"); envPort != "" {
		*port = envPort
	}
	if envAddr := os.Getenv("CLICKHOUSE_ADDR"); envAddr != "" {
		*chAddr = envAddr
	}
	if envKB := os.Getenv("KAFKA_BROKERS"); envKB != "" {
		*kafkaBrokers = envKB
	}
	if envKT := os.Getenv("KAFKA_TOPIC"); envKT != "" {
		*kafkaTopic = envKT
	}
	if envKG := os.Getenv("KAFKA_GROUP"); envKG != "" {
		*kafkaGroup = envKG
	}

	auth.InitJWTSecret()

	log.Printf("[*] Starting Flow Analytics API Server on %s:%s", *listenHost, *port)
	log.Printf("[*] Connecting to ClickHouse at %s (DB: %s)", *chAddr, *chDB)

	repo, err := repository.NewClickHouseRepo(*chAddr, *chDB, *chUser, *chPass)
	if err != nil {
		log.Fatalf("[FATAL] ClickHouse initialization failed: %v", err)
	}

	// Ensure configuration tables exist
	initCtx, initCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := repo.EnsureConfigTables(initCtx); err != nil {
		log.Printf("[WARN] Failed to ensure config tables: %v", err)
	}
	initCancel()

	gin.SetMode(gin.ReleaseMode)
	r := gin.Default()
	r.Use(securityHeadersMiddleware())

	// Restrict CORS to explicit CORS_ALLOWED_ORIGINS whitelist (same-origin by default)
	if corsMW := buildCORSMiddleware(os.Getenv("CORS_ALLOWED_ORIGINS")); corsMW != nil {
		r.Use(corsMW)
	}

	// Enforce JWT Authentication for API endpoints
	r.Use(middleware.JWTAuthMiddleware())

	sysConfigs, _ := repo.GetSystemConfigs(context.Background())
	libreURL := sysConfigs["librenms_url"]
	if libreURL == "" {
		libreURL = os.Getenv("LIBRENMS_URL")
		if libreURL == "" {
			libreURL = "http://librenms.example.com/api/v0"
		}
	}
	libreToken := sysConfigs["librenms_token"]
	if libreToken == "" {
		libreToken = os.Getenv("LIBRENMS_TOKEN")
		if libreToken == "" {
			libreToken = ""
		}
	}
	netboxURL := sysConfigs["netbox_url"]
	if netboxURL == "" {
		netboxURL = os.Getenv("NETBOX_URL")
		if netboxURL == "" {
			netboxURL = "http://netbox.example.com/api/"
		}
	}
	netboxToken := sysConfigs["netbox_token"]
	if netboxToken == "" {
		netboxToken = os.Getenv("NETBOX_TOKEN")
		if netboxToken == "" {
			netboxToken = ""
		}
	}

	libreClient := librenms.NewClient(libreURL, libreToken)
	log.Printf("[*] LibreNMS Integration initialized: %s", libreURL)

	netboxClient := netbox.NewClient(netboxURL, netboxToken)
	log.Printf("[*] NetBox Integration initialized: %s", netboxURL)

	// Initialize LDAP Client
	ldapClient := auth.NewLDAPClient(&model.LdapSettings{
		Enabled:      sysConfigs["ldap_enabled"] == "true",
		URL:          sysConfigs["ldap_url"],
		BaseDN:       sysConfigs["ldap_base_dn"],
		BindDN:       sysConfigs["ldap_bind_dn"],
		BindPassword: sysConfigs["ldap_bind_password"],
		UserFilter:   sysConfigs["ldap_user_filter"],
		DefaultRole:  sysConfigs["ldap_default_role"],
	})
	log.Printf("[*] LDAP Integration initialized: enabled=%v, url=%s", sysConfigs["ldap_enabled"] == "true", sysConfigs["ldap_url"])

	// Initialize Auth Service & Controller
	authService := auth.NewAuthService(repo, ldapClient)
	authCtrl := controller.NewAuthController(authService)
	authCtrl.SetRepo(repo)
	authCtrl.RegisterRoutes(r)

	// Initialize IPResolver & NetBox Syncer
	ipResolver := repository.NewIPResolver()
	netboxSyncer := syncer.NewNetboxSyncer(repo, netboxClient, ipResolver)
	netboxSyncer.Start(context.Background())

	// Initialize and Start Practical Alert Engine (after IPResolver warm-up for internal IP attribution)
	alertFile := "/opt/flow-backend/alert_output.json"
	if _, err := os.Stat("/opt/flow-backend"); os.IsNotExist(err) {
		alertFile = "alert_output.json"
	}
	alertEngine := alert.NewEngine(repo, ipResolver, alertFile)
	alertEngine.Start()

	// Initialize and Start Auto-Discovery and LibreNMS Syncer Engine (scans every 30s)
	syncerEngine := syncer.NewAutoDiscoverSyncer(repo, libreClient, 30*time.Second)
	syncerEngine.Start()

	// Initialize and Start Async Worker-Pool Device Overview Cache (20s TTL, 8 LibreNMS workers)
	overviewCache := syncer.NewDeviceOverviewCache(repo.QueryDeviceOverview, libreClient, 20*time.Second, 8)
	overviewCache.Start()

	trafficCtrl := controller.NewTrafficController(repo, alertEngine, libreClient, syncerEngine, netboxClient, ipResolver)
	trafficCtrl.SetOverviewCache(overviewCache)
	trafficCtrl.RegisterRoutes(r)

	// Initialize System Manager (services status, restart, one-click inspection)
	sysMgr := system.NewManager(repo, libreClient, netboxClient, ldapClient)

	// Start Kafka Consumer Worker for buffered ClickHouse ingestion if brokers are configured
	if strings.TrimSpace(*kafkaBrokers) != "" {
		brokers := strings.Split(*kafkaBrokers, ",")
		kafkaConsumer := ingest.NewKafkaClickHouseConsumer(brokers, *kafkaTopic, *kafkaGroup, repo)
		kafkaConsumer.Start()
		sysMgr.SetIngestStatsProvider(kafkaConsumer.Stats)
		log.Printf("[*] Kafka Consumer Worker enabled (brokers=%v, topic=%s, group=%s)", brokers, *kafkaTopic, *kafkaGroup)
	}

	configCtrl := controller.NewConfigController(repo, alertEngine, libreClient, syncerEngine, netboxClient, ldapClient, netboxSyncer, ipResolver, sysMgr)
	configCtrl.SetOverviewCache(overviewCache)
	configCtrl.RegisterRoutes(r)

	govCtrl := controller.NewGovernanceController(repo)
	govCtrl.RegisterRoutes(r)

	emailCenterCtrl := controller.NewEmailCenterController(repo, alertEngine)
	emailCenterCtrl.RegisterRoutes(r)

	billingSched := billing.NewBillingScheduler(repo)
	billingSched.Start()

	// Serve Vite-built Offline Frontend Bundle via Go embed.FS (Zero external CDN)
	if err := registerEmbeddedFrontend(r); err != nil {
		log.Printf("[!] Failed to mount embedded frontend dist: %v, falling back to filesystem", err)
		indexPath := "frontend/index.html"
		staticDir := "frontend"
		if _, statErr := os.Stat(indexPath); statErr != nil {
			indexPath = "/opt/flow-backend/frontend/index.html"
			staticDir = "/opt/flow-backend/frontend"
		}
		serveFallback := func(c *gin.Context) {
			c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
			c.File(indexPath)
		}
		r.GET("/", serveFallback)
		r.HEAD("/", serveFallback)
		r.Static("/frontend", staticDir)
	}

	addr := fmt.Sprintf("%s:%s", *listenHost, *port)
	log.Printf("[+] RESTful API listening on http://%s", addr)
	if err := r.Run(addr); err != nil {
		log.Fatalf("[FATAL] Failed to start HTTP server: %v", err)
	}
}
