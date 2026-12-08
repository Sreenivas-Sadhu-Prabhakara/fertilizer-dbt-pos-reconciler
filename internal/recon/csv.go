package recon

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Kinds of file the tool imports.
const (
	KindOpening  = "opening"
	KindReceipts = "receipts"
	KindSales    = "sales"
	KindPhysical = "physical"
	KindPosStock = "posstock"
)

// Kinds lists the import kinds in the order the interface offers them.
func Kinds() []string {
	return []string{KindOpening, KindReceipts, KindSales, KindPosStock, KindPhysical}
}

// columns maps a field to the header spellings accepted for it. Exports from
// PoS software, the iFMS reports and a dealer's own spreadsheet all name things
// differently; these are the common ones.
var columns = map[string][]string{
	"date":     {"date", "txn date", "transaction date", "sale date", "receipt date", "invoice date", "challan date"},
	"product":  {"product", "product name", "fertilizer", "fertiliser", "item", "material"},
	"batch":    {"batch", "batch no", "batch number", "lot", "lot no"},
	"quantity": {"quantity", "qty", "quantity sold", "quantity received", "count"},
	"unit":     {"unit", "uom", "units"},
	"supplier": {"supplier", "wholesaler", "company", "source", "from", "manufacturer"},
	"document": {"document", "invoice", "invoice no", "challan", "challan no", "doc no", "reference"},
	"posack":   {"pos ack", "pos_ack", "acknowledged", "ack", "acknowledged on pos", "received on pos"},
	"txn":      {"txn", "txn id", "transaction id", "transaction no", "receipt no", "bill no", "sale id"},
	"opening":  {"opening", "opening stock", "opening qty"},
	"closing":  {"closing", "closing stock", "closing qty", "stock"},
	"code":     {"code", "product code"},
	"name":     {"name"},
	"bagkg":    {"bag kg", "bag_kg", "bag weight", "bag weight kg", "kg per bag"},
	"aliases":  {"aliases", "also called", "pos names"},
	"products": {"products"},
	"validto":  {"valid to", "valid_to", "valid until", "validity"},
}

func headerKey(h string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\uFEFF"))) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

type table struct {
	index map[string]int
	rows  [][]string
	lines []int
}

func (t table) get(row []string, field string) string {
	i, ok := t.index[field]
	if !ok || i >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[i])
}

func (t table) has(field string) bool { _, ok := t.index[field]; return ok }

// readTable reads a CSV with a header row and maps the header onto fields. It
// fails only if the file is not CSV or a required column is missing; a bad
// data row is the caller's to warn about.
func readTable(r io.Reader, required ...string) (table, error) {
	reader := csv.NewReader(r)
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = true
	header, err := reader.Read()
	if errors.Is(err, io.EOF) {
		return table{}, errors.New("the file is empty")
	}
	if err != nil {
		return table{}, fmt.Errorf("could not read the header row: %w", err)
	}
	t := table{index: map[string]int{}}
	for i, h := range header {
		key := headerKey(h)
		for field, names := range columns {
			for _, n := range names {
				if headerKey(n) == key {
					if _, dup := t.index[field]; !dup {
						t.index[field] = i
					}
				}
			}
		}
	}
	var missing []string
	for _, f := range required {
		if !t.has(f) {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		return table{}, fmt.Errorf("the header row has no %s column (it has: %s)", strings.Join(missing, ", "), strings.Join(header, ", "))
	}
	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return table{}, fmt.Errorf("the file is not valid CSV: %w", err)
		}
		blank := true
		for _, c := range row {
			if strings.TrimSpace(c) != "" {
				blank = false
				break
			}
		}
		if blank {
			continue
		}
		line, _ := reader.FieldPos(0)
		t.rows = append(t.rows, row)
		t.lines = append(t.lines, line)
	}
	return t, nil
}

