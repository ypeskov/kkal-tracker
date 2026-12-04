package server

import (
	"database/sql"
	"embed"
	"fmt"
	"log/slog"
	"net/http"

	"ypeskov/kkal-tracker/internal/auth"
	"ypeskov/kkal-tracker/internal/config"
	aihandler "ypeskov/kkal-tracker/internal/handlers/ai"
	apidatahandler "ypeskov/kkal-tracker/internal/handlers/apidata"
	apikeyhandler "ypeskov/kkal-tracker/internal/handlers/apikey"
	authhandler "ypeskov/kkal-tracker/internal/handlers/auth"
	"ypeskov/kkal-tracker/internal/handlers/calories"
	exporthandler "ypeskov/kkal-tracker/internal/handlers/export"
	"ypeskov/kkal-tracker/internal/handlers/ingredients"
	languageshandler "ypeskov/kkal-tracker/internal/handlers/languages"
	"ypeskov/kkal-tracker/internal/handlers/mcpserver"
	metricshandler "ypeskov/kkal-tracker/internal/handlers/metrics"
	preferenceshandler "ypeskov/kkal-tracker/internal/handlers/preferences"
	"ypeskov/kkal-tracker/internal/handlers/profile"
	reportshandler "ypeskov/kkal-tracker/internal/handlers/reports"
	skillhandler "ypeskov/kkal-tracker/internal/handlers/skill"
	"ypeskov/kkal-tracker/internal/handlers/static"
	weighthandler "ypeskov/kkal-tracker/internal/handlers/weight"
	"ypeskov/kkal-tracker/internal/middleware"
	"ypeskov/kkal-tracker/internal/repositories"
	aiservice "ypeskov/kkal-tracker/internal/services/ai"
	apikeyservice "ypeskov/kkal-tracker/internal/services/apikey"
	authservice "ypeskov/kkal-tracker/internal/services/auth"
	calorieservice "ypeskov/kkal-tracker/internal/services/calorie"
	emailservice "ypeskov/kkal-tracker/internal/services/email"
	exportservice "ypeskov/kkal-tracker/internal/services/export"
	ingredientservice "ypeskov/kkal-tracker/internal/services/ingredient"
	metricsservice "ypeskov/kkal-tracker/internal/services/metrics"
	preferencesservice "ypeskov/kkal-tracker/internal/services/preferences"
	profileservice "ypeskov/kkal-tracker/internal/services/profile"
	reportsservice "ypeskov/kkal-tracker/internal/services/reports"
	skillservice "ypeskov/kkal-tracker/internal/services/skill"
	totalsservice "ypeskov/kkal-tracker/internal/services/totals"
	weightservice "ypeskov/kkal-tracker/internal/services/weight"

	"github.com/labstack/echo/v5"
	echomiddleware "github.com/labstack/echo/v5/middleware"
)

// newMCPHandler builds the MCP endpoint; a variable so that a test can make the build fail
var newMCPHandler = mcpserver.New

// Server holds all the dependencies and repositories
type Server struct {
	config         *config.Config
	logger         *slog.Logger
	db             *sql.DB
	staticFiles    embed.FS
	userRepo       repositories.UserRepository
	tokenRepo      repositories.ActivationTokenRepository
	calorieRepo    repositories.CalorieEntryRepository
	ingredientRepo repositories.IngredientRepository
	weightRepo     repositories.WeightHistoryRepository
	apiKeyRepo     repositories.APIKeyRepository
	preferenceRepo repositories.UserPreferenceRepository
	sessionRepo    repositories.UserSessionRepository
}

