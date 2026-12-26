package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/tqer39/media-mix-viewer/server/internal/mover"
)

// exitLeft is the exit code of return-all when books stayed in the trash.
const exitLeft = 2

// runMover is a process of its own that moves books to the trash and back. The
// server never does so itself.
func runMover(args []string) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	command := ""
	if len(args) == 1 {
		command = args[0]
	}
	if len(args) > 1 || (command != "" && command != "init" && command != "return-all") {
		return errors.New("usage: mover [init | return-all]")
	}
	cfg, err := mover.Load(os.LookupEnv, command != "init")
	if err != nil {
		return err
	}
	switch command {
	case "init":
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return err
		}
		return mover.Init(cfg, hex.EncodeToString(raw), os.Stdout)
	case "return-all":
		return mover.ReturnAll(cfg, log, os.Stdout)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return mover.Run(ctx, cfg, log)
}

func moverHealth() error {
	socket := os.Getenv("MMV_MOVER_SOCKET")
	if socket == "" {
		socket = mover.DefaultSocket
	}
	if err := mover.Healthy(socket); err != nil {
		return fmt.Errorf("mover: %w", err)
	}
	return nil
}
