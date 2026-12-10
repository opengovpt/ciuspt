package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"github.com/opengovpt/ciuspt"
)

//go:embed page/index.html page/app.css page/app.js
var pageFiles embed.FS

const appInspectMaxBody = 22 << 20

type app struct {
	s            *service
	env          ciuspt.Environment
	apiURL       string
	messagesURL  string
	targetLabel  string
	customTarget bool
	localTest    bool
	configHash   string
	noProbe      bool
	reentryDelay time.Duration
	log          *slog.Logger
	quit         context.CancelFunc
	ending       <-chan struct{}
	trying       chan struct{}
}

var appAddr = "127.0.0.1:8080"

func runApp(ctx context.Context, log *slog.Logger, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("app", flag.ExitOnError)
	addr := fs.String("addr", appAddr, "where to listen, on this computer only; when omitted and busy, picks a free port")
	envName := fs.String("env", string(ciuspt.EnvPreProd), "FE-AP environment: preprod (default) or prod")
	feapBase := fs.String("feap", "", "override base URL for all FE-AP endpoints (e.g. http://127.0.0.1:8081 with ciusptd fake)")
	apiURL := fs.String("api-url", "", "override FE-AP Document Server API base URL")
	messagesURL := fs.String("messages-url", "", "override FE-AP status messages base URL")
	noProbe := fs.Bool("no-probe", false, "skip initial JWT authentication probe when connecting")
	noBrowser := fs.Bool("no-browser", false, "do not open the page: print its address only")
	_ = fs.Parse(args)
	if fs.NArg() > 0 {
		return &exitError{code: 2, err: errors.New("app takes no positional arguments")}
	}
	if host, _, err := net.SplitHostPort(*addr); err != nil || !loopback(host) {
		return &exitError{code: 2, err: errors.New("ciusptd app listens only on this computer, such as 127.0.0.1:8080; to serve a network, use ciusptd serve behind TLS")}
	}
	env := ciuspt.Environment(*envName)
	if env != ciuspt.EnvPreProd && env != ciuspt.EnvProd {
		return &exitError{code: 2, err: fmt.Errorf("unknown --env %q (use preprod or prod)", *envName)}
	}
	aURL, mURL := resolveFEAPEndpoints(*feapBase, *apiURL, *messagesURL)
	if err := validateFEAPOverrides(env, aURL, mURL); err != nil {
		return &exitError{code: 2, err: err}
	}
	custom := aURL != "" || mURL != ""
	localTest := env != ciuspt.EnvProd && aURL != "" && isLoopbackURL(aURL) && (mURL == "" || isLoopbackURL(mURL))
	target := string(env)
	if *feapBase != "" {
		target = *feapBase
	} else if aURL != "" {
		target = aURL
	} else if mURL != "" {
		target = string(env) + " + " + mURL
	}
	cfgSum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%s\x00%t", env, aURL, mURL, *noProbe)))
	cfgHash := hex.EncodeToString(cfgSum[:16])

	for _, k := range []string{"FEAP_USER", "FEAP_PASSWORD", "FEAP_BASIC_USER", "FEAP_BASIC_PASSWORD", "CIUSPTD_TOKEN", "CIUSPTD_APPROVER_TOKEN"} {
		_ = os.Unsetenv(k)
	}

	show := func(said, page string) {
		if *noBrowser {
			fmt.Fprintf(out, "\nciusptd: %s em %s, só neste computador. Abra esse endereço no seu navegador.\n", said, page)
			return
		}
		fmt.Fprintf(out, "\nciusptd: %s em %s, só neste computador. A página abre no seu navegador; se não abrir, abra esse endereço.\n", said, page)
		if err := openBrowser(page); err != nil {
			log.Warn("could not open the browser", "err", err.Error())
		}
	}

	if n, err := readNote(); err == nil {
		if page, st, ok := runningState(ctx, n); ok {
			if st.Env != string(env) || st.Target != target || st.CustomTarget != custom || st.ConfigHash != cfgHash {
				return fmt.Errorf("ciusptd app is already running for %s (%s) at %s; stop it before starting one for %s (%s)",
					st.Env, st.Target, page, env, target)
			}
			show("já estava aberto", page)
			return nil
		}
	}

	ctx, quit := context.WithCancel(ctx)
	defer quit()
	s, h := newServiceWithOpts(nil, env, secret(), secret(), true, log)

	a := &app{
		s:            s,
		env:          env,
		apiURL:       aURL,
		messagesURL:  mURL,
		targetLabel:  target,
		customTarget: custom,
		localTest:    localTest,
		configHash:   cfgHash,
		noProbe:      *noProbe,
		reentryDelay: 500 * time.Millisecond,
		log:          log,
		quit:         quit,
		ending:       ctx.Done(),
	}
	a.routes()

	ln, err := net.Listen("tcp", *addr)
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "addr" })
	if err != nil && !given {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		return err
	}
	at := ln.Addr().String()
	if err := writeNote(note{URL: "http://" + at + "/mcp", Token: s.reader}); err != nil {
		log.Warn("AIs on this computer will not find ciusptd", "err", err.Error())
	}
	defer removeNote(s.reader)

	show("está aberto", "http://"+at+"/")
	fmt.Fprint(out, "Para terminar, feche esta janela ou escolha «Terminar o ciusptd» na página.\n\n")
	return serveOn(ctx, log, ln, a.local(h))
}

