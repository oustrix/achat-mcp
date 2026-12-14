// Command achat-mcp is a read-only MCP server for the eXpress messenger.
//
// Usage:
//
//	achat-mcp login   register this device by scanning a QR code
//
// Configuration comes from the environment (see internal/config).
// Everything except the MCP protocol itself goes to stderr.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"time"

	"github.com/mdp/qrterminal/v3"

	"github.com/oustrix/achat-mcp/internal/auth"
	"github.com/oustrix/achat-mcp/internal/config"
)

const loginTimeout = 5 * time.Minute

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	if err := run(os.Args[1:], log); err != nil {
		log.Error(err.Error())
		os.Exit(1)
	}
}

func run(args []string, log *slog.Logger) error {
	if len(args) != 1 || args[0] != "login" {
		return errors.New("usage: achat-mcp login")
	}

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()

	login := &auth.QRLogin{
		Config: cfg,
		Log:    log,
		ShowQR: func(payload string) error {
			fmt.Fprintln(os.Stderr, "Scan this QR code with the eXpress mobile app:")
			qrterminal.GenerateHalfBlock(payload, qrterminal.L, os.Stderr)

			return nil
		},
	}

	creds, err := login.Run(ctx)
	if err != nil {
		return err
	}

	store := config.NewStore(cfg.StateDir)
	if err := store.Save(creds); err != nil {
		return err
	}

	log.Info("credentials saved", "dir", cfg.StateDir)

	return nil
}