// Imported is the result of reading one file: the rows that were good and a
// warning naming the line of every row that was not.
type Imported struct {
	Kind     string     `json:"kind"`
	Opening  []Opening  `json:"opening,omitempty"`
	Receipts []Receipt  `json:"receipts,omitempty"`
	Sales    []Sale     `json:"sales,omitempty"`
	Physical []Opening  `json:"physical,omitempty"`
	PosStock []PosStock `json:"posStock,omitempty"`
	Rows     int        `json:"rows"`
	Warnings []string   `json:"warnings"`
}

// Import reads a file of the given kind against the book's product list. It
// does not change the book.
func Import(b *Book, kind string, r io.Reader) (Imported, error) {
	out := Imported{Kind: kind, Warnings: []string{}}
	var t table
	var err error
	switch kind {
	case KindOpening, KindPhysical:
		t, err = readTable(r, "product", "quantity")
	case KindReceipts:
		t, err = readTable(r, "date", "product", "quantity")
	case KindSales:
		t, err = readTable(r, "date", "product", "quantity")
	case KindPosStock:
		t, err = readTable(r, "product")
		if err == nil && !t.has("opening") && !t.has("closing") {
			err = errors.New("a PoS stock file needs an opening column, a closing column, or both")
		}
	default:
		return out, fmt.Errorf("%q is not a kind of file this tool imports", kind)
	}
	if err != nil {
		return out, err
	}

	warn := func(line int, format string, args ...any) {
		out.Warnings = append(out.Warnings, fmt.Sprintf("line %d: ", line)+fmt.Sprintf(format, args...))
	}
	seenStock := map[string]bool{}

	for i, row := range t.rows {
		line := t.lines[i]
		name := t.get(row, "product")
		product, ok := b.Resolve(name)
		if !ok {
			warn(line, "product %q is not on your product list; add it (or the name as an alias) under Products and import again", name)
			continue
		}
		unit, err := ParseUnit(t.get(row, "unit"))
		if err != nil {
			warn(line, "%v", err)
			continue
		}
		qty := func(field string) (int64, bool) {
			kg, err := ParseKg(t.get(row, field), unit, product.BagKg)
			if err != nil {
				warn(line, "%s: %v", product.Code, err)
				return 0, false
			}
			return kg, true
		}
		date := ""
		if t.has("date") {
			d, err := ParseDate(t.get(row, "date"))
			if err != nil {
				if kind == KindReceipts || kind == KindSales {
					warn(line, "%v", err)
					continue
				}
			}
			date = d
		}
		batch := strings.ToUpper(strings.TrimSpace(t.get(row, "batch")))

		switch kind {
		case KindOpening, KindPhysical:
			kg, ok := qty("quantity")
			if !ok {
				continue
			}
			o := Opening{Product: product.Code, Batch: batch, Kg: kg}
			if kind == KindOpening {
				out.Opening = append(out.Opening, o)
			} else {
				out.Physical = append(out.Physical, o)
			}
		case KindReceipts:
			kg, ok := qty("quantity")
			if !ok {
				continue
			}
			if kg == 0 {
				warn(line, "a receipt of nothing is not a receipt")
				continue
			}
			ack := true
			if t.has("posack") {
				ack, err = parseYes(t.get(row, "posack"))
				if err != nil {
					warn(line, "%v", err)
					continue
				}
			}
			out.Receipts = append(out.Receipts, Receipt{
				Date: date, Supplier: strings.TrimSpace(t.get(row, "supplier")), Document: t.get(row, "document"),
				Product: product.Code, Batch: batch, Kg: kg, PosAck: ack, Line: line,
			})
		case KindSales:
			kg, ok := qty("quantity")
			if !ok {
				continue
			}
			if kg == 0 {
				warn(line, "a sale of nothing is not a sale")
				continue
			}
			out.Sales = append(out.Sales, Sale{Date: date, Txn: t.get(row, "txn"), Product: product.Code, Batch: batch, Kg: kg, Line: line})
		case KindPosStock:
			if seenStock[product.Code] {
				warn(line, "%s appears twice; only the first line is used", product.Code)
				continue
			}
			ps := PosStock{Product: product.Code}
			if t.get(row, "opening") != "" {
				if ps.OpeningKg, ps.HasOpening = qty("opening"); !ps.HasOpening {
					continue
				}
			}
			if t.get(row, "closing") != "" {
				if ps.ClosingKg, ps.HasClosing = qty("closing"); !ps.HasClosing {
					continue
				}
			}
			seenStock[product.Code] = true
			out.PosStock = append(out.PosStock, ps)
		}
		out.Rows++
	}
	return out, nil
}