func secret() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && loopback(u.Hostname())
}

func (a *app) local(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if name, _, err := net.SplitHostPort(host); err == nil {
			host = name
		}
		foreign := !loopback(host)
		for _, origin := range r.Header.Values("Origin") {
			foreign = foreign || origin != "http://"+r.Host
		}
		if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "none" {
			if strings.HasPrefix(r.URL.Path, "/app/") || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
				foreign = true
			}
		}
		if foreign {
			a.log.Warn("refused a request that was not this computer's own", "method", r.Method, "path", r.URL.Path)
			http.Error(w, "ciusptd app answers only this computer", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func openBrowser(address string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	case "darwin":
		cmd = exec.Command("open", address)
	default:
		cmd = exec.Command("xdg-open", address)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

const pagePolicy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src data:; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

type (
	openState struct {
		Ciusptd      string `json:"ciusptd"`
		Program      string `json:"program"`
		Env          string `json:"env"`
		Target       string `json:"target"`
		CustomTarget bool   `json:"customTarget"`
		LocalTest    bool   `json:"localTest"`
		ConfigHash   string `json:"configHash,omitempty"`
		Connected    bool   `json:"connected"`
		Proof        string `json:"proof,omitempty"`
	}
	appOut struct {
		CacheControl string `header:"Cache-Control"`
		Body         struct {
			User        string       `json:"user"`
			Env         string       `json:"env"`
			Target      string       `json:"target"`
			Program     string       `json:"program"`
			Submissions []Submission `json:"submissions"`
		}
	}
	none struct{}
)

func (a *app) routes() {
	a.trying = make(chan struct{}, 1)
	if a.reentryDelay == 0 {
		a.reentryDelay = 500 * time.Millisecond
	}
	file := func(pattern, name, contentType string) {
		b, err := pageFiles.ReadFile("page/" + name)
		if err != nil {
			panic(err)
		}
		a.s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Content-Type", contentType)
			h.Set("Content-Security-Policy", pagePolicy)
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
			h.Set("Cache-Control", "no-store")
			_, _ = w.Write(b)
		})
	}
	file("GET /{$}", "index.html", "text/html; charset=utf-8")
	file("GET /app.css", "app.css", "text/css; charset=utf-8")
	file("GET /app.js", "app.js", "text/javascript; charset=utf-8")

	a.s.mux.HandleFunc("GET /app/state", func(w http.ResponseWriter, r *http.Request) {
		_, connected := a.s.hasSession()
		st := openState{
			Ciusptd:      version(),
			Program:      program(),
			Env:          string(a.env),
			Target:       a.targetLabel,
			CustomTarget: a.customTarget,
			LocalTest:    a.localTest,
			ConfigHash:   a.configHash,
			Connected:    connected,
		}
		if n := r.URL.Query().Get("n"); n != "" && len(n) <= 64 {
			st.Proof = proof(a.s.reader, n)
		}
		answer(w, http.StatusOK, st)
	})
	a.s.mux.HandleFunc("POST /app/connect", a.connect)
	a.s.mux.HandleFunc("POST /app/ciuspt/inspect", a.inspectLocal)
	a.s.mux.HandleFunc("POST /app/quit-offline", a.quitOffline)

	a.s.unlogged = func(r *http.Request) bool {
		return r.Method == http.MethodGet && (r.URL.Path == "/app/state" || r.URL.Path == "/v1/app")
	}

	op := func(id, method, path string) huma.Operation {
		return huma.Operation{
			OperationID: id,
			Method:      method,
			Path:        path,
			Hidden:      true,
			Metadata:    map[string]any{approveMeta: true},
		}
	}
	add(a.s, op("app", http.MethodGet, "/v1/app"), false, true, false, func(ctx context.Context, _ *none) (*appOut, error) {
		user, ok := a.s.hasSession()
		if !ok {
			return nil, huma.Error409Conflict("ciusptd is not connected to FE-AP yet")
		}
		out := &appOut{CacheControl: "no-store"}
		out.Body.User = user
		out.Body.Env = string(a.env)
		out.Body.Target = a.targetLabel
		out.Body.Program = program()
		out.Body.Submissions = a.s.submissions.list()
		return out, nil
	})
	add(a.s, op("app-disconnect", http.MethodPost, "/v1/app/disconnect"), false, false, false, func(ctx context.Context, _ *none) (*none, error) {
		if err := a.s.disconnectApp(); err != nil {
			return nil, err
		}
		return &none{}, nil
	})
	add(a.s, op("app-quit", http.MethodPost, "/v1/app/quit"), false, false, false, func(ctx context.Context, _ *none) (*none, error) {
		if a.s.submissions.hasSending() {
			return nil, huma.Error409Conflict("a submission is currently being transmitted to FE-AP; wait for it to finish before quitting")
		}
		a.quit()
		return &none{}, nil
	})
}

func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *app) waitPenalty(d time.Duration) {
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-a.ending:
	}
}

