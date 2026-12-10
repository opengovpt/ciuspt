// Command ciusptd exposes Portugal's CIUS-PT 2.1.1 (UBL 2.1) and eSPap FE-AP library as a
// local browser app with human confirmation, an HTTP API (OpenAPI 3.1/3.0.3), an MCP server,
// an offline XML validator CLI, and a local FE-AP simulator.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/opengovpt/ciuspt"
	"github.com/opengovpt/ciuspt/ciusptd/internal/fake"
)

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cmd, args := "app", []string(nil)
	if len(os.Args) > 1 {
		cmd, args = os.Args[1], os.Args[2:]
	}
	ctx, stop := untilAskedToEnd(context.Background())
	defer stop()

	var err error
	switch cmd {
	case "app":
		err = runApp(ctx, log, args, os.Stderr)
	case "serve":
		err = serve(ctx, log, args)
	case "fake":
		err = runFake(ctx, log, args)
	case "openapi":
		err = openapi(args)
	case "mcp":
		err = stdio(ctx, args)
	case "check":
		err = runCheck(ctx, args)
	case "version", "--version":
		fmt.Printf("ciusptd %s\n", version())
	default:
		err = &exitError{code: 2, err: fmt.Errorf("unknown command %q: ciusptd app | serve | fake | openapi | mcp | check | version", cmd)}
	}
	if err != nil {
		code := 2
		var ee *exitError
		if errors.As(err, &ee) {
			code = ee.code
		}
		log.Error(err.Error())
		os.Exit(code)
	}
}

func untilAskedToEnd(ctx context.Context) (context.Context, context.CancelFunc) {
	asks := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		asks = append(asks, syscall.SIGHUP)
	}
	return signal.NotifyContext(ctx, asks...)
}

func validateToken(name, token string) error {
	if len(token) < 24 {
		return fmt.Errorf("set %s to at least 24 characters (openssl rand -hex 24)", name)
	}
	if strings.TrimSpace(token) != token {
		return fmt.Errorf("%s must not start or end with whitespace", name)
	}
	distinct := map[rune]struct{}{}
	for _, r := range token {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s must not contain control characters", name)
		}
		distinct[r] = struct{}{}
	}
	if len(distinct) < 8 || isPeriodicToken(token) {
		return fmt.Errorf("%s is too weak (use openssl rand -hex 24)", name)
	}
	return nil
}

func isPeriodicToken(s string) bool {
	for p := 1; p <= len(s)/2 && p <= 8; p++ {
		if len(s)%p != 0 {
			continue
		}
		if strings.Repeat(s[:p], len(s)/p) == s {
			return true
		}
	}
	return false
}

func resolveFEAPEndpoints(feapBase, apiURL, messagesURL string) (string, string) {
	base := strings.TrimRight(strings.TrimSpace(feapBase), "/")
	a := strings.TrimRight(strings.TrimSpace(apiURL), "/")
	m := strings.TrimRight(strings.TrimSpace(messagesURL), "/")
	if base != "" {
		if a == "" {
			a = base
		}
		if m == "" {
			m = base
		}
	}
	return a, m
}

func serve(ctx context.Context, log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "address to listen on (place TLS in front for non-loopback)")
	envName := fs.String("env", string(ciuspt.EnvPreProd), "FE-AP environment: preprod (default) or prod")
	offline := fs.Bool("offline", false, "run offline CIUS-PT validation and XML build tools only without FE-AP credentials")
	feapBase := fs.String("feap", "", "override base URL for FE-AP endpoints (e.g. http://127.0.0.1:8081)")
	apiURL := fs.String("api-url", "", "override FE-AP Document Server API base URL")
	messagesURL := fs.String("messages-url", "", "override FE-AP status messages base URL")
	_ = fs.Parse(args)
	if fs.NArg() > 0 {
		return &exitError{code: 2, err: errors.New("serve takes no positional arguments")}
	}
	env := ciuspt.Environment(*envName)
	if env != ciuspt.EnvPreProd && env != ciuspt.EnvProd {
		return &exitError{code: 2, err: fmt.Errorf("unknown --env %q (use preprod or prod)", *envName)}
	}
	aURL, mURL := resolveFEAPEndpoints(*feapBase, *apiURL, *messagesURL)
	if env == ciuspt.EnvProd && (aURL != "" || mURL != "") && !(aURL != "" && mURL != "") {
		return &exitError{code: 2, err: errors.New("refusing to mix --env prod with partial FE-AP URL overrides")}
	}

	reader := os.Getenv("CIUSPTD_TOKEN")
	approver := os.Getenv("CIUSPTD_APPROVER_TOKEN")
	user := os.Getenv("FEAP_USER")
	pass := os.Getenv("FEAP_PASSWORD")
	bUser := os.Getenv("FEAP_BASIC_USER")
	bPass := os.Getenv("FEAP_BASIC_PASSWORD")
	for _, k := range []string{"CIUSPTD_TOKEN", "CIUSPTD_APPROVER_TOKEN", "FEAP_USER", "FEAP_PASSWORD", "FEAP_BASIC_USER", "FEAP_BASIC_PASSWORD"} {
		_ = os.Unsetenv(k)
	}

	if err := validateToken("CIUSPTD_TOKEN", reader); err != nil {
		return &exitError{code: 2, err: err}
	}
	if !*offline {
		if err := validateToken("CIUSPTD_APPROVER_TOKEN", approver); err != nil {
			return &exitError{code: 2, err: err}
		}
		if tokenMatch(reader, approver) {
			return &exitError{code: 2, err: errors.New("CIUSPTD_APPROVER_TOKEN must be different from CIUSPTD_TOKEN")}
		}
	} else if approver == "" {
		approver = secret()
	}

	var client *ciuspt.Client
	if !*offline {
		var err error
		client, err = ciuspt.NewClient(ciuspt.ClientConfig{
			Environment: env,
			BaseURL:     aURL,
			MessagesURL: mURL,
			Username:    user,
			Password:    pass,
			BasicUser:   bUser,
			BasicPass:   bPass,
		})
		if err != nil {
			return &exitError{code: 2, err: err}
		}
	}

	if host, _, err := net.SplitHostPort(*addr); err != nil || !loopback(host) {
		log.Warn("binding non-loopback address over plain HTTP; place TLS in front for remote callers", "addr", *addr)
	}
	_, h := newService(client, env, reader, approver, log)
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	return serveOn(ctx, log, ln, h)
}

