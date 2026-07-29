package sqlshape

import "testing"

func TestSignatureMatchesLiteralsAndQuestionMarks(t *testing.T) {
	tests := [][2]string{
		{
			`SELECT * FROM gsbench.fact_sales WHERE id=42 LIMIT 100`,
			`select * from gsbench.fact_sales where id = ? limit ?`,
		},
		{
			`SELECT substring(sessid FROM '\.(.*)$'), SUM(totalsize)/1024/1024 FROM gs_session_memory_detail`,
			`select substring(sessid from ?), sum(totalsize) / ? / ? from gs_session_memory_detail`,
		},
		{
			`UPDATE gsbench.accounts SET balance=balance+1 WHERE id=9;`,
			`update GSBENCH.accounts set balance = balance + ? where id = ?`,
		},
	}
	for _, pair := range tests {
		if Signature(pair[0]) != Signature(pair[1]) {
			t.Fatalf("signatures differ:\n%s\n%s\n%s\n%s",
				pair[0], pair[1], Canonical(pair[0]), Canonical(pair[1]))
		}
	}
}

func TestSignatureMatchesPostgresAndNamedBindMarkers(t *testing.T) {
	literal := `select * from gsbench.orders where id=42 and status='paid'`
	for _, observed := range []string{
		`select * from gsbench.orders where id=$1 and status=$2`,
		`select * from gsbench.orders where id=:order_id and status=:status`,
	} {
		if Signature(literal) != Signature(observed) {
			t.Fatalf("signatures differ:\nliteral=%s\nobserved=%s",
				Canonical(literal), Canonical(observed))
		}
	}
}

func TestSignaturePreservesQuotedIdentifiersAndOperators(t *testing.T) {
	a := `SELECT "CaseSensitive" FROM t WHERE a::text='x' AND b>=10`
	b := `select "CaseSensitive" from t where a :: text = ? and b >= ?`
	if Signature(a) != Signature(b) {
		t.Fatalf("signatures differ: %s != %s", Canonical(a), Canonical(b))
	}
	different := `SELECT "casesensitive" FROM t WHERE a::text='x' AND b>=10`
	if Signature(a) == Signature(different) {
		t.Fatal("quoted identifier case was discarded")
	}
}

func TestCanonicalDropsCommentsAndNormalizesWhitespace(t *testing.T) {
	a := "SELECT /* sample */ 1 -- trailing\nFROM dual"
	b := "select ? from dual"
	if Canonical(a) != Canonical(b) {
		t.Fatalf("canonical a=%q b=%q", Canonical(a), Canonical(b))
	}
}