// setupRepositories configures the repositories; SQLite is the only supported database
func (s *Server) setupRepositories() {
	s.userRepo = repositories.NewUserRepository(s.db, s.logger, repositories.DialectSQLite)
	s.tokenRepo = repositories.NewActivationTokenRepository(s.db, repositories.DialectSQLite, s.logger)
	s.calorieRepo = repositories.NewCalorieEntryRepository(s.db, s.logger, repositories.DialectSQLite)
	s.ingredientRepo = repositories.NewIngredientRepository(s.db, s.logger, repositories.DialectSQLite)
	s.weightRepo = repositories.NewWeightHistoryRepository(s.db, s.logger, repositories.DialectSQLite)
	s.apiKeyRepo = repositories.NewAPIKeyRepository(s.db, repositories.DialectSQLite, s.logger)
	s.preferenceRepo = repositories.NewUserPreferenceRepository(s.db, repositories.DialectSQLite, s.logger)
	s.sessionRepo = repositories.NewUserSessionRepository(s.db, repositories.DialectSQLite, s.logger)
	s.logger.Debug("Configured SQLite repositories")
}

// New creates and configures a new server instance
func New(cfg *config.Config, logger *slog.Logger, db *sql.DB, staticFiles embed.FS) *Server {
	server := &Server{
		config:      cfg,
		logger:      logger,
		db:          db,
		staticFiles: staticFiles,
	}

	server.setupRepositories()

	return server
}