func parseYes(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "y", "yes", "true", "1", "ack", "acknowledged", "done":
		return true, nil
	case "n", "no", "false", "0", "pending", "not acknowledged":
		return false, nil
	}
	// An acknowledgement date also means yes.
	if _, err := ParseDate(raw); err == nil {
		return true, nil
	}
	return false, fmt.Errorf("%q in the PoS acknowledgement column: use yes, no or the date it was acknowledged", raw)
}

// ReadProducts reads the product list as edited in the interface:
// code, name, bag kg, aliases (aliases separated by "|").
func ReadProducts(r io.Reader) ([]Product, error) {
	t, err := readTable(r, "code")
	if err != nil {
		return nil, err
	}
	out := []Product{}
	for i, row := range t.rows {
		p := Product{Code: strings.ToUpper(t.get(row, "code")), Name: t.get(row, "name"), Aliases: splitList(t.get(row, "aliases"))}
		if p.Name == "" {
			p.Name = p.Code
		}
		if raw := t.get(row, "bagkg"); raw != "" {
			kg, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("line %d: bag weight %q is not a whole number of kg", t.lines[i], raw)
			}
			p.BagKg = kg
		}
		out = append(out, p)
	}
	if err := ValidateProducts(out); err != nil {
		return nil, err
	}
	return out, nil
}

// ReadOForms reads the certificates of source: supplier, products, valid to.
func ReadOForms(b *Book, r io.Reader) ([]OForm, error) {
	t, err := readTable(r, "supplier")
	if err != nil {
		return nil, err
	}
	out := []OForm{}
	for i, row := range t.rows {
		f := OForm{Supplier: t.get(row, "supplier"), Products: []string{}}
		if f.Supplier == "" {
			return nil, fmt.Errorf("line %d: the supplier is blank", t.lines[i])
		}
		for _, name := range splitList(t.get(row, "products")) {
			p, ok := b.Resolve(name)
			if !ok {
				return nil, fmt.Errorf("line %d: product %q is not on your product list", t.lines[i], name)
			}
			f.Products = append(f.Products, p.Code)
		}
		if raw := t.get(row, "validto"); raw != "" {
			d, err := ParseDate(raw)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", t.lines[i], err)
			}
			f.ValidTo = d
		}
		out = append(out, f)
	}
	return out, nil
}

func splitList(raw string) []string {
	out := []string{}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == '|' || r == ';' }) {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// WriteProducts and WriteOForms write the lists back in the form ReadProducts
// and ReadOForms accept, for the settings editor.
func WriteProducts(w io.Writer, products []Product) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"code", "name", "bag kg", "aliases"})
	for _, p := range products {
		_ = cw.Write([]string{p.Code, p.Name, strconv.FormatInt(p.BagKg, 10), strings.Join(p.Aliases, " | ")})
	}
	cw.Flush()
	return cw.Error()
}

func WriteOForms(w io.Writer, forms []OForm) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"supplier", "products", "valid to"})
	for _, f := range forms {
		_ = cw.Write([]string{f.Supplier, strings.Join(f.Products, " | "), f.ValidTo})
	}
	cw.Flush()
	return cw.Error()
}