func (a *app) requireAppHeader(w http.ResponseWriter, r *http.Request) bool {
	if t, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); t != "application/json" {
		answer(w, http.StatusUnsupportedMediaType, map[string]string{"detail": "JSON request body required"})
		return false
	}
	if r.Header.Get("X-Ciusptd-App") != "1" {
		answer(w, http.StatusForbidden, map[string]string{"detail": "missing app header"})
		return false
	}
	return true
}

func (a *app) quitOffline(w http.ResponseWriter, r *http.Request) {
	if !a.requireAppHeader(w, r) {
		return
	}
	if _, connected := a.s.hasSession(); connected {
		answer(w, http.StatusConflict, map[string]string{"detail": "desligue primeiro a sessão FE-AP ou use o token de aprovação"})
		return
	}
	var empty struct{}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&empty); err != nil {
		answer(w, http.StatusBadRequest, map[string]string{"detail": "invalid JSON"})
		return
	}
	a.quit()
	answer(w, http.StatusOK, struct{}{})
}

func (a *app) inspectLocal(w http.ResponseWriter, r *http.Request) {
	if !a.requireAppHeader(w, r) {
		return
	}
	var in struct {
		XMLBase64 string `json:"xmlBase64,omitempty"`
		XML       string `json:"xml,omitempty"`
		Strict    bool   `json:"strict,omitempty"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, appInspectMaxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			answer(w, http.StatusRequestEntityTooLarge, map[string]string{"detail": "ficheiro demasiado grande (máximo 16 MiB)"})
			return
		}
		answer(w, http.StatusBadRequest, map[string]string{"detail": "JSON inválido"})
		return
	}
	var raw []byte
	switch {
	case in.XMLBase64 != "":
		var err error
		raw, err = base64.StdEncoding.DecodeString(in.XMLBase64)
		in.XMLBase64 = ""
		if err != nil {
			answer(w, http.StatusBadRequest, map[string]string{"detail": "base64 inválido"})
			return
		}
	case in.XML != "":
		raw = []byte(in.XML)
		in.XML = ""
	default:
		answer(w, http.StatusBadRequest, map[string]string{"detail": "ficheiro XML CIUS-PT obrigatório"})
		return
	}
	if len(raw) > maxBody {
		answer(w, http.StatusRequestEntityTooLarge, map[string]string{"detail": "o XML excede o limite de 16 MiB"})
		return
	}
	doc, err := ciuspt.ReadMax(bytes.NewReader(raw), maxBody)
	if err != nil {
		answer(w, http.StatusBadRequest, map[string]string{"detail": "XML UBL 2.1 / CIUS-PT inválido"})
		return
	}
	probs, total := ciuspt.CheckLimit(doc, ciuspt.CheckOptions{StrictFEAP: in.Strict}, ciuspt.DefaultMaxProblems)
	if probs == nil {
		probs = []ciuspt.Problem{}
	}
	answer(w, http.StatusOK, struct {
		Valid        bool             `json:"valid"`
		ProblemCount int              `json:"problemCount"`
		Truncated    bool             `json:"truncated,omitempty"`
		Problems     []ciuspt.Problem `json:"problems"`
		Summary      ciuspt.Summary   `json:"summary"`
	}{
		Valid:        total == 0,
		ProblemCount: total,
		Truncated:    total > len(probs),
		Problems:     probs,
		Summary:      ciuspt.Summarize(doc),
	})
}

func (a *app) connect(w http.ResponseWriter, r *http.Request) {
	type refusal struct {
		Detail string `json:"detail"`
	}
	if !a.requireAppHeader(w, r) {
		return
	}

	var in struct {
		User      string `json:"user"`
		Password  string `json:"password"`
		BasicUser string `json:"basicUser,omitempty"`
		BasicPass string `json:"basicPass,omitempty"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		answer(w, http.StatusBadRequest, refusal{Detail: "invalid JSON credentials payload"})
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		answer(w, http.StatusBadRequest, refusal{Detail: "invalid JSON credentials payload"})
		return
	}
	if in.User == "" || in.Password == "" || utf8.RuneCountInString(in.User) > 200 || utf8.RuneCountInString(in.Password) > 200 {
		answer(w, http.StatusBadRequest, refusal{Detail: "utilizador e palavra-passe FE-AP obrigatórios (máx. 200 carateres)"})
		return
	}
	if utf8.RuneCountInString(in.BasicUser) > 200 || utf8.RuneCountInString(in.BasicPass) > 200 {
		answer(w, http.StatusBadRequest, refusal{Detail: "credenciais Basic-Auth excedem o limite de 200 carateres"})
		return
	}
	if (in.BasicUser == "") != (in.BasicPass == "") {
		answer(w, http.StatusBadRequest, refusal{Detail: "indique ambos o utilizador e a palavra-passe Basic-Auth para a API de mensagens"})
		return
	}

	select {
	case a.trying <- struct{}{}:
		defer func() { <-a.trying }()
	case <-r.Context().Done():
		return
	case <-a.ending:
		answer(w, http.StatusServiceUnavailable, refusal{Detail: "ciusptd está a terminar"})
		return
	}

	if _, already := a.s.hasSession(); already {
		if a.s.inReentryCooldown() {
			a.waitPenalty(a.reentryDelay * 4)
		}
		tok, status, detail := a.s.verifyReentry(in.User, in.Password)
		if status == http.StatusOK {
			answer(w, http.StatusOK, map[string]string{"token": tok})
			return
		}
		if status == http.StatusForbidden {
			a.waitPenalty(a.reentryDelay)
		}
		answer(w, status, refusal{Detail: detail})
		return
	}

	client, err := ciuspt.NewClient(ciuspt.ClientConfig{
		Environment: a.env,
		BaseURL:     a.apiURL,
		MessagesURL: a.messagesURL,
		Username:    in.User,
		Password:    in.Password,
		BasicUser:   in.BasicUser,
		BasicPass:   in.BasicPass,
	})
	if err != nil {
		answer(w, http.StatusBadRequest, refusal{Detail: "configuração FE-AP inválida"})
		return
	}
	if !a.noProbe {
		pctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		err := client.Authenticate(pctx)
		cancel()
		if err != nil {
			a.waitPenalty(a.reentryDelay)
			answer(w, http.StatusUnauthorized, refusal{Detail: "a plataforma FE-AP recusou as credenciais ou não respondeu"})
			return
		}
	}

	tok, status, detail := a.s.activateSession(client, in.User, in.Password)
	if status != http.StatusOK {
		if status == http.StatusForbidden {
			a.waitPenalty(a.reentryDelay)
		}
		answer(w, status, refusal{Detail: detail})
		return
	}
	answer(w, http.StatusOK, map[string]string{"token": tok})
}

