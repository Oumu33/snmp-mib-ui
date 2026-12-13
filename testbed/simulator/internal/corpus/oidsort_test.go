package corpus

import (
	"strings"
	"testing"

	"mibui-fusion/testbed/simulator/internal/walkfmt"
)

func TestCompareOIDsNumericNotString(t *testing.T) {
	if walkfmt.CompareOIDs("1.3.6.1.2.9", "1.3.6.1.2.10") != -1 {
		t.Fatal("9 must sort before 10 numerically")
	}
	if walkfmt.CompareOIDs("1.3.6.1.2.10", "1.3.6.1.2.9") != 1 {
		t.Fatal("reverse")
	}
	if walkfmt.CompareOIDs("1.2.3", "1.2.3") != 0 {
		t.Fatal("equal")
	}
	if walkfmt.CompareOIDs("1.2.3", "1.2.3.0") != -1 {
		t.Fatal("prefix sorts first")
	}
}

// 乱序/重复 OID 语料拒载。
func TestUnsortedBodyRejected(t *testing.T) {
	bad := strings.Replace(goodWalk,
		".1.3.6.1.2.1.2.2.1.1.1 = INTEGER: 1\n",
		".1.3.6.1.2.1.2.2.1.1.1 = INTEGER: 1\n.1.3.6.1.2.1.2.2.1.1.1 = INTEGER: 2\n", 1)
	_, err := Load(writeTemp(t, bad))
	if err == nil || !strings.Contains(err.Error(), "数字序") {
		t.Fatalf("want sortedness rejection, got %v", err)
	}
}
