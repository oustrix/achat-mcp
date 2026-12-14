// Command achat-mcp is a read-only MCP server for the eXpress messenger.
//
// Usage:
//
//	achat-mcp login   register this device by scanning a QR code
//	achat-mcp probe   check the socket: authenticate and count chats
//
// Configuration comes from the environment (see internal/config).
// Everything except the MCP protocol itself goes to stderr.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"time"

	"github.com/mdp/qrterminal/v3"

	"github.com/oustrix/achat-mcp/internal/auth"
	"github.com/oustrix/achat-mcp/internal/config"
	"github.com/oustrix/achat-mcp/internal/ws"
)

const (
	loginTimeout = 5 * time.Minute
	probeTimeout = 30 * time.Second
)

const usage = "usage: achat-mcp login|probe"

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	if err := run(os.Args[1:], log); err != nil {
		log.Error(err.Error())
		os.Exit(1)
	}
}

func run(args []string, log *slog.Logger) error {
	if len(args) != 1 {
		return errors.New(usage)
	}

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	switch args[0] {
	case "login":
		return login(ctx, cfg, log)
	case "probe":
		return probe(ctx, cfg, log)
	default:
		return errors.New(usage)
	}
}

func login(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()

	qr := &auth.QRLogin{
		Config: cfg,
		Log:    log,
		ShowQR: func(payload string) error {
			fmt.Fprintln(os.Stderr, "Scan this QR code with the eXpress mobile app:")
			qrterminal.GenerateHalfBlock(payload, qrterminal.L, os.Stderr)

			return nil
		},
	}

	creds, err := qr.Run(ctx)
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

// probe authenticates on the socket and reports how many chats it sees.
// It prints no chat content.
func probe(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	creds, err := config.NewStore(cfg.StateDir).Load()
	if err != nil {
		return err
	}

	if creds.CTS == nil {
		return errors.New("no cts key in credentials: run achat-mcp login")
	}

	log.Info("token", "expires_at", creds.TokenExpiresAt.Local().Format(time.RFC3339))

	conn, err := ws.Dial(ctx, ws.Options{
		BaseURL: "wss://" + cfg.Host,
		Origin:  cfg.WebOrigin(),
		Token:   creds.AccessToken,
		KeyID:   creds.CTS.KeyID,
	})
	if err != nil {
		return err
	}
	defer conn.Close() //nolint:errcheck // Close always returns nil

	log.Info("socket authenticated")

	resp, err := conn.Request(ctx, "system", "chat_list", map[string]any{"since": nil, "request_version": 6})
	if err != nil {
		return err
	}

	var list struct {
		ChatList []json.RawMessage `json:"chat_list"`
	}
	if err := json.Unmarshal(resp, &list); err != nil {
		return fmt.Errorf("decode chat_list: %w", err)
	}

	log.Info("chat_list ok", "chats", len(list.ChatList))

	return nil
}
