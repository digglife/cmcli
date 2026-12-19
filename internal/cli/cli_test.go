package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digglife/cmcli/internal/catalog"
	"github.com/digglife/cmcli/internal/cli"
)

func environment(t *testing.T, key string) {
	t.Helper()
	for _, name := range []string{"CMAPI_CONFIG", "CMAPI_BASE_URL", "CMAPI_TIMEOUT", "CMAPI_OUTPUT", "CMAPI_ORG_ID", "CMAPI_PROJECT_ID"} {
		t.Setenv(name, "")
	}
	t.Setenv("CMAPI_API_KEY", key)
}

func mock(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	environment(t, "mock-key")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-KEY") != "mock-key" {
			t.Error("missing API-key authentication")
		}
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "cmcli/") {
			t.Error("missing CLI user agent")
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL + "/v2"
}

func invoke(t *testing.T, args []string, input string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := cli.Execute(t.Context(), args, strings.NewReader(input), &out, &errOut, "test-version")
	return code, out.String(), errOut.String()
}

func TestOfflineCommands(t *testing.T) {
	environment(t, "")
	for _, args := range [][]string{{"--help"}, {"--version"}, {"operations", "list"}, {"operations", "describe", "getMe"}, {"completion", "bash"}, {"completion", "zsh"}, {"config"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, out, errOut := invoke(t, args, "")
			if code != 0 || out == "" || errOut != "" {
				t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
			}
		})
	}
	code, out, errOut := invoke(t, []string{"operations", "list"}, "")
	if code != 0 {
		t.Fatal(errOut)
	}
	var entries []map[string]any
	if err := json.Unmarshal([]byte(out), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 188 {
		t.Fatalf("expected 188 operations, got %d", len(entries))
	}
}

func TestMeJSONAndTable(t *testing.T) {
	base := mock(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v2/me" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"userId":"user-1","name":"日本語\u001b[31m\nExample","count":9007199254740993}`)
	})
	code, out, errOut := invoke(t, []string{"--base-url", base, "me"}, "")
	if code != 0 || errOut != "" || !strings.Contains(out, "9007199254740993") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = invoke(t, []string{"--base-url", base, "me", "--output", "table"}, "")
	if code != 0 || strings.Contains(out, "\x1b") || !strings.Contains(out, `\x1b`) || !strings.Contains(out, "日本語") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestFriendlyParameters(t *testing.T) {
	base := mock(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/orgs/12/projects" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		query := r.URL.Query()
		if query.Get("q") != "日本語 & example" || strings.Join(query["projectId"], ",") != "1,2" || query.Get("page") != "2" {
			t.Errorf("unexpected query: %v", query)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"content":[],"page":{"totalPages":2}}`)
	})
	t.Setenv("CMAPI_ORG_ID", "12")
	code, out, errOut := invoke(t, []string{"--base-url", base, "projects", "list", "--q", "日本語 & example", "--project-id", "1", "--project-id", "2", "--page", "2"}, "")
	if code != 0 || errOut != "" || !strings.Contains(out, `"content"`) {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestAllPages(t *testing.T) {
	var calls atomic.Int32
	base := mock(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		page := r.URL.Query().Get("page")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"content":[{"id":%s}],"page":{"number":%s,"totalPages":3}}`, page, page)
	})
	code, out, errOut := invoke(t, []string{"--base-url", base, "orgs", "list", "--all"}, "")
	if code != 0 || calls.Load() != 3 || !strings.Contains(out, `"pagesFetched": 3`) {
		t.Fatalf("code=%d calls=%d out=%q err=%q", code, calls.Load(), out, errOut)
	}
	calls.Store(0)
	code, out, errOut = invoke(t, []string{"--base-url", base, "orgs", "list", "--all", "--max-pages", "2"}, "")
	if code != 1 || out != "" || calls.Load() != 1 || !strings.Contains(errOut, "max-pages") {
		t.Fatalf("unexpected cap behavior: %d %q %q", code, out, errOut)
	}
	calls.Store(0)
	code, out, errOut = invoke(t, []string{"--base-url", base, "orgs", "list", "--all", "--page", "2"}, "")
	if code != 0 || calls.Load() != 2 || !strings.Contains(out, `"pagesFetched": 2`) {
		t.Fatalf("unexpected starting page: %d %q %q", code, out, errOut)
	}
}