// Start configures and starts the HTTP server
func (s *Server) Start() *http.Server {
	e := echo.New()
	//e.HideBanner = true

	// Register custom validator
	e.Validator = middleware.NewValidator()

	// Client IP for rate limiting: trust X-Forwarded-For only from the reverse proxy
	e.IPExtractor = newIPExtractor(s.config.TrustedProxies)

	//e.Use(middleware.Logger(s.logger))
	e.Use(echomiddleware.Recover())
	e.Use(echomiddleware.BodyLimit(maxRequestBodySize))
	e.Use(echomiddleware.CORSWithConfig(echomiddleware.CORSConfig{
		AllowOrigins: []string{s.config.AppURL},
		AllowMethods: []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions},
		AllowHeaders: []string{echo.HeaderOrigin, echo.HeaderContentType, echo.HeaderAuthorization, "X-API-Key"},
	}))
	e.Use(echomiddleware.SecureWithConfig(echomiddleware.SecureConfig{
		XSSProtection:         "1; mode=block",
		ContentTypeNosniff:    "nosniff",
		XFrameOptions:         "DENY",
		HSTSMaxAge:            31536000,
		ContentSecurityPolicy: contentSecurityPolicy,
	}))

	jwtService := auth.NewJWTService(s.config.JWTSecret)
	authMiddleware := middleware.NewAuthMiddleware(jwtService, s.logger)

	// Initialize email service for activation emails
	emailService := emailservice.New(s.config, s.logger)

	// Initialize auth service with all dependencies
	authService := authservice.New(s.userRepo, s.tokenRepo, s.sessionRepo, jwtService, emailService, s.logger)
	calorieService := calorieservice.New(s.calorieRepo, s.ingredientRepo, s.logger)
	ingredientService := ingredientservice.New(s.ingredientRepo, s.logger)
	profileService := profileservice.New(s.db, s.userRepo, s.weightRepo, s.logger)
	weightService := weightservice.New(s.weightRepo, s.logger)
	metricsService := metricsservice.New(s.userRepo, s.weightRepo, s.logger)
	reportsService := reportsservice.New(calorieService, weightService, s.logger)
	aiSvc := aiservice.New(s.config, s.logger)
	exportSvc := exportservice.New(calorieService, weightService, emailService, s.logger)
	apiKeySvc := apikeyservice.New(s.apiKeyRepo, s.logger)
	skillSvc := skillservice.New(s.config, apiKeySvc, s.logger)
	preferencesSvc := preferencesservice.New(s.preferenceRepo, s.logger)
	totalsService := totalsservice.New(calorieService, s.logger)

	// The refresh cookie is Secure everywhere except development (fail closed: an unset ENVIRONMENT is production)
	authHandler := authhandler.NewHandler(authService, !s.config.IsDevelopment(), authhandler.RefreshLimits{
		Rejected: newRejectionCounter(s.logger, "auth-refresh-rejected",
			authRefreshRejectedRateBurst, authRefreshRejectedRateInterval),
		SessionAllowed: newSessionRateLimiter(s.logger, "auth-refresh-session",
			authRefreshSessionRateBurst, authRefreshSessionRateInterval),
	}, s.logger)
	calorieHandler := calories.New(calorieService, s.logger)
	ingredientHandler := ingredients.NewHandler(ingredientService, s.logger)
	profileHandler := profile.NewProfileHandler(profileService, s.logger)
	weightHandler := weighthandler.NewHandler(weightService, s.logger)
	metricsHandler := metricshandler.NewMetricsHandler(metricsService, s.logger)
	reportsHandler := reportshandler.New(reportsService, s.logger)
	aiHandler := aihandler.New(aiSvc, calorieService, weightService, s.userRepo, s.logger)
	exportHandler := exporthandler.New(exportSvc, s.userRepo, s.logger)
	apiKeyHandler := apikeyhandler.New(apiKeySvc, s.logger)
	skillHandler := skillhandler.New(skillSvc, s.logger)
	preferencesHandler := preferenceshandler.New(preferencesSvc, s.logger)
	apiKeyMiddleware := middleware.NewAPIKeyMiddleware(apiKeySvc, s.logger)
	apiDataHandler := apidatahandler.New(calorieService, weightService, ingredientService, s.logger)

	apiGroup := e.Group("/api")

	// Public routes (no auth required)
	languagesHandler := languageshandler.NewHandler(s.logger)
	languagesGroup := apiGroup.Group("/languages")
	languagesHandler.RegisterRoutes(languagesGroup)

	// Auth routes with rate limiting: 5 requests per second for the whole group,
	// plus a strict limit for register (sends an email).
	// Login has no strict per-IP limit: the load balancer in front of the cluster hides
	// client addresses, so such a limit would be shared by all users.
	// NOTE: In-memory rate limiter is per-instance. If scaling to multiple replicas,
	// switch to a distributed store (e.g., Redis) for effective rate limiting.
	authRateLimiter := echomiddleware.RateLimiter(echomiddleware.NewRateLimiterMemoryStore(5))
	registerRateLimiter := newRateLimiter(s.logger, "register", registerRateBurst, registerRateInterval)
	authGroup := apiGroup.Group("/auth", authRateLimiter)
	authHandler.RegisterRoutes(authGroup, authMiddleware, registerRateLimiter)
	// Refresh and logout are outside that shared bucket (every open tab refreshes): rejected requests are counted
	// per IP, valid refreshes per session (authhandler.RefreshLimits)
	authHandler.RegisterSessionRoutes(apiGroup.Group("/auth"))

	caloriesGroup := apiGroup.Group("/calories", authMiddleware.RequireAuth)
	calorieHandler.RegisterRoutes(caloriesGroup)

	ingredientsGroup := apiGroup.Group("/ingredients", authMiddleware.RequireAuth)
	ingredientHandler.RegisterRoutes(ingredientsGroup)

	// Profile routes require authentication
	profileGroup := apiGroup.Group("", authMiddleware.RequireAuth)
	profileHandler.RegisterRoutes(profileGroup)

	// Weight history routes require authentication
	weightGroup := apiGroup.Group("/weight", authMiddleware.RequireAuth)
	weightHandler.RegisterRoutes(weightGroup)

	// Health metrics routes require authentication
	metricsGroup := apiGroup.Group("", authMiddleware.RequireAuth)
	metricsHandler.RegisterRoutes(metricsGroup)

	// Reports routes require authentication
	reportsGroup := apiGroup.Group("/reports", authMiddleware.RequireAuth)
	reportsHandler.RegisterRoutes(reportsGroup)

	// UI preferences (JWT auth): small JSON values, so a body limit far below the global one
	preferencesGroup := apiGroup.Group("/preferences", authMiddleware.RequireAuth,
		echomiddleware.BodyLimit(maxPreferencesBodySize))
	preferencesHandler.RegisterRoutes(preferencesGroup)

	// AI routes require authentication and strict rate limiting
	// Rate: 2 requests per minute (1 request every 30 seconds) to control AI costs
	aiRateLimiter := echomiddleware.RateLimiter(echomiddleware.NewRateLimiterMemoryStore(2.0 / 60.0))
	aiGroup := apiGroup.Group("/ai", authMiddleware.RequireAuth, aiRateLimiter)
	aiHandler.RegisterRoutes(aiGroup)

	// Export routes require authentication
	exportGroup := apiGroup.Group("/export", authMiddleware.RequireAuth)
	exportHandler.RegisterRoutes(exportGroup)

	// API key management routes (JWT auth - user manages their keys)
	apiKeysGroup := apiGroup.Group("/api-keys", authMiddleware.RequireAuth)
	apiKeyHandler.RegisterRoutes(apiKeysGroup)

	// Agent skill downloads (JWT auth): each one creates an API key, so they are rate limited per user
	skillRateLimiter := newUserRateLimiter(s.logger, "skill-download", skillDownloadRateBurst, skillDownloadRateInterval)
	skillsGroup := apiGroup.Group("/skills", authMiddleware.RequireAuth, skillRateLimiter)
	skillHandler.RegisterRoutes(skillsGroup)

	// External data API (API key auth, rate limited: 60 req/min with a burst for multi-step clients)
	// The limiter runs before the API key check so that requests with invalid keys are limited too
	v1RateLimiter := newRateLimiter(s.logger, "api-v1", apiV1RateBurst, apiV1RateInterval)
	v1Group := apiGroup.Group("/v1", v1RateLimiter, apiKeyMiddleware.RequireAPIKey)
	apiDataHandler.RegisterRoutes(v1Group)
	// The same handlers as the web routes above, for API keys. The profile itself is read-only there
	profileHandler.RegisterV1Routes(v1Group)
	weightHandler.RegisterRoutes(v1Group.Group("/weight"))
	metricsHandler.RegisterRoutes(v1Group)
	reportsHandler.RegisterRoutes(v1Group.Group("/reports"))

	// MCP endpoint (API key auth): the tools of /api/v1 and the agent skill for MCP clients.
	// The key is checked first and the request is counted afterwards: a valid key against the bucket of its user
	// (api-mcp), a failed check against the bucket of the client IP (api-mcp-auth). See the constants in security.go.
	mcpAuth := apiKeyMiddleware.RequireAPIKeyOrBearer(
		newRejectionCounter(s.logger, "api-mcp-auth", apiMCPAuthRateBurst, apiMCPAuthRateInterval))
	mcpRateLimiter := newUserRateLimiter(s.logger, "api-mcp", apiMCPRateBurst, apiMCPRateInterval)
	mcpServe := mcpserver.Unavailable
	mcpHandler, err := newMCPHandler(mcpserver.Services{
		Calories:    calorieService,
		Ingredients: ingredientService,
		Weights:     weightService,
		Profile:     profileService,
		Metrics:     metricsService,
		Reports:     reportsService,
		Totals:      totalsService,
	}, mcpserver.Options{
		Development:         s.config.IsDevelopment(),
		MaxRequestBodyBytes: maxRequestBodySize,
		PublicURL:           s.config.AppURL,
	}, s.logger)
	if err != nil {
		// The website and /api/v1 do not depend on the MCP server: they start without it, and the endpoint
		// answers 503 to an authenticated client
		s.logger.Error("MCP server cannot be built, /api/mcp is unavailable", "error", err)
	} else {
		mcpServe = mcpHandler.Serve
	}
	// Every method: the MCP transport answers the ones it does not serve itself (405)
	apiGroup.Any("/mcp", mcpServe, mcpAuth, mcpRateLimiter)
	// Nothing lives below the endpoint: an OAuth metadata probe such as /api/mcp/.well-known/... finds a plain 404
	apiGroup.Any("/mcp/*", mcpserver.NotFound)

	// How to connect an MCP client (JWT auth): read-only, shown in Settings → AI
	mcpSetupHandler := mcpserver.NewSetupHandler(s.config.AppURL, s.config.IsDevelopment())
	mcpSetupHandler.RegisterRoutes(apiGroup.Group("", authMiddleware.RequireAuth))

	staticHandler := static.New(s.staticFiles, s.logger)
	staticHandler.RegisterRoutes(e)

	s.logger.Info("Server configured", "port", s.config.Port)

	return &http.Server{
		Addr:              fmt.Sprintf(":%s", s.config.Port),
		Handler:           e,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
}
