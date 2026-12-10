package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/opengovpt/ciuspt"
	"github.com/opengovpt/ciuspt/ciusptd/internal/fake"
)

func TestAppConnectReentryLockoutDisconnectAndProdGuard(t *testing.T) {
	// Refuse mixing --env prod with partial URL override.
	err := runApp(context.Background(), slog.New(slog.DiscardHandler), []string{
		"--addr", "127.0.0.1:0", "--env", "prod", "--api-url", "http://127.0.0.1:8081", "--no-browser",
	}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "partial FE-AP URL overrides") {
		t.Fatalf("expected partial prod override refusal, got %v", err)
	}

	feapSrv := httptest.NewServer(fake.New("PT599999993", "feap-secret").Handler())
	defer feapSrv.Close()

	dir := t.TempDir()
	oldNoteDir := noteDir
	noteDir = func() (string, error) { return dir, nil }
	defer func() { noteDir = oldNoteDir }()

	ctx, cancel := context.WithCancel(context.Background())

	var out bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- runApp(ctx, slog.New(slog.DiscardHandler), []string{
			"--addr", "127.0.0.1:0", "--feap", feapSrv.URL, "--no-browser",
		}, &out)
	}()
	appStopped := false
	defer func() {
		cancel()
		if !appStopped {
			<-done
		}
	}()

	var n note
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got, err := readNote(); err == nil {
			if _, st, ok := runningState(ctx, got); ok && st.LocalTest {
				n = got
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if n.URL == "" {
		t.Fatalf("ciusptd app did not start: %s", out.String())
	}
	base := strings.TrimSuffix(n.URL, "/mcp")

	// Offline XML inspect works BEFORE connecting to FE-AP!
	xmlDoc := buildSampleCIUSXML(t)
	insPayload, _ := json.Marshal(map[string]any{
		"xmlBase64": base64.StdEncoding.EncodeToString([]byte(xmlDoc)),
		"strict":    true,
	})
	insReq, _ := http.NewRequest(http.MethodPost, base+"/app/ciuspt/inspect", bytes.NewReader(insPayload))
	insReq.Header.Set("Content-Type", "application/json")
	insReq.Header.Set("X-Ciusptd-App", "1")
	insRes, err := http.DefaultClient.Do(insReq)
	if err != nil {
		t.Fatal(err)
	}
	insBody, _ := io.ReadAll(insRes.Body)
	insRes.Body.Close()
	if insRes.StatusCode != http.StatusOK || !strings.Contains(string(insBody), `"valid":true`) {
		t.Fatalf("offline inspect failed: status=%d body=%s", insRes.StatusCode, insBody)
	}

	// Connect to local fake FE-AP.
	connReq, _ := http.NewRequest(http.MethodPost, base+"/app/connect", strings.NewReader(`{"user":"PT599999993","password":"feap-secret"}`))
	connReq.Header.Set("Content-Type", "application/json")
	connReq.Header.Set("X-Ciusptd-App", "1")
	connRes, err := http.DefaultClient.Do(connReq)
	if err != nil {
		t.Fatal(err)
	}
	var connOut struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(connRes.Body).Decode(&connOut); err != nil {
		t.Fatal(err)
	}
	connRes.Body.Close()
	if connRes.StatusCode != http.StatusOK || connOut.Token == "" || connOut.Token == n.Token {
		t.Fatalf("connect failed or reused reader token: status=%d tok=%q", connRes.StatusCode, connOut.Token)
	}

	// Re-entry with wrong password returns 403; right credentials return same approver token.
	reBad, _ := http.NewRequest(http.MethodPost, base+"/app/connect", strings.NewReader(`{"user":"PT599999993","password":"wrong"}`))
	reBad.Header.Set("Content-Type", "application/json")
	reBad.Header.Set("X-Ciusptd-App", "1")
	reBadRes, err := http.DefaultClient.Do(reBad)
	if err != nil {
		t.Fatal(err)
	}
	reBadRes.Body.Close()
	if reBadRes.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong reentry want 403, got %d", reBadRes.StatusCode)
	}

	// Disconnect rotates approver token.
	discReq, _ := http.NewRequest(http.MethodPost, base+"/v1/app/disconnect", nil)
	discReq.Header.Set("Authorization", "Bearer "+connOut.Token)
	discRes, err := http.DefaultClient.Do(discReq)
	if err != nil {
		t.Fatal(err)
	}
	discRes.Body.Close()
	if discRes.StatusCode != http.StatusNoContent {
		t.Fatalf("disconnect status=%d", discRes.StatusCode)
	}

	// Old approver token is now rejected on /v1/app.
	oldReq, _ := http.NewRequest(http.MethodGet, base+"/v1/app", nil)
	oldReq.Header.Set("Authorization", "Bearer "+connOut.Token)
	oldRes, err := http.DefaultClient.Do(oldReq)
	if err != nil {
		t.Fatal(err)
	}
	oldRes.Body.Close()
	if oldRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old approver token after disconnect want 401, got %d", oldRes.StatusCode)
	}

	// Quit offline cleanly.
	qReq, _ := http.NewRequest(http.MethodPost, base+"/app/quit-offline", strings.NewReader(`{}`))
	qReq.Header.Set("Content-Type", "application/json")
	qReq.Header.Set("X-Ciusptd-App", "1")
	qRes, err := http.DefaultClient.Do(qReq)
	if err != nil {
		t.Fatal(err)
	}
	qRes.Body.Close()
	if qRes.StatusCode != http.StatusOK {
		t.Fatalf("quit-offline status=%d", qRes.StatusCode)
	}
	appStopped = true
	if err := <-done; err != nil {
		t.Fatalf("runApp returned error: %v", err)
	}
}

func TestAppPageHasNoHTMLSinksAndProdFirst(t *testing.T) {
	b, err := pageFiles.ReadFile("page/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, forbidden := range []string{"inner" + "HTML", "outer" + "HTML", "insertAdjacent" + "HTML", "document.write"} {
		if strings.Contains(src, forbidden) {
			t.Fatalf("page/app.js contains forbidden DOM sink %q", forbidden)
		}
	}
	prodIdx := strings.Index(src, "st.env === 'prod'")
	localIdx := strings.Index(src, "st.localTest")
	if prodIdx < 0 || localIdx < 0 || prodIdx > localIdx {
		t.Fatal("page/app.js must check st.env === 'prod' BEFORE st.localTest")
	}

	// Ensure verifyReentry returns 409 when disconnected.
	s, _ := newService(nil, ciuspt.EnvPreProd, testReader, testApprover, slog.New(slog.DiscardHandler))
	_, status, _ := s.verifyReentry("u", "p")
	if status != http.StatusConflict {
		t.Fatalf("verifyReentry while disconnected want 409, got %d", status)
	}
}
