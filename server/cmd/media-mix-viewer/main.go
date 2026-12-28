// Command media-mix-viewer serves the library catalogue, page images and web UI.
// All settings come from environment variables; see the README.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/dblock"
	"github.com/tqer39/media-mix-viewer/server/internal/devices"
	"github.com/tqer39/media-mix-viewer/server/internal/httpapi"
	"github.com/tqer39/media-mix-viewer/server/internal/imaging"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/mover"
	"github.com/tqer39/media-mix-viewer/server/internal/moverclient"
	"github.com/tqer39/media-mix-viewer/server/internal/webui"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const (
	// How long requests and uploads may take to finish after a stop signal.
	stopLimit = 10 * time.Second
	// exitBusy is the exit code when another server has the database, so that a
	// supervisor can tell it from a fault. EX_TEMPFAIL of sysexits.h.
	exitBusy = 75
)

// lockWait lets a start that overlaps with an ordinary stop go through instead
// of failing. A server that is not stopping still has the lock after it.
var lockWait = stopLimit + 5*time.Second

// inUse keeps the lock of a server that has started. Scans and edits may outlast
// run, so only the end of the process releases it.
var inUse *dblock.Lock

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "adopt-book":
			if err := adopt(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(exitCode(err))
			}
			return
		case "devices-reset":
			if err := resetDevices(os.Args[2:], os.Stdout); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(exitCode(err))
			}
			return
		case "mover":
			if err := runMover(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(exitCode(err))
			}
			return
		case "mover-health":
			if err := moverHealth(); err != nil {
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
		os.Exit(exitCode(err))
	}
}

func exitCode(err error) int {
	if errors.Is(err, dblock.ErrBusy) || errors.Is(err, mover.ErrBusy) {
		return exitBusy
	}
	if errors.Is(err, mover.ErrLeft) {
		return exitLeft
	}
	return 1
}

// lockDatabase comes before anything that reads or changes the database or the
// books. A place without locks is no reason to refuse a server that ran before.
func lockDatabase(path string, log *slog.Logger) (*dblock.Lock, error) {
	lock, err := dblock.Acquire(path, lockWait, func() {
		log.Warn("another server is using this database, waiting for it to stop", "limit", lockWait)
	})
	if errors.Is(err, dblock.ErrUnsupported) {
		log.Warn("cannot lock the database: make sure that only one server uses it", "err", err)
		return nil, nil
	}
	return lock, err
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
	lock, err := lockDatabase(settings.DBPath, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err != nil {
		return err
	}
	defer lock.Release()
	db, err := library.Open(settings.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	store := library.Store{DB: db, Root: settings.LibraryDir, Extra: settings.Mounts}
	return store.AdoptBook(context.Background(), args[0], args[1], args[2])
}

// resetDevices makes the list of devices, or replaces it by an empty one.
func resetDevices(args []string, out io.Writer) error {
	yes := len(args) == 1 && args[0] == "--yes"
	if len(args) > 0 && !yes {
		return errors.New("usage: devices-reset [--yes]")
	}
	settings, err := config.FromEnv()
	if err != nil {
		return err
	}
	if settings.DevicesDir == "" {
		return errors.New("MMV_DEVICES_DIR is not set")
	}
	err = devices.Reset(settings.DevicesDir, func(count int) error {
		if yes {
			return nil
		}
		what := fmt.Sprintf("端末の一覧には %d 台あります", count)
		if count < 0 {
			what = "端末の一覧は読めません"
		}
		return fmt.Errorf("%s。空にすると、全部つなぎ直しになります。空にするなら --yes を付けてください", what)
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "端末の一覧を空で作りました")
	return err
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

	lock, err := lockDatabase(settings.DBPath, log)
	if err != nil {
		return err
	}
	defer func() {
		if inUse == nil { // nothing was started
			lock.Release()
		}
	}()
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
		Store: &library.Store{DB: db, Root: settings.LibraryDir, Extra: settings.Mounts, Layouts: settings.FolderLayouts, PageTrash: settings.PageTrash,
			DBPath: settings.DBPath, OwnerLog: log},
		Renderer: imaging.NewRenderer(settings.CacheDir, settings.ImageFormat, settings.ImageQuality),
		UI:       ui,
		Log:      log,
		Now:      time.Now,
	}
	if settings.DevicesDir != "" {
		srv.Devices = devices.Open(settings.DevicesDir, lockWait, time.Now, log)
		defer srv.Devices.Close()
	}
	if err := srv.Store.ConfigureMounts(); err != nil {
		return fmt.Errorf("configure mounts: %w", err)
	}
	if err := srv.Store.CheckOwner(context.Background()); err != nil {
		return fmt.Errorf("check library tags: %w", err)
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
	// An earlier version may have shown hidden books in their series again.
	srv.SettleHidden(context.Background())
	// A start without the port fails here, before it takes what a running server
	// needs to undo: earlier versions do not lock. Requests wait until Serve.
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
	inUse = lock
	if settings.MoverSocket != "" {
		srv.Store.Mover = moverclient.New(ctx, settings.MoverSocket)
	}
	if settings.ScanOnStartup {
		go func() {
			// First, so that a move that a crash cut short is not left to the scan.
			if any, err := srv.Store.AnyTrash(ctx); err != nil || any {
				srv.SettleTrash(ctx, true)
			}
			srv.Scan(ctx) // refreshes metadata when it finishes
		}()
	} else {
		// Database only: names, folder levels and stored ComicInfo.xml extracts.
		go srv.RefreshMetadata(ctx)
	}

	if srv.Store.Mover != nil {
		go srv.GreetMover(ctx)
		go srv.KeepTrash(ctx)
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
	shutdown, cancel := context.WithTimeout(context.Background(), stopLimit)
	defer cancel()
	httpErr := hs.Shutdown(shutdown)
	return errors.Join(httpErr, srv.CloseTrash(shutdown), srv.CloseUploads(shutdown))
}