func runFake(ctx context.Context, log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("fake", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:8081", "address for the local FE-AP simulator (loopback only)")
	user := fs.String("user", "", "optional required username (empty accepts any non-empty credentials)")
	pass := fs.String("pass", "", "optional required password")
	_ = fs.Parse(args)
	if fs.NArg() > 0 {
		return &exitError{code: 2, err: errors.New("fake takes no positional arguments")}
	}
	if host, _, err := net.SplitHostPort(*addr); err != nil || !loopback(host) {
		return &exitError{code: 2, err: errors.New("ciusptd fake listens on loopback addresses only")}
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	log.Info("FE-AP local simulator listening", "addr", ln.Addr().String())
	return serveOn(ctx, log, ln, fake.New(*user, *pass).Handler())
}

func serveOn(ctx context.Context, log *slog.Logger, ln net.Listener, h http.Handler) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()
	log.Info("listening", "addr", ln.Addr().String())
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-done
	return nil
}

func openapi(args []string) error {
	fs := flag.NewFlagSet("openapi", flag.ExitOnError)
	v30 := fs.Bool("3.0", false, "write OpenAPI 3.0.3 instead of 3.1")
	server := fs.String("server", "", "ciusptd's public URL for the OpenAPI servers block")
	_ = fs.Parse(args)
	if fs.NArg() > 0 {
		return &exitError{code: 2, err: errors.New("openapi takes no positional arguments")}
	}
	s, _ := newService(nil, ciuspt.EnvPreProd, "reader", "approver", slog.New(slog.DiscardHandler))
	if *server != "" {
		s.api.OpenAPI().Servers = []*huma.Server{{URL: *server}}
	}
	var b []byte
	var err error
	if *v30 {
		b, err = s.api.OpenAPI().Downgrade()
	} else {
		b, err = json.Marshal(s.api.OpenAPI())
	}
	if err != nil {
		return err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, b, "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	_, err = os.Stdout.Write(out.Bytes())
	return err
}

func runCheck(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	strict := fs.Bool("strict", false, "also enforce FE-AP Section 5 portal quality checks (IBAN mod-97, PT NIF mod-11, email, PDF magic)")
	maxBytes := fs.Int64("max-bytes", ciuspt.DefaultMaxBytes, "maximum XML input size in bytes")
	_ = fs.Parse(args)
	if fs.NArg() != 1 {
		return &exitError{code: 2, err: errors.New("usage: ciusptd check [--strict] [--max-bytes N] <file.xml | ->")}
	}
	if *maxBytes <= 0 {
		return &exitError{code: 2, err: errors.New("--max-bytes must be positive")}
	}
	var r io.Reader
	if fs.Arg(0) == "-" {
		r = os.Stdin
	} else {
		f, err := os.Open(fs.Arg(0))
		if err != nil {
			return &exitError{code: 2, err: err}
		}
		defer f.Close()
		r = f
	}
	doc, err := ciuspt.ReadMax(r, *maxBytes)
	if err != nil {
		return &exitError{code: 2, err: err}
	}
	if err := ctx.Err(); err != nil {
		return &exitError{code: 2, err: err}
	}
	probs := ciuspt.CheckWithOptions(doc, ciuspt.CheckOptions{StrictFEAP: *strict})
	if probs == nil {
		probs = []ciuspt.Problem{}
	}
	report := struct {
		Valid    bool             `json:"valid"`
		Strict   bool             `json:"strict"`
		Problems []ciuspt.Problem `json:"problems"`
		Summary  ciuspt.Summary   `json:"summary"`
	}{
		Valid:    len(probs) == 0,
		Strict:   *strict,
		Problems: probs,
		Summary:  ciuspt.Summarize(doc),
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		return &exitError{code: 2, err: err}
	}
	if !report.Valid {
		return &exitError{code: 1, err: errors.New("CIUS-PT validation failed")}
	}
	return nil
}
