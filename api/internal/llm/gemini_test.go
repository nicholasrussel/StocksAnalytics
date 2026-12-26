package llm

import "testing"

func TestGroundedNumbers(t *testing.T) {
	source := "Market cap $1,2 miliar · P/S 4,1\nPendapatan +64% YoY (kuartal lalu +48%)\nInsider: 2 orang membeli dalam 90 hari"

	ok := []string{
		"Pendapatan naik 64% dan sebelumnya 48%, dengan P/S 4,1.",
		"2 orang membeli dalam 90 hari; cek 10-Q berikutnya.", // form names are not figures
		"Tidak ada angka sama sekali.",
	}
	for _, s := range ok {
		if !GroundedNumbers(s, source) {
			t.Errorf("should be grounded: %q", s)
		}
	}

	bad := []string{
		"Pendapatan naik 75%.",    // invented
		"Target harga 120 dolar.", // invented
		"Margin 17,5% menarik.",   // invented decimal
	}
	for _, s := range bad {
		if GroundedNumbers(s, source) {
			t.Errorf("should be rejected: %q", s)
		}
	}
}
