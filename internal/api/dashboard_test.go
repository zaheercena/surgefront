package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDashboardServesFilesAndRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("overview"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "domains"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "domains", "index.html"), []byte("domains"), 0o644); err != nil {
		t.Fatal(err)
	}
	dash, err := NewDashboard(dir)
	if err != nil {
		t.Fatal(err)
	}
	handler := Dispatch(http.NotFoundHandler(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "proxied", http.StatusTeapot)
	}), dash)
	index := httptest.NewRecorder()
	handler.ServeHTTP(index, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if index.Code != http.StatusOK || index.Body.String() != "overview" {
		t.Fatalf("index = %d %s", index.Code, index.Body.String())
	}
	page := httptest.NewRecorder()
	handler.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/dashboard/domains/", nil))
	if page.Code != http.StatusOK || page.Body.String() != "domains" {
		t.Fatalf("domains = %d %s", page.Code, page.Body.String())
	}
	if page.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("dashboard missed frame protection")
	}
	escape := httptest.NewRecorder()
	handler.ServeHTTP(escape, httptest.NewRequest(http.MethodGet, "/dashboard/../secret", nil))
	if escape.Code != http.StatusNotFound {
		t.Fatalf("traversal = %d", escape.Code)
	}
	proxy := httptest.NewRecorder()
	handler.ServeHTTP(proxy, httptest.NewRequest(http.MethodGet, "/checkout", nil))
	if proxy.Code != http.StatusTeapot {
		t.Fatalf("proxy = %d", proxy.Code)
	}
}
