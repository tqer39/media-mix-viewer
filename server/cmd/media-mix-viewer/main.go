// Command media-mix-viewer serves the library catalogue, page images and web UI.
// All settings come from environment variables; see the README.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/httpapi"
	"github.com/tqer39/media-mix-viewer/server/internal/imaging"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/webui"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "adopt-book":
			if err := adopt(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "version":
			fmt.Println(version)
			return
		case "healthcheck":
			os.Exit(healthcheck())
		}
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

// healthcheck probes /healthz on the local listener; used by the container
// HEALTHCHECK because the runtime image has no shell or curl.
func healthcheck() int {
	addr := os.Getenv("MMV_LISTEN")
	if addr == "" {
		addr = ":8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return 1
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func adopt(args []string) error {
	if len(args) != 3 {
		return errors.New("usage: adopt-book BOOK_ID TARGET_MOUNT NEW_BACKUP_PATH")
	}
	settings, err := config.FromEnv()
	if err != nil {
		return err
	}
	if _, err = os.Stat(settings.DBPath); err != nil {
		return err
	}
	db, err := library.Open(settings.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	store := library.Store{DB: db, Root: settings.LibraryDir, Extra: settings.Mounts}
	return store.AdoptBook(context.Background(), args[0], args[1], args[2])
}

func run(log *slog.Logger) error {
	settings, err := config.FromEnv()
	if err != nil {
		return err
	}
	if len(settings.Mounts) == 0 {
		if st, err := os.Stat(settings.LibraryDir); err != nil || !st.IsDir() {
			return fmt.Errorf("MMV_LIBRARY_DIR is not a readable directory")
		}

	}
	if !settings.AuthEnabled() {
		log.Warn("MMV_API_TOKEN is not set: the API is open to anyone who can reach this port")
	}

	db, err := library.Open(settings.DBPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()

	ui := webui.FS()
	if settings.StaticDir != "" {
		ui = os.DirFS(settings.StaticDir)
	}
	srv := &httpapi.Server{
		Settings: settings,
		Store:    &library.Store{DB: db, Root: settings.LibraryDir, Extra: settings.Mounts, Layouts: settings.FolderLayouts, PageTrash: settings.PageTrash},
		Renderer: imaging.NewRenderer(settings.CacheDir, settings.ImageFormat, settings.ImageQuality),
		UI:       ui,
		Log:      log,
		Now:      time.Now,
	}

	if err := srv.Store.ConfigureMounts(); err != nil {
		return fmt.Errorf("configure mounts: %w", err)
	}
	var blocked library.BlockedEdits
	if err := srv.Store.RecoverPageSwaps(context.Background()); errors.As(err, &blocked) {
		for id, reason := range blocked {
			log.Warn("page edit unfinished", "book", id, "reason", reason.Text)
		}
	} else if err != nil {
		return fmt.Errorf("recover page edit: %w", err)
	}
	if err := srv.Store.PrepareMetadata(context.Background()); err != nil {
		return fmt.Errorf("prepare metadata: %w", err)
	}
	// A second start fails here, before it takes from a running server what that
	// one needs to undo. Requests wait until Serve.
	ln, err := net.Listen("tcp", settings.Listen)
	if err != nil {
		return err
	}
	if err := srv.Store.ForgetBulkEdits(context.Background()); err != nil {
		// Left-over rows do no harm, and the next bulk edit drops them too.
		log.Warn("old bulk edit records not cleared", "err", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if settings.ScanOnStartup {
		go srv.Scan(ctx) // refreshes metadata when it finishes
	} else {
		// Database only: names, folder levels and stored ComicInfo.xml extracts.
		go srv.RefreshMetadata(ctx)
	}

	hs := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", settings.Listen, "version", version, "format", settings.ImageFormat)
		errCh <- hs.Serve(ln)
	}()
	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	httpErr := hs.Shutdown(shutdown)
	return errors.Join(httpErr, srv.CloseUploads(shutdown))
}
