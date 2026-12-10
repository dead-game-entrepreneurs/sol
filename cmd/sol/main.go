// Command sol runs the Sol revival of the SOE realm lobby server for the
// Champions games: the enabled title runtimes, their relays and the health
// listener. Configuration comes from SOL_* environment variables.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dead-game-entrepreneurs/sol/internal/app"
	"github.com/dead-game-entrepreneurs/sol/internal/games/arms"
	"github.com/dead-game-entrepreneurs/sol/internal/games/norrath"
	"github.com/dead-game-entrepreneurs/sol/internal/server"
	"github.com/dead-game-entrepreneurs/sol/internal/storage"
	"github.com/dead-game-entrepreneurs/sol/internal/title"
)

// definitions lists every title the binary ships, in catalog order.
func definitions() []title.Definition {
	return []title.Definition{norrath.Definition(), arms.Definition()}
}

// databaseStartupTimeout bounds connecting and migrating.
const databaseStartupTimeout = time.Minute

func main() {
	healthcheck := flag.Bool("healthcheck", false, "check the local health listener and exit")
	flag.Parse()
	if *healthcheck {
		bind, port, err := app.HTTPEndpoint(os.LookupEnv)
		if err == nil {
			if bind.IsUnspecified() {
				bind = netip.AddrFrom4([4]byte{127, 0, 0, 1})
			}
			err = server.Healthcheck(netip.AddrPortFrom(bind, uint16(port)).String(), 3*time.Second)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	titles, infos := server.Titles(definitions()...)
	cfg, err := app.LoadConfig(os.LookupEnv, infos)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sol: configuration:", err)
		os.Exit(2)
	}
	log := app.NewLogger(os.Stdout, cfg.LogLevel)
	slugs := make([]string, 0, len(cfg.Games))
	for _, b := range cfg.Games {
		slugs = append(slugs, b.Info.Slug)
	}
	log.Info("starting", "titles", slugs, "log_level", cfg.LogLevel.String())
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startup, cancelStartup := context.WithTimeout(ctx, databaseStartupTimeout)
	defer cancelStartup()
	store, err := storage.OpenPostgres(startup, cfg.DatabaseURL)
	switch {
	case errors.Is(err, storage.ErrDatabaseURL):
		log.Error("database configuration invalid", "reason", "SOL_DATABASE_URL does not parse")
		os.Exit(2)
	case err != nil && startup.Err() == context.DeadlineExceeded:
		log.Error("database unavailable", "reason", "not ready within "+databaseStartupTimeout.String())
		os.Exit(1)
	case err != nil:
		log.Error("database unavailable", "err", err)
		os.Exit(1)
	}
	defer store.Close()
	cancelStartup()
	err = server.Run(ctx, server.Options{Config: cfg, Titles: titles, Store: store, Log: log})
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Error("server failed", "err", err)
		os.Exit(1)
	}
	log.Info("stopped")
}
