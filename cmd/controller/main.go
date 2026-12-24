package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"kami/extensions/catalog"
	"kami/frontend"
	appapi "kami/internal/appmarket/protocol"
	"kami/internal/config"
	"kami/internal/controller"

	"golang.org/x/term"
)

// passwordCommand sets a forgotten or missing password. Access to this server is
// the proof of identity.
func passwordCommand(user string) error {
	if user == "" {
		return errors.New("usage: controller password --user name")
	}
	var password string
	if input := int(os.Stdin.Fd()); term.IsTerminal(input) {
		for _, prompt := range []string{"New password: ", "Repeat it: "} {
			fmt.Fprint(os.Stderr, prompt)
			typed, err := term.ReadPassword(input)
			fmt.Fprintln(os.Stderr)
			if err != nil {
				return err
			}
			if password != "" && password != string(typed) {
				return errors.New("the passwords differ")
			}
			password = string(typed)
		}
	} else {
		typed, err := io.ReadAll(io.LimitReader(os.Stdin, 4<<10))
		if err != nil {
			return err
		}
		password = strings.TrimRight(string(typed), "\r\n")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, err := controller.OpenRedis(ctx, controller.RedisAddress())
	if err != nil {
		return err
	}
	defer store.Close()
	if err := controller.SetPassword(ctx, store, user, password); err != nil {
		return err
	}
	fmt.Println("Password set. Clients that were signed in to this account need to sign in again.")
	return nil
}

func hostCommand(c config.Config, action, user string) error {
	if user == "" {
		return errors.New("specify the account with --user")
	}
	method, route := http.MethodPost, "/v1/host/"+action
	switch action {
	case "status":
		method, route = http.MethodGet, "/v1/host"
	case "delete":
		method, route = http.MethodDelete, "/v1/host/instance"
	case "start", "stop":
	default:
		return errors.New("unknown host action")
	}
	address, err := config.ControllerListenAddress(c.Controller.Listen)
	if err != nil {
		return err
	}
	request, err := http.NewRequest(method, "http://"+address+route, nil)
	if err != nil {
		return err
	}
	// The operator needs no password: reaching the account store is enough.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, err := controller.OpenRedis(ctx, controller.RedisAddress())
	if err != nil {
		return err
	}
	defer store.Close()
	signIn, err := controller.OpenSession(ctx, store, user)
	if err != nil {
		return err
	}
	defer func() { _ = controller.CloseSession(context.Background(), store, signIn.Token) }()
	request.Header.Set("Authorization", "Bearer "+signIn.Token)
	res, err := (&http.Client{Timeout: c.Runtime.StartTimeout}).Do(request)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("controller HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(body)))
	}
	fmt.Print(string(body))
	return nil
}

func run() error {
	args := os.Args[1:]
	command := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
	}
	if command == "web-available" {
		if frontend.Files() == nil {
			return errors.New("this Controller was built without the Web UI")
		}
		return nil
	}
	action := ""
	if command == "host" {
		if len(args) == 0 {
			return errors.New("usage: controller host status|start|stop|delete --user name")
		}
		action, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("controller", flag.ContinueOnError)
	path := flags.String("config", "", "optional tuning YAML")
	envFile := flags.String("env-file", "", "deployment environment file")
	user := flags.String("user", "", "account name for a Host or password command")
	pluginCatalog := flags.String("plugin-catalog", catalog.DefaultURL, "reviewed plugin catalog URL fetched by each Host")
	appCatalog := flags.String("app-catalog", appapi.DefaultURL, "public App catalog URL fetched by each Host")
	applyMigration := flags.Bool("apply", false, "apply offline account settings migration")
	allUsers := flags.Bool("all", false, "migrate every account")
	dryRun := flags.Bool("dry-run", false, "validate migration without writes")
	nasRoot := flags.String("nas-root", "", "existing NAS /kami mount for maintenance")
	printRuntime := flags.Bool("print-runtime", false, "print validated runtime and image")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if command == "password" {
		return passwordCommand(*user)
	}
	c, err := config.Load(*path, *envFile)
	if err != nil {
		return err
	}
	if command == "host" {
		return hostCommand(c, action, *user)
	}
	if err = c.ValidateController(); err != nil {
		return err
	}
	if command == "check" {
		if *printRuntime {
			fmt.Printf("%s\n%s\n", c.Runtime.Provider, c.Runtime.Image)
		} else {
			fmt.Println("Configuration and required credentials: OK")
		}
		return nil
	}
	if command == "migrate-user-settings" {
		if *dryRun && *applyMigration {
			return errors.New("choose --dry-run or --apply")
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		store, err := controller.OpenRedis(ctx, controller.RedisAddress())
		if err != nil {
			return err
		}
		defer store.Close()
		return store.MigrateUserSettings(ctx, c, controller.MigrationOptions{User: *user, All: *allUsers, Apply: *applyMigration, NASRoot: *nasRoot, Output: os.Stdout})
	}
	if command != "serve" && command != "doctor" {
		return errors.New("usage: controller serve|check|doctor|host|password")
	}
	origins, err := allowedOrigins(*envFile)
	if err != nil {
		return err
	}
	driver, err := controller.Driver(c)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if command == "doctor" {
		check, done := context.WithTimeout(ctx, 30*time.Second)
		defer done()
		if err := controller.New(c, driver, nil).Doctor(check); err != nil {
			return err
		}
		fmt.Println("Runtime preflight: OK (no compute created)")
		return nil
	}
	address, err := config.ControllerListenAddress(c.Controller.Listen)
	if err != nil {
		return err
	}
	if controller.InContainer() {
		address = "0.0.0.0:8080"
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	defer listener.Close()
	store, err := controller.OpenRedis(ctx, controller.RedisAddress())
	if err != nil {
		return fmt.Errorf("connect to Redis: %w", err)
	}
	defer store.Close()
	manager := controller.New(c, driver, store)
	manager.PluginCatalogURL = *pluginCatalog
	manager.AppCatalogURL = *appCatalog
	manager.AllowedOrigins = origins
	server := &http.Server{
		Handler:           manager.HandlerWithWeb(controller.WebOptions{Files: frontend.Files()}),
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	result := make(chan error, 1)
	go func() { result <- server.Serve(listener) }()
	fmt.Printf("Controller ready: http://%s\n", listener.Addr())
	select {
	case <-ctx.Done():
	case err = <-result:
	}
	shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	if e := server.Shutdown(shutdown); e != nil {
		_ = server.Close()
		return e
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
