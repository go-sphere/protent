// Command shop is an online shop: an HTTP API, jobs in the background, and a demo that
// needs no database. The code worth reading is in internal/service.
//
//	shop [flags] [demo|migrate|serve]
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"

	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/server"
	"github.com/go-sphere/protent/examples/shop/internal/service"
	"github.com/go-sphere/protent/examples/shop/internal/sqltrace"
	"github.com/go-sphere/protent/examples/shop/internal/worker"
)

type config struct {
	driver, dsn, addr string
	debug, dryRun     bool
}

func main() {
	var cfg config
	flag.StringVar(&cfg.driver, "driver", "sqlite", "sqlite, mysql or pgx, which is PostgreSQL")
	flag.StringVar(&cfg.dsn, "dsn", "", "the database; the default is a temporary SQLite file")
	flag.StringVar(&cfg.addr, "addr", "127.0.0.1:8080", "where serve listens")
	flag.BoolVar(&cfg.debug, "debug", false, "print every statement")
	flag.BoolVar(&cfg.dryRun, "dry-run", false, "migrate only prints the statements")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "shop:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config, command string) error {
	temporary := cfg.dsn == ""
	if temporary {
		if cfg.driver != "sqlite" {
			return fmt.Errorf("-dsn is required for %s", cfg.driver)
		}
		dir, err := os.MkdirTemp("", "protent-shop")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		cfg.dsn = "file:" + filepath.Join(dir, "shop.db") + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	client, err := service.Connect(cfg.driver, cfg.dsn, sqltrace.Interceptor(log, 200*time.Millisecond))
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()
	if cfg.debug {
		client = client.Debug()
	}
	switch command {
	case "", "demo":
		return demo(ctx, client)
	case "migrate":
		if cfg.dryRun {
			return client.WriteMigration(ctx, os.Stdout)
		}
		return client.Migrate(ctx)
	case "serve":
		if temporary {
			if err := client.Migrate(ctx); err != nil {
				return err
			}
		}
		return serve(ctx, log, client, cfg.addr)
	}
	return fmt.Errorf("unknown command %q", command)
}

// serve runs the API and the jobs until ctx ends. It does not change the schema: with
// several processes, that is a step of the deployment.
func serve(ctx context.Context, log *slog.Logger, client *db.Client, addr string) error {
	var pending strings.Builder
	if err := client.WriteMigration(ctx, &pending); err != nil {
		return err
	}
	if pending.Len() > 0 {
		return errors.New("the database is not up to date: run the command migrate first")
	}
	shop := service.New(client)
	srv := &http.Server{
		Addr:              addr,
		Handler:           server.New(shop, log, os.Getenv("SHOP_PAYMENT_SECRET")),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	wg.Go(func() { worker.Run(ctx, log, worker.Jobs(shop)) })
	wg.Go(func() {
		<-ctx.Done()
		grace, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(grace); err != nil {
			log.Error("shutdown", "error", err)
		}
	})
	log.Info("listening", "addr", addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
