package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func stdio(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	address := fs.String("url", "http://127.0.0.1:8080/mcp", "the running ciusptd's MCP address")
	_ = fs.Parse(args)
	if fs.NArg() > 0 {
		return &exitError{code: 2, err: errors.New("mcp takes no positional arguments")}
	}

	token := os.Getenv("CIUSPTD_TOKEN")
	_ = os.Unsetenv("CIUSPTD_TOKEN")
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "url" })

	var find func(context.Context) (note, error)
	if token == "" && !given {
		find = fromNote
	} else {
		if token == "" {
			return errors.New("set CIUSPTD_TOKEN to ciusptd's reader bearer token")
		}
		if err := checkMCPURL(*address); err != nil {
			return fmt.Errorf("ciusptd's address: %w", err)
		}
		find = at(*address, token)
	}
	if err := relay(ctx, find, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

func at(address, token string) func(context.Context) (note, error) {
	return func(context.Context) (note, error) {
		return note{URL: address, Token: token}, nil
	}
}

func fromNote(ctx context.Context) (note, error) {
	if n, err := readNote(); err == nil {
		if _, _, ok := runningState(ctx, n); ok {
			return n, nil
		}
	}
	return note{}, errors.New("ciusptd app is not running on this computer: start ciusptd, or set CIUSPTD_TOKEN to a running ciusptd's reader token")
}

func checkMCPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Host == "" {
		return errors.New("missing host")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		h := u.Hostname()
		if strings.EqualFold(h, "localhost") {
			return nil
		}
		if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
			return nil
		}
		return errors.New("plain HTTP is refused for non-loopback hosts")
	}
	return fmt.Errorf("unsupported scheme %q", u.Scheme)
}

func relay(ctx context.Context, find func(context.Context) (note, error), t mcp.Transport) error {
	connect := func(cctx context.Context) (*mcp.ClientSession, error) {
		first, err := find(cctx)
		if err != nil {
			return nil, err
		}
		client := mcp.NewClient(&mcp.Implementation{Name: "ciusptd-mcp", Version: version()}, nil)
		return client.Connect(cctx, &mcp.StreamableClientTransport{
			Endpoint: first.URL,
			HTTPClient: &http.Client{
				Transport: toCiusptd{find: find},
				CheckRedirect: func(*http.Request, []*http.Request) error {
					return http.ErrUseLastResponse
				},
			},
		}, nil)
	}

	var mu sync.Mutex
	cs, err := connect(ctx)
	if err != nil {
		return err
	}
	defer func() {
		mu.Lock()
		if cs != nil {
			_ = cs.Close()
		}
		mu.Unlock()
	}()

	getSession := func() *mcp.ClientSession {
		mu.Lock()
		defer mu.Unlock()
		return cs
	}
	reconnect := func(cctx context.Context, broken *mcp.ClientSession) (*mcp.ClientSession, error) {
		mu.Lock()
		defer mu.Unlock()
		if cs != broken && cs != nil {
			return cs, nil
		}
		if cs != nil {
			_ = cs.Close()
			cs = nil
		}
		next, err := connect(cctx)
		if err != nil {
			return nil, err
		}
		cs = next
		return cs, nil
	}

	server := mcp.NewServer(&mcp.Implementation{Name: "ciusptd", Version: version()},
		&mcp.ServerOptions{Instructions: cs.InitializeResult().Instructions})
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			return err
		}
		server.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			cur := getSession()
			if cur == nil {
				var rerr error
				cur, rerr = reconnect(ctx, nil)
				if rerr != nil {
					return nil, rerr
				}
			}
			res, err := cur.CallTool(ctx, &mcp.CallToolParams{Name: req.Params.Name, Arguments: req.Params.Arguments})
			if err != nil && shouldReconnectRelay(err) {
				next, rerr := reconnect(ctx, cur)
				if rerr != nil {
					return nil, err
				}
				return next.CallTool(ctx, &mcp.CallToolParams{Name: req.Params.Name, Arguments: req.Params.Arguments})
			}
			return res, err
		})
	}
	return server.Run(ctx, t)
}

func shouldReconnectRelay(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, mcp.ErrConnectionClosed) {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "session not found") || strings.Contains(s, "connection closed")
}

type toCiusptd struct {
	find func(context.Context) (note, error)
}

func (t toCiusptd) RoundTrip(r *http.Request) (*http.Response, error) {
	n, err := t.find(r.Context())
	if err != nil {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, err
	}
	u, err := url.Parse(n.URL)
	if err != nil {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, err
	}
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host, r.Host = u.Scheme, u.Host, u.Host
	r.Header.Set("Authorization", "Bearer "+n.Token)
	return http.DefaultTransport.RoundTrip(r)
}
