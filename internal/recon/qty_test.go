package recon

import "testing"

func TestParseKg(t *testing.T) {
	cases := []struct {
		raw   string
		unit  Unit
		bag   int64
		want  int64
		fails bool
	}{
		{"10", Bags, 45, 450, false},
		{"1,000", Kg, 0, 1000, false},
		{"0.045", MT, 0, 45, false},
		{"2.5", MT, 0, 2500, false},
		{"1.215", MT, 0, 1215, false},
		{"3", MT, 0, 3000, false},
		{"3.", MT, 0, 3000, false},
		{".5", MT, 0, 500, false},
		{"45.000", Kg, 0, 45, false},
		{"0", Bags, 50, 0, false},
		{"0.0455", MT, 0, 0, true}, // not a whole kilogram
		{"45.5", Kg, 0, 0, true},   // not a whole kilogram
		{"1.5", Bags, 50, 0, true}, // not a whole bag
		{"10", Bags, 0, 0, true},   // no bag weight to convert with
		{"-5", Kg, 0, 0, true},     // signs refused
		{"abc", Kg, 0, 0, true},    // not a number
		{"", Kg, 0, 0, true},       // blank
		{"1e3", Kg, 0, 0, true},    // no exponent notation
		{"9999999999999", Kg, 0, 0, true},
	}
	for _, c := range cases {
		got, err := ParseKg(c.raw, c.unit, c.bag)
		if c.fails {
			if err == nil {
				t.Errorf("ParseKg(%q, %s) = %d, want an error", c.raw, c.unit, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("ParseKg(%q, %s, %d) = %d, %v; want %d", c.raw, c.unit, c.bag, got, err, c.want)
		}
	}
}

func TestParseUnit(t *testing.T) {
	for raw, want := range map[string]Unit{"": Bags, "Bags": Bags, "KG": Kg, "MT": MT, " tonnes ": MT} {
		if got, err := ParseUnit(raw); err != nil || got != want {
			t.Errorf("ParseUnit(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	if _, err := ParseUnit("quintal"); err == nil {
		t.Error("quintal should be refused rather than guessed at")
	}
}

func TestFormatKgAndBags(t *testing.T) {
	if got := FormatKg(1234567); got != "1,234,567 kg" {
		t.Errorf("FormatKg = %q", got)
	}
	if got := FormatKg(-250); got != "-250 kg" {
		t.Errorf("FormatKg negative = %q", got)
	}
	if got := FormatKg(0); got != "0 kg" {
		t.Errorf("FormatKg zero = %q", got)
	}
	if got := Bagsf(1350, 45); got != "30 bags" {
		t.Errorf("Bagsf = %q", got)
	}
	if got := Bagsf(1370, 45); got != "30 bags + 20 kg" {
		t.Errorf("Bagsf part bag = %q", got)
	}
	if got := Bagsf(-250, 50); got != "-5 bags" {
		t.Errorf("Bagsf negative = %q", got)
	}
	if got := Bagsf(100, 0); got != "" {
		t.Errorf("Bagsf with no bag weight = %q", got)
	}
}

func TestParseDate(t *testing.T) {
	for raw, want := range map[string]string{
		"2026-11-03":          "2026-11-03",
		"03-11-2026":          "2026-11-03",
		"03/11/2026":          "2026-11-03",
		"3/11/2026":           "2026-11-03",
		"03.11.2026":          "2026-11-03",
		"03-Nov-2026":         "2026-11-03",
		"2026-11-03 10:42:11": "2026-11-03",
	} {
		if got, err := ParseDate(raw); err != nil || got != want {
			t.Errorf("ParseDate(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "yesterday", "2026-13-01", "31-02-2026", "1899-01-01"} {
		if got, err := ParseDate(raw); err == nil {
			t.Errorf("ParseDate(%q) = %q, want an error", raw, got)
		}
	}
}