func TestAllPagesFailureWritesNothing(t *testing.T) {
	base := mock(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"content":[{"id":1}],"page":{"totalPages":2}}`)
	})
	file := filepath.Join(t.TempDir(), "output.json")
	code, out, errOut := invoke(t, []string{"--base-url", base, "orgs", "list", "--all", "--file", file}, "")
	if code != 1 || out != "" || !strings.Contains(errOut, "500") {
		t.Fatalf("unexpected failure: %d %q %q", code, out, errOut)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("partial output file created")
	}
}

func TestCallWriteWithStdin(t *testing.T) {
	var calls atomic.Int32
	base := mock(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "PUT" || r.URL.Path != "/v2/orgs/1/projects/2/name" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if payload["name"] != "Renamed" {
			t.Errorf("unexpected payload: %v", payload)
		}
		w.WriteHeader(204)
	})
	args := []string{"--base-url", base, "call", "updateProjectName", "--path", "organizationId=1", "--path", "projectId=2", "--data", "@-"}
	code, out, errOut := invoke(t, args, `{"name":"Renamed"}`)
	if code != 2 || calls.Load() != 0 || out != "" || !strings.Contains(errOut, "--yes") {
		t.Fatalf("write was not blocked: %d %q %q", code, out, errOut)
	}
	code, out, errOut = invoke(t, append(args, "--yes"), `{"name":"Renamed"}`)
	if code != 0 || calls.Load() != 1 || out != "" || errOut != "" {
		t.Fatalf("write failed: %d %q %q", code, out, errOut)
	}
}

func TestRawRequestsAndEscaping(t *testing.T) {
	base := mock(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/future" || r.URL.Query().Get("embedded") != "one" || strings.Join(r.URL.Query()["item"], ",") != "one & two,three" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true}`)
	})
	code, out, errOut := invoke(t, []string{"--base-url", base, "api", "GET", "/future?embedded=one", "--query", "item=one & two", "--query", "item=three"}, "")
	if code != 0 || !strings.Contains(out, `"ok": true`) || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	escaped := mock(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/v2/orgs/1/invoices/a%2Fb%3Fc/download" {
			t.Errorf("path parameter not escaped: %s", r.URL.EscapedPath())
		}
		w.Header().Set("Content-Type", "application/pdf")
		fmt.Fprint(w, "pdf")
	})
	code, out, errOut = invoke(t, []string{"--base-url", escaped, "call", "downloadInvoice", "--path", "organizationId=1", "--path", "invoiceId=a/b?c", "--file", "-"}, "")
	if code != 0 || out != "pdf" || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestDownloads(t *testing.T) {
	base := mock(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		fmt.Fprint(w, "%PDF-1.7\nexample")
	})
	file := filepath.Join(t.TempDir(), "invoice.pdf")
	args := []string{"--base-url", base, "invoices", "download", "--org", "1", "--invoice", "inv-1", "--file", file}
	code, out, errOut := invoke(t, args, "")
	if code != 0 || out != "" || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "%PDF-1.7\nexample" {
		t.Fatalf("corrupt download: %q", data)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("unsafe permissions: %v", info.Mode())
	}
	code, out, errOut = invoke(t, args, "")
	if code != 2 || !strings.Contains(errOut, "already exists") {
		t.Fatalf("existing file not protected: %d %q %q", code, out, errOut)
	}
	code, out, errOut = invoke(t, []string{"--base-url", base, "api", "GET", "/binary"}, "")
	if code != 2 || out != "" || !strings.Contains(errOut, "non-JSON") {
		t.Fatalf("binary leaked to terminal: %d %q %q", code, out, errOut)
	}
	code, out, errOut = invoke(t, []string{"--base-url", base, "api", "GET", "/binary", "--output", "raw"}, "")
	if code != 0 || out != "%PDF-1.7\nexample" {
		t.Fatalf("raw download failed: %d %q %q", code, out, errOut)
	}
}

