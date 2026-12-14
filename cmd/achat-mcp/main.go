// Command achat-mcp is a read-only MCP server for the eXpress messenger.
//
// Usage:
//
//	achat-mcp serve   run the MCP server on stdio (what MCP clients start)
//	achat-mcp login   register this device by scanning a QR code
//	achat-mcp probe   check the read path against the server (logs counts only)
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
	"strings"
	"syscall"
	"time"

	"github.com/mdp/qrterminal/v3"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/oustrix/achat-mcp/internal/auth"
	"github.com/oustrix/achat-mcp/internal/config"
	"github.com/oustrix/achat-mcp/internal/express"
	mcpserver "github.com/oustrix/achat-mcp/internal/mcp"
	"github.com/oustrix/achat-mcp/internal/netx"
)

const (
	loginTimeout = 5 * time.Minute
	probeTimeout = 30 * time.Second
)

const usage = "usage: achat-mcp serve|login|probe"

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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch args[0] {
	case "serve":
		return serve(ctx, cfg, log)
	case "login":
		return login(ctx, cfg, log)
	case "probe":
		return probe(ctx, cfg, log)
	default:
		return errors.New(usage)
	}
}

// serve runs the MCP server on stdin/stdout until the client hangs up.
// It starts without a login: tools then explain how to log in.
func serve(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	session := newSession(cfg)

	readers := &mcpserver.Memo{Auth: session, Builder: mcpserver.BuilderFunc(func(ctx context.Context) (mcpserver.Reader, error) {
		client, err := newClient(ctx, cfg, session)
		if err != nil {
			return nil, err // not a typed nil in the interface
		}

		return client, nil
	})}

	server := mcpserver.NewServer(mcpserver.Options{Readers: readers, Auth: session})

	log.Info("serving MCP on stdio", "version", mcpserver.Version)

	err := server.Run(ctx, &mcp.StdioTransport{})
	if errors.Is(err, context.Canceled) {
		return nil
	}

	return err
}

func login(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()

	qr := &auth.QRLogin{
		Config: cfg,
		HTTP:   netx.Direct(0), // the QR long-poll waits for the scan; loginTimeout bounds it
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

// probe checks the whole read path against the server and logs only counts:
// token, chats by type, and one chat's history (decrypted vs failed).
func probe(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	session := newSession(cfg)

	client, err := newClient(ctx, cfg, session)
	if err != nil {
		return err
	}

	creds, err := session.Credentials(ctx)
	if err != nil {
		return err
	}

	log.Info("token ok", "expires_at", creds.TokenExpiresAt.Local().Format(time.RFC3339))

	chats, err := client.Chats(ctx)
	if err != nil {
		return err
	}

	byType := map[express.ChatType]int{}
	for _, c := range chats {
		byType[c.Type]++
	}

	log.Info("chats ok", "total", len(chats), "dm", byType[express.ChatDM],
		"group", byType[express.ChatGroup], "channel", byType[express.ChatChannel], "notes", byType[express.ChatNotes])

	if len(chats) == 0 {
		return nil
	}

	page, err := client.Messages(ctx, chats[0].ID, express.MessagesOptions{})
	if err != nil {
		return err
	}

	failed, named := 0, 0

	for _, m := range page.Messages {
		if strings.HasPrefix(m.Message, "[decrypt failed:") {
			failed++
		}

		if m.Sender != "" && !strings.HasPrefix(m.SenderHUID, m.Sender) {
			named++
		}
	}

	log.Info("history ok", "messages", page.Count, "decrypt_failed", failed,
		"with_sender_name", named, "has_more", page.HasMore)

	return nil
}
