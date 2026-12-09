package app

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"

	"obraflow-back/internal/auth"
	"obraflow-back/internal/branches"
	"obraflow-back/internal/budgets"
	"obraflow-back/internal/catalog"
	"obraflow-back/internal/config"
	"obraflow-back/internal/costing"
	"obraflow-back/internal/crm"
	"obraflow-back/internal/crypto"
	"obraflow-back/internal/dailylogs"
	"obraflow-back/internal/designs"
	"obraflow-back/internal/docs"
	"obraflow-back/internal/httpx"
	"obraflow-back/internal/invitations"
	"obraflow-back/internal/mail"
	"obraflow-back/internal/members"
	"obraflow-back/internal/middleware"
	"obraflow-back/internal/platform"
	"obraflow-back/internal/projects"
	"obraflow-back/internal/ratelimit"
	"obraflow-back/internal/roles"
	"obraflow-back/internal/tenants"
)

// Dependencies bundles runtime collaborators needed to construct the HTTP router.
type Dependencies struct {
	Config  config.Config
	Pool    *pgxpool.Pool
	Mailer  mail.Mailer
	Limiter *ratelimit.Limiter
	Logger  *slog.Logger
}

// NewRouter builds the full chi HTTP router mounted under /api/v1.
func NewRouter(deps Dependencies) http.Handler {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	limiter := deps.Limiter
	if limiter == nil {
		limiter = ratelimit.NewLimiter()
	}

	jwtManager := crypto.NewJWTManager(deps.Config.JWTSecret, deps.Config.JWTAccessTTL)
	sec := &middleware.Security{
		JWT:     jwtManager,
		Store:   &middleware.PGSecurityStore{DB: deps.Pool},
		NodeEnv: deps.Config.NodeEnv,
	}

	authRepo := auth.NewPGRepository(deps.Pool)
	authService := auth.NewService(authRepo, deps.Mailer, jwtManager, deps.Config.AppURL, deps.Config.JWTAccessTTL, logger)
	authHandler := auth.NewHandler(authService)

	tenantsHandler := tenants.NewHandler(tenants.NewService(tenants.NewPGRepository(deps.Pool)))
	rolesHandler := roles.NewHandler(roles.NewService(roles.NewPGRepository(deps.Pool)))
	membersHandler := members.NewHandler(members.NewService(members.NewPGRepository(deps.Pool)))
	invitationsHandler := invitations.NewHandler(
		invitations.NewService(invitations.NewPGRepository(deps.Pool), deps.Mailer, jwtManager, deps.Config.AppURL, deps.Config.JWTAccessTTL, logger),
	)
	platformHandler := platform.NewHandler(
		platform.NewService(platform.NewPGRepository(deps.Pool), deps.Mailer, deps.Config.AppURL, logger),
	)
	branchesHandler := branches.NewHandler(branches.NewService(branches.NewPGRepository(deps.Pool)))

	crmClientsHandler := crm.NewClientsHandler(crm.NewClientsService(crm.NewPGClientsRepository(deps.Pool)))
	crmDealsHandler := crm.NewDealsHandler(crm.NewDealsService(crm.NewPGDealsRepository(deps.Pool), deps.Config.DefaultCurrency))
	crmQuotesHandler := crm.NewQuotesHandler(crm.NewQuotesService(crm.NewPGQuotesRepository(deps.Pool), deps.Config.DefaultCurrency))
	crmActivitiesHandler := crm.NewActivitiesHandler(crm.NewActivitiesService(crm.NewPGActivitiesRepository(deps.Pool)))
	crmSurveysHandler := crm.NewSurveysHandler(crm.NewSurveysService(crm.NewPGSurveysRepository(deps.Pool)))
	designsHandler := designs.NewHandler(designs.NewService(designs.NewPGRepository(deps.Pool)))
	budgetsHandler := budgets.NewHandler(budgets.NewService(budgets.NewPGRepository(deps.Pool)))
	catalogHandler := catalog.NewHandler(catalog.NewService(catalog.NewPGRepository(deps.Pool)))
	projectsHandler := projects.NewHandler(projects.NewService(projects.NewPGRepository(deps.Pool)))
	costingHandler := costing.NewHandler(costing.NewService(costing.NewPGRepository(deps.Pool)))
	dailyLogsHandler := dailylogs.NewHandler(dailylogs.NewService(dailylogs.NewPGRepository(deps.Pool)))

	root := chi.NewRouter()
	root.Use(middleware.CORS)
	root.Use(chimiddleware.RequestID)
	root.Use(chimiddleware.RealIP)
	root.Use(chimiddleware.Recoverer)
	root.Use(chimiddleware.StripSlashes)

	root.NotFound(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteError(w, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Cannot "+r.Method+" "+r.URL.Path))
	})

	root.Route("/api/v1", func(r chi.Router) {
		r.Use(limiter.Middleware("global", 100, time.Minute, ratelimit.ClientIP))

		r.Get("/", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Hello World!"))
		})
		r.Get("/docs", docs.ServeUI)
		r.Get("/docs-json", docs.ServeSpec)

		authHandler.RegisterRoutes(r, sec, limiter)
		tenantsHandler.RegisterRoutes(r, sec)
		rolesHandler.RegisterRoutes(r, sec)
		membersHandler.RegisterRoutes(r, sec)
		invitationsHandler.RegisterRoutes(r, sec, limiter)
		platformHandler.RegisterRoutes(r, sec)
		branchesHandler.RegisterRoutes(r, sec)
		crmClientsHandler.RegisterRoutes(r, sec)
		crmDealsHandler.RegisterRoutes(r, sec)
		crmQuotesHandler.RegisterRoutes(r, sec)
		crmActivitiesHandler.RegisterRoutes(r, sec)
		crmSurveysHandler.RegisterRoutes(r, sec)
		designsHandler.RegisterRoutes(r, sec)
		budgetsHandler.RegisterRoutes(r, sec)
		catalogHandler.RegisterRoutes(r, sec)
		projectsHandler.RegisterRoutes(r, sec)
		costingHandler.RegisterRoutes(r, sec)
		dailyLogsHandler.RegisterRoutes(r, sec)
	})

	return root
}