func program() string {
	p, err := os.Executable()
	if err != nil {
		return "ciusptd"
	}
	if q, err := filepath.EvalSymlinks(p); err == nil {
		p = q
	}
	return p
}

type note struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

var noteDir = os.UserConfigDir

func notePath() (string, error) {
	dir, err := noteDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ciusptd", "app.json"), nil
}

func writeNote(n note) error {
	p, err := notePath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "app.json.*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, p); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func readNote() (note, error) {
	var n note
	p, err := notePath()
	if err != nil {
		return n, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return n, err
	}
	if json.Unmarshal(b, &n) == nil && n.Token != "" {
		if u, err := url.Parse(n.URL); err == nil &&
			u.Scheme == "http" &&
			u.User == nil &&
			u.RawQuery == "" &&
			u.Fragment == "" &&
			loopback(u.Hostname()) &&
			u.Path == "/mcp" {
			return n, nil
		}
	}
	return note{}, errors.New("ciusptd app's note is not readable")
}

func removeNote(token string) {
	if n, err := readNote(); err != nil || n.Token != token {
		return
	}
	if p, err := notePath(); err == nil {
		_ = os.Remove(p)
	}
}

var noteHTTPClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func runningState(ctx context.Context, n note) (page string, st openState, ok bool) {
	base := strings.TrimSuffix(n.URL, "/mcp")
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	number := secret()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/app/state?n="+number, nil)
	if err != nil {
		return "", st, false
	}
	resp, err := noteHTTPClient.Do(req)
	if err != nil {
		return "", st, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 8<<10)).Decode(&st) != nil ||
		!hmac.Equal([]byte(st.Proof), []byte(proof(n.Token, number))) {
		return "", st, false
	}
	return base + "/", st, true
}

func proof(token, number string) string {
	m := hmac.New(sha256.New, []byte(token))
	_, _ = m.Write([]byte("ciusptd app\n" + number))
	return hex.EncodeToString(m.Sum(nil))
}
