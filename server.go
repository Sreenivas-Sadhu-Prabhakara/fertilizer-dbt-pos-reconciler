package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"

	"github.com/sreenivas-sadhu-prabhakara/fertilizer-dbt-pos-reconciler/internal/recon"
)

// maxBodyBytes caps every request body. A month of PoS sales for a village
// dealer is a few hundred lines; a busy one a few thousand. 8 MiB is well past
// both.
const maxBodyBytes = 8 << 20

// Server wires the local web interface and the JSON API over one Store. The
// interface is served from the binary and talks to /api on the same loopback
// address; nothing leaves the machine.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux()}
	s.mux.Handle("GET /", http.FileServerFS(ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/reconcile", s.handleReconcile)
	s.mux.HandleFunc("GET /api/register.csv", s.export("stock-register.csv", func(w io.Writer, b *recon.Book, r recon.Result) error {
		return recon.WriteRegisterCSV(w, b, r)
	}))
	s.mux.HandleFunc("GET /api/reconciliation.csv", s.export("reconciliation.csv", func(w io.Writer, _ *recon.Book, r recon.Result) error {
		return recon.WriteReconciliationCSV(w, r)
	}))
	s.mux.HandleFunc("GET /api/exceptions.csv", s.export("exceptions.csv", func(w io.Writer, _ *recon.Book, r recon.Result) error {
		return recon.WriteExceptionsCSV(w, r)
	}))
	s.mux.HandleFunc("POST /api/import", s.handleImport)
	s.mux.HandleFunc("POST /api/clear", s.handleClear)
	s.mux.HandleFunc("POST /api/example", s.handleExample)
	s.mux.HandleFunc("PUT /api/settings", s.handleSettings)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	// A write from another origin (a page open in another tab) is refused:
	// the interface only ever calls its own address.
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			writeError(w, http.StatusForbidden, errors.New("requests from another site are refused"))
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// ---------- reads ----------

type stateResponse struct {
	DataFile    string          `json:"dataFile"`
	Dealer      recon.Dealer    `json:"dealer"`
	From        string          `json:"from"`
	To          string          `json:"to"`
	Params      recon.Params    `json:"params"`
	Products    []recon.Product `json:"products"`
	ProductsCSV string          `json:"productsCsv"`
	OFormsCSV   string          `json:"oformsCsv"`
	Rows        map[string]int  `json:"rows"`
}

func (s *Server) state() stateResponse {
	var out stateResponse
	s.store.Read(func(b *recon.Book) {
		var products, forms bytes.Buffer
		_ = recon.WriteProducts(&products, b.Products)
		_ = recon.WriteOForms(&forms, b.OForms)
		out = stateResponse{
			DataFile: s.store.Path(), Dealer: b.Dealer, From: b.From, To: b.To, Params: b.Params,
			Products:    append([]recon.Product{}, b.Products...),
			ProductsCSV: products.String(), OFormsCSV: forms.String(),
			Rows: map[string]int{
				recon.KindOpening: len(b.Opening), recon.KindReceipts: len(b.Receipts), recon.KindSales: len(b.Sales),
				recon.KindPhysical: len(b.Physical), recon.KindPosStock: len(b.PosStock),
			},
		}
	})
	return out
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.state())
}

func (s *Server) handleReconcile(w http.ResponseWriter, r *http.Request) {
	var res recon.Result
	s.store.Read(func(b *recon.Book) { res = recon.Reconcile(b) })
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) export(name string, write func(io.Writer, *recon.Book, recon.Result) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		var err error
		s.store.Read(func(b *recon.Book) { err = write(&buf, b, recon.Reconcile(b)) })
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		_, _ = w.Write(buf.Bytes())
	}
}

// ---------- writes ----------

