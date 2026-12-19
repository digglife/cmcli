package cli_test

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/digglife/cmcli/internal/cli"
)

func TestRequestBodyFilesAndContentTypes(t *testing.T) {
	base := mock(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	file := filepath.Join(t.TempDir(), "request.json")
	if err := os.WriteFile(file, []byte(`{"name":"Updated"}`), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := invoke(t, []string{"--base-url", base, "api", "POST", "/future", "--yes", "--data", "@" + file}, "")
	if code != 0 || out != "" || errOut != "" {
		t.Fatalf("file body failed: %d %q %q", code, out, errOut)
	}
	code, out, errOut = invoke(t, []string{"--base-url", base, "api", "POST", "/future", "--yes", "--content-type", "text/plain", "--data", "non-JSON"}, "")
	if code != 0 || out != "" || errOut != "" {
		t.Fatalf("raw text body failed: %d %q %q", code, out, errOut)
	}
	code, out, errOut = invoke(t, []string{"--base-url", base, "call", "updateProjectName", "--org", "1", "--project", "2", "--yes"}, "")
	if code != 2 || !strings.Contains(errOut, "requires --data") {
		t.Fatalf("missing body accepted: %d %q %q", code, out, errOut)
	}
	code, out, errOut = invoke(t, []string{"--base-url", base, "call", "updateProjectName", "--org", "1", "--project", "2", "--yes", "--data", "{}", "--content-type", "text/plain"}, "")
	if code != 2 || !strings.Contains(errOut, "content-type must be one of") {
		t.Fatalf("bad media accepted: %d %q %q", code, out, errOut)
	}
}

func TestPaginationMetadata(t *testing.T) {
	for _, body := range []string{`[]`, `{}`, `{"content":[]}`, `{"content":[],"page":{}}`, `{"content":[],"page":{"totalPages":-1}}`, `not-json`} {
		t.Run(body, func(t *testing.T) {
			base := mock(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
			code, out, errOut := invoke(t, []string{"--base-url", base, "orgs", "list", "--all"}, "")
			if code != 1 || out != "" || errOut == "" {
				t.Fatalf("invalid metadata accepted: %d %q %q", code, out, errOut)
			}
		})
	}
	base := mock(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"content":[],"page":{"totalPages":0}}`) })
	file := filepath.Join(t.TempDir(), "all.json")
	code, out, errOut := invoke(t, []string{"--base-url", base, "orgs", "list", "--all", "--file", file}, "")
	if code != 0 || out != "" || errOut != "" {
		t.Fatalf("empty pagination failed: %d %q %q", code, out, errOut)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"content": []`) || !strings.Contains(string(data), `"pagesFetched": 1`) {
		t.Fatalf("unexpected aggregate: %q", data)
	}
}

func TestSameOriginRedirect(t *testing.T) {
	base := mock(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/me" {
			http.Redirect(w, r, "/v2/redirected", http.StatusPermanentRedirect)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"userId":"redirected"}`)
	})
	code, out, errOut := invoke(t, []string{"--base-url", base, "me"}, "")
	if code != 0 || !strings.Contains(out, "redirected") || errOut != "" {
		t.Fatalf("same-origin redirect failed: %d %q %q", code, out, errOut)
	}
}

func TestIncompleteDownloadsLeaveNoFile(t *testing.T) {
	base := mock(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Length", "100")
		fmt.Fprint(w, "partial")
	})
	file := filepath.Join(t.TempDir(), "invoice.pdf")
	code, out, errOut := invoke(t, []string{"--base-url", base, "api", "GET", "/download", "--file", file}, "")
	if code != 1 || out != "" || !strings.Contains(errOut, "unexpected EOF") {
		t.Fatalf("incomplete download succeeded: %d %q %q", code, out, errOut)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("partial download file retained")
	}
}

func TestMalformedJSONAndConfig(t *testing.T) {
	base := mock(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{} {}`)
	})
	code, out, errOut := invoke(t, []string{"--base-url", base, "me"}, "")
	if code != 1 || out != "" || !strings.Contains(errOut, "exactly one JSON value") {
		t.Fatalf("multiple documents accepted: %d %q %q", code, out, errOut)
	}
	code, out, errOut = invoke(t, []string{"--config", filepath.Join(t.TempDir(), "missing.yaml"), "config"}, "")
	if code != 2 || out != "" || !strings.Contains(errOut, "read config file") {
		t.Fatalf("missing config accepted: %d %q %q", code, out, errOut)
	}
	code, out, errOut = invoke(t, []string{"operations", "list", "--method", "DELETE", "--output", "table"}, "")
	if code != 0 || !strings.Contains(out, "deleteApiKey") || strings.Contains(out, "getMe") {
		t.Fatalf("catalog filtering failed: %d %q %q", code, out, errOut)
	}
}

