package extract

import "testing"

func TestUsablePDFText(t *testing.T) {
	if !usablePDFText("This is a normal page about leases, pets and deposits. It has sentences.", 40) {
		t.Fatal("normal text rejected")
	}
	if usablePDFText(`"!$#% '& ( )'*%+, .-/)1032546464 ¸ iJQ¨8i¥$i*$«?`+"`"+`0, Q`+"`"+`l$j¶ i¶ $µP¶`, 40) {
		t.Fatal("glyph noise accepted")
	}
	if usablePDFText("short", 40) {
		t.Fatal("short page accepted")
	}
}
