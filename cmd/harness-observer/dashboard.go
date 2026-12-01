package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/billyham07/harness-observer/internal/gpui"
	"github.com/billyham07/harness-observer/internal/logx"
	"github.com/billyham07/harness-observer/internal/source"
	"github.com/billyham07/harness-observer/internal/store"
	"github.com/billyham07/harness-observer/internal/updater"
	"github.com/billyham07/harness-observer/internal/web"
)

type dashboardKind int

const (
	dashboardKindWeb dashboardKind = iota
	dashboardKindGPUI
)

func (k dashboardKind) name() string {
	if k == dashboardKindGPUI {
		return "gpui"
	}
	return "web"
}

// runDashboard is the shared body of `web` and `gpui`. The Vue app, the
// loopback API and background ingest are the same; only the host window
// differs. DuckDB still has one writer, so the two commands cannot share a
// store the same way `web` cannot share one with `ingest`.
func runDashboard(ctx context.Context, args []string, kind dashboardKind) error {
	fs := flag.NewFlagSet(kind.name(), flag.ExitOnError)
	dbPath := fs.String("db", "", "database path (default: per-user data dir, or $HARNESS_OBSERVER_DB)")
	addr := fs.String("addr", web.DefaultAddr, "listen address (loopback by default: this is local-only data)")
	spec := sourcesFlag(fs)
	interval := fs.Duration("ingest-interval", web.DefaultIngestInterval, "background incremental ingest interval (0 disables it; manual refresh still works)")
	var noOpen *bool
	if kind == dashboardKindWeb {
		noOpen = fs.Bool("no-open", false, "do not open a browser window")
	}
	noUpdateCheck := fs.Bool("no-update-check", false, "disable automatic startup GitHub release check")
	buildPricing := pricingFlags(fs)
	debugHelp := "verbose program diagnostics on stderr (also: " + logx.EnvVar + "=debug)"
	if kind == dashboardKindGPUI {
		debugHelp += "; enables native DevTools"
	}
	debug := fs.Bool("debug", false, debugHelp)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *debug {
		logx.SetLevel(logx.LevelDebug)
	}
	if _, err := buildSources(*spec); err != nil {
		return err
	}
	resolver, err := buildPricing()
	if err != nil {
		return err
	}
	db, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	dbClosed := false
	closeDB := func() {
		if !dbClosed {
			dbClosed = true
			_ = db.Close()
		}
	}
	defer closeDB()

	var restartRequested atomic.Bool
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	updOpts := updater.Options{
		OnRestart: func() {
			restartRequested.Store(true)
			cancelRun()
		},
	}
	if *noUpdateCheck {
		updOpts.CheckTTL = -1
	}
	upd := updater.NewManager(updOpts)

	server := &web.Server{
		DB:             db,
		Sources:        func() ([]source.FileSource, error) { return buildSources(*spec) },
		IngestInterval: *interval,
		Pricing:        resolver,
		Updater:        upd,
	}

	if kind == dashboardKindWeb {
		serveErr := server.ListenAndServe(runCtx, *addr, noOpen == nil || !*noOpen)
		closeDB()
		if restartRequested.Load() {
			return relaunchAfterUpdate(ensureNoOpenArg(os.Args[1:]))
		}
		return serveErr
	}

	gpui.HideOwnedConsole()
	inst, err := server.Start(runCtx, *addr)
	if err != nil {
		return err
	}
	defer inst.Close()

	fmt.Println("harness-observer gpui:", inst.URL)
	fmt.Println("database:", inst.DBPath)

	errc := make(chan error, 1)
	go func() { errc <- inst.Serve() }()
	if err := web.WaitReady(runCtx, inst.URL); err != nil {
		return err
	}
	openErr := gpui.Open(runCtx, gpui.Options{URL: inst.URL, Debug: *debug})
	_ = inst.Close()
	serveErr := <-errc
	closeDB()

	if restartRequested.Load() {
		return relaunchAfterUpdate(os.Args[1:])
	}
	if openErr != nil {
		return openErr
	}
	return serveErr
}

func relaunchAfterUpdate(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable for restart: %w", err)
	}
	if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil {
		exe = resolved
	}
	return updater.RelaunchSelf(exe, args)
}

func ensureNoOpenArg(args []string) []string {
	out := make([]string, 0, len(args)+1)
	hasNoOpen := false
	for _, a := range args {
		out = append(out, a)
		if a == "--no-open" || a == "-no-open" || strings.HasPrefix(a, "--no-open=") || strings.HasPrefix(a, "-no-open=") {
			hasNoOpen = true
		}
	}
	if !hasNoOpen {
		out = append(out, "--no-open")
	}
	return out
}
