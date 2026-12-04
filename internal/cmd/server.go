package cmd

import (
	"context"
	"errors"
	"os/signal"
	"strings"
	"syscall"

	"github.com/go-shiori/shiori/internal/config"
	"github.com/go-shiori/shiori/internal/database"
	"github.com/go-shiori/shiori/internal/dependencies"
	"github.com/go-shiori/shiori/internal/http"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func newServerCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Starts the Shiori webserver",
		Long:  "Serves the Shiori web interface and API.",
		Run:   newServerCommandHandler(),
	}

	cmd.Flags().IntP("port", "p", 8080, "Port used by the server")
	cmd.Flags().StringP("address", "a", "", "Address the server listens to")
	cmd.Flags().StringP("webroot", "r", "/", "Root path that used by server")
	cmd.Flags().Bool("access-log", false, "Print out a non-standard access log")
	cmd.Flags().Bool("serve-web-ui", true, "Serve static files from the webroot path")
	cmd.Flags().Bool("experimental-serve-web-ui-v2", false, "Serve static files from the webapp path")
	cmd.Flags().String("secret-key", "", "Secret key used for encrypting session data")

	return cmd
}

func setIfFlagChanged(flagName string, flags *pflag.FlagSet, cfg *config.Config, fn func(cfg *config.Config)) {
	if flags.Changed(flagName) {
		fn(cfg)
	}
}

func newServerCommandHandler() func(cmd *cobra.Command, args []string) {
	return func(cmd *cobra.Command, args []string) {
		ctx := context.Background()

		// Get flags values
		port, _ := cmd.Flags().GetInt("port")
		address, _ := cmd.Flags().GetString("address")
		rootPath, _ := cmd.Flags().GetString("webroot")
		accessLog, _ := cmd.Flags().GetBool("access-log")
		serveWebUI, _ := cmd.Flags().GetBool("serve-web-ui")
		serveWebUIV2, _ := cmd.Flags().GetBool("experimental-serve-web-ui-v2")
		secretKey, _ := cmd.Flags().GetBytesHex("secret-key")

		cfg, logger := initShioriConfig(cmd)

		// Validate root path
		if rootPath == "" {
			rootPath = "/"
		}

		if !strings.HasPrefix(rootPath, "/") {
			rootPath = "/" + rootPath
		}

		if !strings.HasSuffix(rootPath, "/") {
			rootPath += "/"
		}

		// Override configuration from flags if needed
		setIfFlagChanged("port", cmd.Flags(), cfg, func(cfg *config.Config) {
			cfg.Http.Port = port
		})
		setIfFlagChanged("address", cmd.Flags(), cfg, func(cfg *config.Config) {
			cfg.Http.Address = address + ":"
		})
		setIfFlagChanged("webroot", cmd.Flags(), cfg, func(cfg *config.Config) {
			cfg.Http.RootPath = rootPath
		})
		setIfFlagChanged("access-log", cmd.Flags(), cfg, func(cfg *config.Config) {
			cfg.Http.AccessLog = accessLog
		})
		setIfFlagChanged("serve-web-ui", cmd.Flags(), cfg, func(cfg *config.Config) {
			cfg.Http.ServeWebUI = serveWebUI
		})
		setIfFlagChanged("secret-key", cmd.Flags(), cfg, func(cfg *config.Config) {
			cfg.Http.SecretKey = secretKey
		})
		setIfFlagChanged("experimental-serve-web-ui-v2", cmd.Flags(), cfg, func(cfg *config.Config) {
			cfg.Http.ServeWebUIV2 = serveWebUIV2
		})

		logger.Infof("Starting Shiori v%s", model.BuildVersion)

		if cfg.Database.WaitEnabled {
			runServerWithWaitForDatabase(ctx, cmd, cfg, logger)
			return
		}

		// Default mode: fail fast if the database is not reachable
		db, err := openDatabase(logger, ctx, cfg)
		if err != nil {
			logger.WithError(err).Fatal("error opening database")
		}

		if err := db.Migrate(ctx); err != nil {
			logger.WithError(err).Fatalf("Error running migration")
		}

		deps := initShioriDependencies(cmd, cfg, logger, db)

		server, err := http.NewHttpServer(logger).Setup(cfg, deps)
		if err != nil {
			logger.WithError(err).Fatal("error setting up server")
		}

		if err := server.Start(ctx); err != nil {
			logger.WithError(err).Fatal("error starting server")
		}
		logger.Debug("started http server")

		server.WaitStop(ctx)
	}
}

// runServerWithWaitForDatabase starts the HTTP server right away and connects to
// the database in the background, retrying with a configurable backoff. Until the
// database is initialized the readiness probe reports not ready and non-probe
// requests are rejected with 503; the liveness probe keeps reporting success so
// orchestrators don't restart the container while it waits.
func runServerWithWaitForDatabase(ctx context.Context, cmd *cobra.Command, cfg *config.Config, logger *logrus.Logger) {
	// Allow shutdown signals to interrupt the database wait
	waitCtx, stopWait := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stopWait()

	deps := dependencies.NewDependencies(logger, nil, cfg)
	deps.SetReady(false)

	server, err := http.NewHttpServer(logger).Setup(cfg, deps)
	if err != nil {
		logger.WithError(err).Fatal("error setting up server")
	}

	if err := server.Start(ctx); err != nil {
		logger.WithError(err).Fatal("error starting server")
	}
	logger.Debug("started http server")

	waitCfg := database.WaitForDatabaseConfig{
		Timeout:         cfg.Database.WaitTimeout,
		InitialInterval: cfg.Database.WaitInitialInterval,
		MaxInterval:     cfg.Database.WaitMaxInterval,
	}

	go func() {
		db, err := database.WaitForDatabase(waitCtx, logger, waitCfg, func(ctx context.Context) (model.DB, error) {
			return openDatabase(logger, ctx, cfg)
		}, database.PingCheck)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				logger.Info("database wait interrupted by shutdown signal")
				return
			}
			logger.WithError(err).Fatal("database did not become ready")
		}

		// Initialize exactly once, after the database became available
		if err := db.Migrate(waitCtx); err != nil {
			if errors.Is(err, context.Canceled) {
				logger.Info("database migration interrupted by shutdown signal")
				return
			}
			logger.WithError(err).Fatal("Error running migration")
		}

		deps.SetDatabase(db)
		wireShioriDomains(deps, cfg)
		ensureShioriOwnerAccount(cmd, deps, cfg, logger)
		deps.SetReady(true)
		logger.Info("database initialized, server is ready to serve traffic")
	}()

	server.WaitStop(ctx)
}