func TestPermissionAndHTTPExitCodes(t *testing.T) {
	for _, tt := range []struct{ status, exit int }{{400, 1}, {401, 3}, {403, 3}, {404, 4}, {429, 5}, {500, 1}} {
		t.Run(fmt.Sprint(tt.status), func(t *testing.T) {
			var calls atomic.Int32
			base := mock(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(tt.status)
				fmt.Fprint(w, `{"detail":"mock-key sensitive data"}`)
			})
			code, out, errOut := invoke(t, []string{"--base-url", base, "me"}, "")
			if code != tt.exit || out != "" || calls.Load() != 1 || strings.Contains(errOut, "mock-key") || strings.Contains(errOut, "sensitive data") {
				t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
			}
		})
	}
}

func TestValidationSendsNoRequests(t *testing.T) {
	var calls atomic.Int32
	base := mock(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(204) })
	tests := [][]string{
		{"me", "extra"}, {"not-a-command"}, {"me", "--not-a-flag"},
		{"call", "unknownOperation"}, {"projects", "list"},
		{"projects", "get", "--org", "abc", "--project", "1"},
		{"orgs", "list", "--page", "0"}, {"orgs", "list", "--page", "abc"},
		{"orgs", "list", "--size", "-1"}, {"orgs", "list", "--query", "unknown=x"},
		{"orgs", "list", "--query", "broken"}, {"orgs", "list", "--name", "one", "--query", "name=two"},
		{"orgs", "list", "--query", "page=1", "--query", "page=2"},
		{"me", "--all"}, {"me", "--max-pages", "0"},
		{"me", "--data", "{}"}, {"me", "--timeout", "0s"}, {"me", "--output", "invalid"},
		{"api", "POST", "/future"}, {"api", "INVALID", "/future"},
		{"api", "GET", "https://example.invalid/me"}, {"api", "GET", "//example.invalid/me"},
		{"api", "GET", "/../me"}, {"api", "GET", "/%2e%2e/me"}, {"api", "GET", "/me#fragment"},
		{"api", "POST", "/future", "--yes", "--data", "not-json"},
		{"api", "POST", "/future", "--yes", "--data", "{}", "--content-type", "not a media type"},
		{"call", "getOrganization", "--path", "organizationId=1", "--path", "bad=2"},
		{"call", "getOrganization", "--path", "organizationId=1", "--path", "organizationId=2"},
		{"invoices", "download", "--org", "1", "--invoice", "i"},
	}
	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, out, errOut := invoke(t, append([]string{"--base-url", base}, args...), "")
			if code != 2 || out != "" || errOut == "" {
				t.Fatalf("expected usage error: %d %q %q", code, out, errOut)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid requests were sent: %d", calls.Load())
	}
}

func TestConfigPrecedenceAndSecrets(t *testing.T) {
	environment(t, "mock-key")
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("base-url: https://config.example/v2\norg: '1'\noutput: table\napi-key: never-use-this-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CMAPI_ORG_ID", "2")
	code, out, errOut := invoke(t, []string{"--config", path, "config", "--org", "3"}, "")
	if code != 0 || errOut != "" || !strings.Contains(out, `"org": "3"`) || !strings.Contains(out, "config.example") || strings.Contains(out, "mock-key") || strings.Contains(out, "never-use-this-key") {
		t.Fatalf("bad config: %d %q %q", code, out, errOut)
	}
	code, out, errOut = invoke(t, []string{"--config", path, "config"}, "")
	if code != 0 || !strings.Contains(out, `"org": "2"`) {
		t.Fatalf("env precedence failed: %d %q %q", code, out, errOut)
	}
	t.Setenv("CMAPI_ORG_ID", "")
	code, out, errOut = invoke(t, []string{"--config", path, "config"}, "")
	if code != 0 || !strings.Contains(out, `"org": "1"`) {
		t.Fatalf("file precedence failed: %d %q %q", code, out, errOut)
	}
}

