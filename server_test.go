package main

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sreenivas-sadhu-prabhakara/fertilizer-dbt-pos-reconciler/internal/recon"
)

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		t.Fatal(err)
	}
	return NewServer(store, ui), path
}

func do(t *testing.T, s *Server, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return out
}

func TestServesInterface(t *testing.T) {
	s, _ := newTestServer(t)
	rec := do(t, s, "GET", "/", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<title>Fertilizer DBT PoS Reconciler") {
		t.Fatalf("index: %d", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing nosniff header")
	}
	for _, asset := range []string{"/assets/app.js", "/assets/app.css", "/assets/style.css", "/assets/ui.js"} {
		if rec := do(t, s, "GET", asset, ""); rec.Code != 200 {
			t.Errorf("%s: %d", asset, rec.Code)
		}
	}
}

func TestImportReconcileAndPersist(t *testing.T) {
	s, path := newTestServer(t)
	rec := do(t, s, "POST", "/api/import?kind=opening", "product,batch,quantity\nUrea,U1,10\n")
	if rec.Code != 200 {
		t.Fatalf("opening: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(t, s, "POST", "/api/import?kind=sales", "date,txn,product,quantity\n2026-11-02,S1,Urea,12\n2026-11-03,S2,Gypsum,1\n")
	got := decode[importResponse](t, rec)
	if rec.Code != 200 || got.Rows != 1 || len(got.Warnings) != 1 || got.Total != 1 {
		t.Fatalf("sales: %d %+v", rec.Code, got)
	}
	res := decode[recon.Result](t, do(t, s, "GET", "/api/reconcile", ""))
	if len(res.Products) != 1 || res.Products[0].ClosingKg != -90 || res.Counts[recon.High] == 0 {
		t.Fatalf("reconcile: %+v", res.Products)
	}

	// The file on disk reopens to the same book.
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	store.Read(func(b *recon.Book) {
		if len(b.Opening) != 1 || len(b.Sales) != 1 {
			t.Errorf("reopened book: %d opening, %d sales", len(b.Opening), len(b.Sales))
		}
	})
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("data file should be owner-only: %v %v", info.Mode(), err)
	}

	// Append adds, replace swaps.
	do(t, s, "POST", "/api/import?kind=sales&mode=append", "date,product,quantity\n2026-11-04,Urea,1\n")
	if st := decode[stateResponse](t, do(t, s, "GET", "/api/state", "")); st.Rows["sales"] != 2 {
		t.Errorf("after append: %v", st.Rows)
	}
	do(t, s, "POST", "/api/import?kind=sales", "date,product,quantity\n2026-11-04,Urea,1\n")
	if st := decode[stateResponse](t, do(t, s, "GET", "/api/state", "")); st.Rows["sales"] != 1 {
		t.Errorf("after replace: %v", st.Rows)
	}
}

func TestImportRefusals(t *testing.T) {
	s, path := newTestServer(t)
	for _, c := range []struct{ target, body string }{
		{"/api/import?kind=sales", "product,quantity\nUrea,1\n"},                   // no date column
		{"/api/import?kind=sales", "date,product,quantity\n2026-11-01,Gypsum,1\n"}, // nothing usable
		{"/api/import?kind=sales", "date,product,quantity\n"},                      // header only
		{"/api/import?kind=bills", "a\n1\n"},                                       // unknown kind
		{"/api/import?kind=sales&mode=merge", "date,product,quantity\n2026-11-01,Urea,1\n"},
	} {
		if rec := do(t, s, "POST", c.target, c.body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s %q: %d, want 400", c.target, c.body, rec.Code)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("refused imports should not have written a data file")
	}
}

func TestCrossOriginWriteRefused(t *testing.T) {
	s, _ := newTestServer(t)
	req := httptest.NewRequest("POST", "/api/example", nil)
	req.Header.Set("Origin", "http://evil.example")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin write: %d", rec.Code)
	}
	req = httptest.NewRequest("POST", "/api/example", nil)
	req.Header.Set("Origin", "http://"+req.Host)
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("same-origin write: %d", rec.Code)
	}
}

func TestExampleExportsAndClear(t *testing.T) {
	s, _ := newTestServer(t)
	if rec := do(t, s, "POST", "/api/example", ""); rec.Code != 200 {
		t.Fatalf("example: %d", rec.Code)
	}
	for _, c := range []struct{ path, want string }{
		{"/api/register.csv", "UREA,period total,5400,27000,,17865,,14535,323 bags"},
		{"/api/reconciliation.csv", "MOP,all,"},
		{"/api/exceptions.csv", "REGISTER_POS_GAP"},
	} {
		rec := do(t, s, "GET", c.path, "")
		if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/csv") || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s: %d %q", c.path, rec.Code, rec.Body.String())
		}
	}
	st := decode[stateResponse](t, do(t, s, "POST", "/api/clear?kind=sales", ""))
	if st.Rows["sales"] != 0 || st.Rows["receipts"] == 0 {
		t.Errorf("clear sales: %v", st.Rows)
	}
	st = decode[stateResponse](t, do(t, s, "POST", "/api/clear?kind=all", ""))
	for k, n := range st.Rows {
		if n != 0 {
			t.Errorf("clear all left %d %s", n, k)
		}
	}
	if len(st.Products) == 0 || st.Dealer.Name == "" {
		t.Error("clearing rows should keep products and settings")
	}
	if rec := do(t, s, "POST", "/api/clear?kind=everything", ""); rec.Code != 400 {
		t.Errorf("unknown clear: %d", rec.Code)
	}
}

func TestSettings(t *testing.T) {
	s, _ := newTestServer(t)
	rec := do(t, s, "PUT", "/api/settings", `{"dealer":{"name":"Shop","authorisation":"A-1","place":"Village"},"from":"01-11-2026","to":"2026-11-30","params":{"maxBagsPerSale":40,"toleranceKg":0},"productsCsv":"code,name,bag kg,aliases\nUREA,Urea,45,neem urea\nZINC,Zinc sulphate,25,","oformsCsv":"supplier,products\nDepot,urea\n"}`)
	if rec.Code != 200 {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body.String())
	}
	st := decode[stateResponse](t, rec)
	if st.From != "2026-11-01" || st.Params.MaxBagsPerSale != 40 || len(st.Products) != 2 || !strings.Contains(st.OFormsCSV, "Depot,UREA") {
		t.Errorf("state = %+v", st)
	}
	for _, body := range []string{
		`{"from":"2026-11-30","to":"2026-11-01"}`,
		`{"params":{"maxBagsPerSale":-1,"toleranceKg":0}}`,
		`{"productsCsv":"code,name\nA,x\nB,x\n"}`,
		`{"oformsCsv":"supplier,products\nDepot,Gypsum\n"}`,
		`{"surprise":true}`,
		`not json`,
	} {
		if rec := do(t, s, "PUT", "/api/settings", body); rec.Code != 400 {
			t.Errorf("%s: %d, want 400", body, rec.Code)
		}
	}
	// A refused edit changed nothing.
	if st := decode[stateResponse](t, do(t, s, "GET", "/api/state", "")); st.To != "2026-11-30" || len(st.Products) != 2 {
		t.Errorf("a refused edit leaked: %+v", st)
	}
	// Clearing the period and the certificates.
	st = decode[stateResponse](t, do(t, s, "PUT", "/api/settings", `{"from":"","to":"","oformsCsv":""}`))
	if st.From != "" || strings.Count(st.OFormsCSV, "\n") != 1 {
		t.Errorf("clearing: %+v", st)
	}
}
