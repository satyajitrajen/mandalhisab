package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"mandalhisab/internal/httpapi"
)

// Resolve routes without invoking a database or relying on fixture IDs.
func TestDocumentedRoutes(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]yaml.Node
	}
	if err = yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Paths) == 0 {
		t.Fatal("no documented operations")
	}
	web := t.TempDir()
	if err = os.WriteFile(web+"/index.html", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	mux := httpapi.NewWith(nil, httpapi.Options{WebRoot: web}).(*http.ServeMux)
	param := regexp.MustCompile(`\{[^}]+\}`)
	covered := make(map[string]bool)
	for path, ops := range spec.Paths {
		for verb := range ops {
			if verb == "parameters" {
				continue
			}
			method := strings.ToUpper(verb)
			route := "/api/v2" + path
			_, pattern := mux.Handler(httptest.NewRequest(method, param.ReplaceAllString(route, "example"), nil))
			if pattern != method+" "+route {
				t.Errorf("%s %s matched %q", method, route, pattern)
			}
			covered[method+" "+strings.TrimPrefix(path, "/")] = true
		}
	}
	rows, err := os.ReadFile("../../api/laravel-routes.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(rows), "\n") {
		if strings.HasSuffix(line, "| pending |") {
			t.Error("route without a decision:", line)
		}
		fields := strings.Split(line, "|")
		if len(fields) != 8 || !strings.Contains(fields[6], "\x60") {
			continue
		}
		target := strings.Trim(strings.TrimSpace(fields[6]), "\x60")
		if strings.HasPrefix(target, "Retired. ") || !strings.Contains(target, " ") {
			continue
		}
		if strings.HasPrefix(target, "GET /") {
			path := strings.TrimPrefix(target, "GET ")
			_, matched := mux.Handler(httptest.NewRequest("GET", param.ReplaceAllString(strings.TrimSuffix(path, "{$}"), "example"), nil))
			if matched != target {
				t.Errorf("missing web alias %s", target)
			}
		} else if !covered[target] {
			t.Errorf("inventory target %s is undocumented", target)
		}
	}
}