func TestNoAPIKeyAndRedaction(t *testing.T) {
	environment(t, "")
	code, out, errOut := invoke(t, []string{"me"}, "")
	if code != 2 || out != "" || !strings.Contains(errOut, "CMAPI_API_KEY") {
		t.Fatalf("unexpected missing-key behavior: %d %q %q", code, out, errOut)
	}
	t.Setenv("CMAPI_API_KEY", "secret-operation-name")
	code, out, errOut = invoke(t, []string{"call", "secret-operation-name"}, "")
	if code != 2 || strings.Contains(errOut, "secret-operation-name") || !strings.Contains(errOut, "[REDACTED]") {
		t.Fatalf("key exposed in diagnostics: %d %q %q", code, out, errOut)
	}
}

func TestRedirectProtection(t *testing.T) {
	var leaked atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Store(true) }))
	defer target.Close()
	base := mock(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, http.StatusFound) })
	code, out, errOut := invoke(t, []string{"--base-url", base, "me"}, "")
	if code != 1 || out != "" || leaked.Load() || !strings.Contains(errOut, "cross-origin") {
		t.Fatalf("unsafe redirect: %d %q %q", code, out, errOut)
	}
}

func TestCancellation(t *testing.T) {
	base := mock(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	var out, errOut bytes.Buffer
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	code := cli.Execute(ctx, []string{"--base-url", base, "me"}, strings.NewReader(""), &out, &errOut, "test")
	if code != 130 || out.Len() != 0 {
		t.Fatalf("unexpected cancellation status: %d %q", code, errOut.String())
	}
	code, text, errText := invoke(t, []string{"--base-url", base, "me", "--timeout", "20ms"}, "")
	if code != 1 || text != "" || !strings.Contains(errText, "deadline exceeded") {
		t.Fatalf("timeout ignored: %d %q %q", code, text, errText)
	}
}

func TestAll188OperationsDispatch(t *testing.T) {
	operations, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	var expected atomic.Value
	base := mock(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		want := expected.Load().([2]string)
		if r.Method != want[0] || r.URL.Path != want[1] {
			t.Errorf("unexpected operation request: %s %s; want %s %s", r.Method, r.URL.Path, want[0], want[1])
		}
		w.WriteHeader(204)
	})
	for _, op := range operations {
		t.Run(op.ID, func(t *testing.T) {
			expectedMethod, expectedPath := op.Method, "/v2"+op.Path
			args := []string{"--base-url", base, "call", op.ID, "--yes"}
			for _, p := range op.Parameters {
				if !p.Required {
					continue
				}
				value := "example"
				if p.Type == "integer" || p.Type == "number" {
					value = "1"
				}
				if p.Type == "boolean" {
					value = "true"
				}
				if len(p.Enum) > 0 {
					value = p.Enum[0]
				}
				flag := "--query"
				if p.In == "path" {
					flag = "--path"
					expectedPath = strings.ReplaceAll(expectedPath, "{"+p.Name+"}", value)
				}
				args = append(args, flag, p.Name+"="+value)
			}
			if op.Body != nil && op.Body.Required {
				args = append(args, "--data", "{}")
			}
			expected.Store([2]string{expectedMethod, expectedPath})
			code, out, errOut := invoke(t, args, "")
			if code != 0 || out != "" || errOut != "" {
				t.Fatalf("operation dispatch failed: %d %q %q", code, out, errOut)
			}
		})
	}
	if requests.Load() != 188 {
		t.Fatalf("only dispatched %d operations", requests.Load())
	}
}
