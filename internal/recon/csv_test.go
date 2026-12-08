package recon

import (
	"bytes"
	"strings"
	"testing"
)

func TestImportSalesAcceptsPoSStyleHeaders(t *testing.T) {
	b := NewBook()
	in := "\uFEFFTransaction Date,Bill No,Product Name,Qty,UOM\n" +
		"03-11-2026,PS-1,UREA NEEM COATED,0.45,MT\n" +
		"\n" +
		"04/11/2026,PS-2,DAP,3,bags\n"
	got, err := Import(b, KindSales, strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Warnings) != 0 {
		t.Fatalf("warnings: %v", got.Warnings)
	}
	want := []Sale{
		{Date: "2026-11-03", Txn: "PS-1", Product: "UREA", Kg: 450, Line: 2},
		{Date: "2026-11-04", Txn: "PS-2", Product: "DAP", Kg: 150, Line: 4},
	}
	if len(got.Sales) != len(want) {
		t.Fatalf("got %d sales, want %d", len(got.Sales), len(want))
	}
	for i := range want {
		if got.Sales[i] != want[i] {
			t.Errorf("sale %d = %+v, want %+v", i, got.Sales[i], want[i])
		}
	}
}

func TestImportWarnsPerLineAndKeepsGoodRows(t *testing.T) {
	b := NewBook()
	in := "date,product,quantity,unit\n" +
		"2026-11-01,Urea,10,bags\n" +
		"2026-11-02,Ammonium chloride,5,bags\n" + // not on the list
		"2026-11-03,Urea,1.5,bags\n" + // part bag in bags
		"2026-11-31,Urea,1,bags\n" + // no such date
		"2026-11-04,Urea,0,bags\n" + // zero
		"2026-11-05,Urea,2,quintal\n" // unknown unit
	got, err := Import(b, KindSales, strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if got.Rows != 1 || len(got.Sales) != 1 {
		t.Fatalf("rows = %d, want only the one good row", got.Rows)
	}
	if len(got.Warnings) != 5 {
		t.Fatalf("warnings = %v, want 5", got.Warnings)
	}
	for i, line := range []string{"line 3:", "line 4:", "line 5:", "line 6:", "line 7:"} {
		if !strings.HasPrefix(got.Warnings[i], line) {
			t.Errorf("warning %d = %q, want it to start %q", i, got.Warnings[i], line)
		}
	}
	if !strings.Contains(got.Warnings[0], "Ammonium chloride") {
		t.Errorf("unknown product warning should name it: %q", got.Warnings[0])
	}
}

func TestImportRefusesMissingColumns(t *testing.T) {
	b := NewBook()
	if _, err := Import(b, KindSales, strings.NewReader("product,quantity\nUrea,1\n")); err == nil || !strings.Contains(err.Error(), "date") {
		t.Errorf("a sales file with no date column should be refused naming it, got %v", err)
	}
	if _, err := Import(b, KindPosStock, strings.NewReader("product,unit\nUrea,bags\n")); err == nil {
		t.Error("a PoS stock file with neither opening nor closing should be refused")
	}
	if _, err := Import(b, "invoices", strings.NewReader("a\n1\n")); err == nil {
		t.Error("an unknown kind should be refused")
	}
	if _, err := Import(b, KindOpening, strings.NewReader("")); err == nil {
		t.Error("an empty file should be refused")
	}
	if _, err := Import(b, KindOpening, strings.NewReader("product,quantity\n\"Urea,1\n")); err == nil {
		t.Error("broken CSV quoting should be refused")
	}
}

func TestImportReceiptsAcknowledgement(t *testing.T) {
	b := NewBook()
	in := "date,supplier,challan no,product,batch,quantity,unit,acknowledged on pos\n" +
		"2026-11-01,Depot A,C1,DAP,d1, 10,bags,yes\n" +
		"2026-11-02,Depot A,C2,DAP,D1,10,bags,No\n" +
		"2026-11-03,Depot A,C3,DAP,D1,10,bags,05-11-2026\n" +
		"2026-11-04,Depot A,C4,DAP,D1,10,bags,\n" +
		"2026-11-05,Depot A,C5,DAP,D1,10,bags,maybe\n"
	got, err := Import(b, KindReceipts, strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Receipts) != 4 || len(got.Warnings) != 1 {
		t.Fatalf("receipts %d warnings %v", len(got.Receipts), got.Warnings)
	}
	acks := []bool{true, false, true, true}
	for i, r := range got.Receipts {
		if r.PosAck != acks[i] {
			t.Errorf("receipt %s PosAck = %v, want %v", r.Document, r.PosAck, acks[i])
		}
		if r.Batch != "D1" {
			t.Errorf("batch should be upper-cased and trimmed, got %q", r.Batch)
		}
	}
	// No acknowledgement column at all: taken as acknowledged.
	got, _ = Import(b, KindReceipts, strings.NewReader("date,product,quantity\n2026-11-01,DAP,1\n"))
	if !got.Receipts[0].PosAck {
		t.Error("without an acknowledgement column a receipt is taken as acknowledged")
	}
}

func TestImportPosStock(t *testing.T) {
	b := NewBook()
	got, err := Import(b, KindPosStock, strings.NewReader("product,opening,closing,unit\nUrea,10,,bags\nDAP,,2.5,mt\nUrea,1,1,bags\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.PosStock) != 2 || len(got.Warnings) != 1 {
		t.Fatalf("pos stock %+v warnings %v", got.PosStock, got.Warnings)
	}
	if u := got.PosStock[0]; !u.HasOpening || u.OpeningKg != 450 || u.HasClosing {
		t.Errorf("urea = %+v", u)
	}
	if d := got.PosStock[1]; d.HasOpening || !d.HasClosing || d.ClosingKg != 2500 {
		t.Errorf("dap = %+v", d)
	}
}

func TestApplyReplaceAndAppend(t *testing.T) {
	b := NewBook()
	first, _ := Import(b, KindSales, strings.NewReader("date,product,quantity\n2026-11-01,Urea,1\n"))
	b.Apply(first, false)
	b.Apply(first, true)
	if len(b.Sales) != 2 {
		t.Fatalf("append: %d sales", len(b.Sales))
	}
	b.Apply(first, false)
	if len(b.Sales) != 1 {
		t.Fatalf("replace: %d sales", len(b.Sales))
	}
	ps1, _ := Import(b, KindPosStock, strings.NewReader("product,closing\nUrea,10\nDAP,4\n"))
	ps2, _ := Import(b, KindPosStock, strings.NewReader("product,closing\nUrea,12\n"))
	b.Apply(ps1, false)
	b.Apply(ps2, true)
	if len(b.PosStock) != 2 || b.PosStock[0].ClosingKg != 540 {
		t.Errorf("a later PoS figure for a product should replace the earlier: %+v", b.PosStock)
	}
}

func TestProductsRoundTripAndValidation(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteProducts(&buf, DefaultProducts()); err != nil {
		t.Fatal(err)
	}
	back, err := ReadProducts(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(back) != len(DefaultProducts()) || back[0].Code != "UREA" || back[0].BagKg != 45 || len(back[0].Aliases) != 3 {
		t.Errorf("round trip lost something: %+v", back[0])
	}
	if _, err := ReadProducts(strings.NewReader("code,name,bag kg,aliases\nA,Alpha,50,x\nB,Beta,50,X\n")); err == nil {
		t.Error("one alias naming two products should be refused")
	}
	if _, err := ReadProducts(strings.NewReader("code,bag kg\nA,4000\n")); err == nil {
		t.Error("a 4 tonne bag should be refused")
	}
	if _, err := ReadProducts(strings.NewReader("code,bag kg\nA,4.5\n")); err == nil {
		t.Error("a fractional bag weight should be refused")
	}
}

func TestOFormsRoundTrip(t *testing.T) {
	b := NewBook()
	forms, err := ReadOForms(b, strings.NewReader("supplier,products,valid to\nDepot A,urea | DAP,31-03-2027\nDepot B,,\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(forms) != 2 || forms[0].Products[0] != "UREA" || forms[0].ValidTo != "2027-03-31" || len(forms[1].Products) != 0 {
		t.Fatalf("forms = %+v", forms)
	}
	var buf bytes.Buffer
	_ = WriteOForms(&buf, forms)
	again, err := ReadOForms(b, &buf)
	if err != nil || len(again) != 2 || again[0].Products[1] != "DAP" {
		t.Errorf("round trip: %+v %v", again, err)
	}
	if _, err := ReadOForms(b, strings.NewReader("supplier,products\nDepot A,Gypsum\n")); err == nil {
		t.Error("a certificate for a product not on the list should be refused")
	}
}
