package main

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"dashboard/internal/testutil"
)

func TestOversizedTodoWritesPreserveExistingData(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	testutil.Expect(t, testutil.Do(h, http.MethodPost, "/api/todos", `{"title":"keep"}`), http.StatusCreated)
	oversized := `{"title":"` + strings.Repeat("x", maxTodoBody) + `"}`
	for _, request := range []struct{ method, target string }{
		{http.MethodPost, "/api/todos"},
		{http.MethodPatch, "/api/todos/1"},
	} {
		t.Run(request.method, func(t *testing.T) {
			testutil.Expect(t, testutil.Do(h, request.method, request.target, oversized), http.StatusBadRequest)
			got := testutil.Body(t, h, http.MethodGet, "/api/todos", "", http.StatusOK)
			if got != `[{"id":1,"title":"keep","done":false}]` {
				t.Fatalf("oversized write changed todos: %s", got)
			}
		})
	}
}