func TestDownloadTimeoutDoesNotKillBodyTransfer(t *testing.T) {
	base := mock(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		fmt.Fprint(w, "first-")
		w.(http.Flusher).Flush()
		time.Sleep(300 * time.Millisecond)
		fmt.Fprint(w, "second")
	})
	file := filepath.Join(t.TempDir(), "slow.pdf")
	code, out, errOut := invoke(t, []string{"--base-url", base, "--timeout", "100ms", "api", "GET", "/download", "--file", file}, "")
	if code != 0 || out != "" || errOut != "" {
		t.Fatalf("slow download killed by timeout: %d %q %q", code, out, errOut)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "first-second" {
		t.Fatalf("corrupt slow download: %q %v", data, err)
	}
	// JSON responses keep the total timeout, including the body.
	slowJSON := mock(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"userId":`)
		w.(http.Flusher).Flush()
		time.Sleep(300 * time.Millisecond)
		fmt.Fprint(w, `"late"}`)
	})
	code, out, errOut = invoke(t, []string{"--base-url", slowJSON, "--timeout", "100ms", "me"}, "")
	if code != 1 || out != "" || !strings.Contains(errOut, "deadline exceeded") {
		t.Fatalf("JSON total timeout lost: %d %q %q", code, out, errOut)
	}
}

func TestBaseURLPlaintextHTTP(t *testing.T) {
	environment(t, "mock-key")
	for _, base := range []string{"http://example.com/v2", "http://192.168.1.10:8080/v2", "ftp://example.com/v2"} {
		code, out, errOut := invoke(t, []string{"--base-url", base, "me"}, "")
		if code != 2 || out != "" || errOut == "" {
			t.Fatalf("plaintext base-url accepted: %s -> %d %q %q", base, code, out, errOut)
		}
	}
	// Loopback HTTP (httptest) keeps working; covered by every mock test,
	// asserted explicitly here for localhost naming.
	base := mock(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"userId":"local"}`)
	})
	code, out, errOut := invoke(t, []string{"--base-url", strings.Replace(base, "127.0.0.1", "localhost", 1), "me"}, "")
	if code != 0 || !strings.Contains(out, "local") || errOut != "" {
		t.Fatalf("loopback http rejected: %d %q %q", code, out, errOut)
	}
}

func TestOutputFileParentPreflight(t *testing.T) {
	var calls atomic.Int32
	base := mock(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(204) })
	missing := filepath.Join(t.TempDir(), "no-such-dir", "out.json")
	code, out, errOut := invoke(t, []string{"--base-url", base, "api", "POST", "/future", "--yes", "--data", "{}", "--file", missing}, "")
	if code != 2 || out != "" || !strings.Contains(errOut, "output directory") {
		t.Fatalf("missing output directory not preflighted: %d %q %q", code, out, errOut)
	}
	if calls.Load() != 0 {
		t.Fatalf("request sent despite unusable output path: %d calls", calls.Load())
	}
}

type brokenPipeWriter struct{}

func (brokenPipeWriter) Write([]byte) (int, error) {
	return 0, fmt.Errorf("write stdout: %w", syscall.EPIPE)
}

func TestBrokenPipeExitsQuietly(t *testing.T) {
	environment(t, "")
	var errOut bytes.Buffer
	code := cli.Execute(t.Context(), []string{"operations", "list"}, strings.NewReader(""), brokenPipeWriter{}, &errOut, "test")
	if code != 0 || errOut.Len() != 0 {
		t.Fatalf("broken pipe not quiet: code=%d err=%q", code, errOut.String())
	}
}