type importResponse struct {
	Kind     string   `json:"kind"`
	Mode     string   `json:"mode"`
	Rows     int      `json:"rows"`
	Total    int      `json:"total"`
	Warnings []string `json:"warnings"`
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	kind := strings.ToLower(strings.TrimSpace(query.Get("kind")))
	mode := strings.ToLower(strings.TrimSpace(query.Get("mode")))
	if mode == "" {
		mode = "replace"
	}
	if mode != "replace" && mode != "append" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("mode %q is not replace or append", mode))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Errorf("that file is too large to import: %w", err))
		return
	}
	out := importResponse{Kind: kind, Mode: mode}
	if err := s.store.Write(func(b *recon.Book) error {
		got, err := recon.Import(b, kind, bytes.NewReader(body))
		if err != nil {
			return err
		}
		if got.Rows == 0 {
			if len(got.Warnings) == 0 {
				return errors.New("the file has a header row and nothing under it")
			}
			return fmt.Errorf("no usable rows: %s", strings.Join(got.Warnings[:min(5, len(got.Warnings))], "; "))
		}
		b.Apply(got, mode == "append")
		out.Rows, out.Warnings = got.Rows, got.Warnings
		out.Total = rowsOf(b, kind)
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func rowsOf(b *recon.Book, kind string) int {
	switch kind {
	case recon.KindOpening:
		return len(b.Opening)
	case recon.KindReceipts:
		return len(b.Receipts)
	case recon.KindSales:
		return len(b.Sales)
	case recon.KindPhysical:
		return len(b.Physical)
	case recon.KindPosStock:
		return len(b.PosStock)
	}
	return 0
}

func (s *Server) handleClear(w http.ResponseWriter, r *http.Request) {
	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	if err := s.store.Write(func(b *recon.Book) error {
		switch kind {
		case "all":
			b.Opening, b.Receipts, b.Sales, b.Physical, b.PosStock = nil, nil, nil, nil, nil
		case recon.KindOpening:
			b.Opening = nil
		case recon.KindReceipts:
			b.Receipts = nil
		case recon.KindSales:
			b.Sales = nil
		case recon.KindPhysical:
			b.Physical = nil
		case recon.KindPosStock:
			b.PosStock = nil
		default:
			return fmt.Errorf("%q is not something that can be cleared", kind)
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.state())
}

func (s *Server) handleExample(w http.ResponseWriter, r *http.Request) {
	example, err := recon.Example()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.store.Replace(example); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, s.state())
}

type settingsRequest struct {
	Dealer      *recon.Dealer `json:"dealer"`
	From        *string       `json:"from"`
	To          *string       `json:"to"`
	Params      *recon.Params `json:"params"`
	ProductsCSV *string       `json:"productsCsv"`
	OFormsCSV   *string       `json:"oformsCsv"`
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsRequest
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("could not read the request: %w", err))
		return
	}
	if err := s.store.Write(func(b *recon.Book) error {
		if in.Dealer != nil {
			b.Dealer = *in.Dealer
		}
		if in.From != nil || in.To != nil {
			from, to := b.From, b.To
			if in.From != nil {
				from = *in.From
			}
			if in.To != nil {
				to = *in.To
			}
			f, t, err := recon.ValidatePeriod(from, to)
			if err != nil {
				return err
			}
			b.From, b.To = f, t
		}
		if in.Params != nil {
			if in.Params.MaxBagsPerSale < 0 || in.Params.ToleranceKg < 0 {
				return errors.New("the bags-per-sale limit and the tolerance cannot be negative")
			}
			b.Params = *in.Params
		}
		if in.ProductsCSV != nil {
			products, err := recon.ReadProducts(strings.NewReader(*in.ProductsCSV))
			if err != nil {
				return fmt.Errorf("products: %w", err)
			}
			b.Products = products
		}
		if in.OFormsCSV != nil {
			forms := []recon.OForm{}
			if strings.TrimSpace(*in.OFormsCSV) != "" {
				var err error
				if forms, err = recon.ReadOForms(b, strings.NewReader(*in.OFormsCSV)); err != nil {
					return fmt.Errorf("certificates of source: %w", err)
				}
			}
			b.OForms = forms
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.state())
}

// ---------- plumbing ----------

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
