package theme

import (
	"net/http"
	"path/filepath"
	"testing"

	"dashboard/internal/store"
	"dashboard/internal/testutil"
)

func newFixture(t *testing.T) (a, b http.Handler) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	mux := http.NewServeMux()
	New(db).Register(mux, testutil.Authed)
	return testutil.AsUser(mux, testutil.AddUser(t, db, "sub-a", "a@example.com")),
		testutil.AsUser(mux, testutil.AddUser(t, db, "sub-b", "b@example.com"))
}

const light = `{"mode":"light","hue":215,"accent":"#2f6fde","background":"plain","contrast":30}`

func TestThemeIsNullUntilSavedAndKeptPerAccount(t *testing.T) {
	a, b := newFixture(t)
	if got := testutil.Body(t, a, "GET", "/api/theme", "", http.StatusOK); got != "null" {
		t.Fatalf("unsaved theme = %q, want null", got)
	}
	testutil.Expect(t, testutil.Do(a, "PUT", "/api/theme", light), http.StatusNoContent)
	if got := testutil.Body(t, a, "GET", "/api/theme", "", http.StatusOK); got != light {
		t.Fatalf("theme = %q, want %q", got, light)
	}
	if got := testutil.Body(t, b, "GET", "/api/theme", "", http.StatusOK); got != "null" {
		t.Fatalf("other account's theme = %q, want null", got)
	}
	dark := `{"mode":"dark","hue":0,"accent":"#000000","background":"sky","contrast":0}`
	testutil.Expect(t, testutil.Do(a, "PUT", "/api/theme", dark), http.StatusNoContent)
	if got := testutil.Body(t, a, "GET", "/api/theme", "", http.StatusOK); got != dark {
		t.Fatalf("replaced theme = %q, want %q", got, dark)
	}
}

func TestThemeRejectsInvalidBodies(t *testing.T) {
	a, _ := newFixture(t)
	for _, body := range []string{
		``,
		`null`,
		`{"mode":"light","hue":215,"accent":"#2f6fde","background":"plain"}`,
		`{"mode":"dim","hue":215,"accent":"#2f6fde","background":"plain","contrast":0}`,
		`{"mode":"light","hue":360,"accent":"#2f6fde","background":"plain","contrast":0}`,
		`{"mode":"light","hue":-1,"accent":"#2f6fde","background":"plain","contrast":0}`,
		`{"mode":"light","hue":215,"accent":"#2F6FDE","background":"plain","contrast":0}`,
		`{"mode":"light","hue":215,"accent":"red","background":"plain","contrast":0}`,
		`{"mode":"light","hue":215,"accent":"#2f6fde","background":"stars","contrast":0}`,
		`{"mode":"light","hue":215,"accent":"#2f6fde","background":"plain","contrast":101}`,
		`{"mode":"light","hue":21.5,"accent":"#2f6fde","background":"plain","contrast":0}`,
		`{"mode":"light","hue":215,"accent":"#2f6fde","background":"plain","contrast":0,"font":"x"}`,
		light + light,
	} {
		testutil.Expect(t, testutil.Do(a, "PUT", "/api/theme", body), http.StatusBadRequest)
	}
	if got := testutil.Body(t, a, "GET", "/api/theme", "", http.StatusOK); got != "null" {
		t.Fatalf("theme after rejected writes = %q, want null", got)
	}
}
