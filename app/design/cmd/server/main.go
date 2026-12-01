package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/rest"
	"golang.org/x/term"

	"looklook/app/design/internal/config"
	"looklook/app/design/internal/modules/catalog"
	"looklook/app/design/internal/modules/identity"
	"looklook/app/design/internal/platform"
	"looklook/app/design/internal/transport"
	"looklook/app/design/migrations"
)

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		return fmt.Errorf("usage: design-server serve|migrate|maintenance|admin create|openapi [-f config.yaml]")
	}

	command := os.Args[1]
	args := os.Args[2:]

	if command == "openapi" {
		api := &transport.API{}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(api.OpenAPI())
	}

	if command == "admin" {
		if len(args) == 0 || args[0] != "create" {
			return fmt.Errorf("usage: design-server admin create [-f config.yaml]")
		}
		args = args[1:]
	} else if command != "serve" && command != "migrate" && command != "maintenance" {
		return fmt.Errorf("unknown command: %s", command)
	}

	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	configFile := fs.String("f", "app/design/etc/design.yaml", "configuration file")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*configFile)
	if err != nil {
		return err
	}

	db, err := platform.Open(cfg.MySQLDSN)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if command == "migrate" {
		if err = migrations.Apply(ctx, db); err != nil {
			return err
		}
		fmt.Println("Design schema migration complete.")
		return nil
	}

	if err = migrations.Check(ctx, db); err != nil {
		return err
	}

	identities := &identity.Service{
		DB:      db,
		Secret:  []byte(cfg.JWTSecret),
		Access:  time.Duration(cfg.AccessMinutes) * time.Minute,
		Refresh: time.Duration(cfg.RefreshDays) * 24 * time.Hour,
	}

	if command == "admin" {
		return runAdminCreate(identities)
	}

	if err = os.MkdirAll(cfg.StorageDir, 0o700); err != nil {
		return err
	}

	api := transport.New(cfg, identities, &catalog.Service{DB: db})
	if command == "maintenance" {
		return api.Maintenance(ctx)
	}

	if err = api.Ready(ctx); err != nil {
		return err
	}

	srv, err := rest.NewServer(
		cfg.RestConf,
		rest.WithNotFoundHandler(api.NotFoundHandler()),
		rest.WithNotAllowedHandler(api.ErrorHandler(http.StatusMethodNotAllowed, "请求方法不允许")),
	)
	if err != nil {
		return err
	}
	defer srv.Stop()

	srv.AddRoutes(api.RestRoutes())
	log.Printf("Design API listening on %s:%d", cfg.Host, cfg.Port)

	background, stop := context.WithCancel(context.Background())
	defer stop()

	go api.RunMaintenance(background)
	go api.Tasks.Run(background)

	srv.Start()
	return nil
}

func runAdminCreate(identities *identity.Service) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return fmt.Errorf("admin create requires an interactive terminal; passwords are not accepted as command-line arguments")
	}

	fmt.Print("Admin username: ")
	username, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return err
	}

	fmt.Print("Password: ")
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return err
	}

	fmt.Print("Confirm password: ")
	again, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return err
	}

	if string(password) != string(again) {
		return fmt.Errorf("passwords do not match")
	}

	// Human input time is not part of the DB operation timeout.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	id, err := identities.CreateAdmin(ctx, 0, strings.TrimSpace(username), string(password), nil, true, "bootstrap")
	if err != nil {
		return err
	}
	fmt.Printf("Created initial administrator %s.\n", id)
	return nil
}
