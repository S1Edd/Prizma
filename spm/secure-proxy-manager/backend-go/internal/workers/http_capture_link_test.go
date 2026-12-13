package workers

import (
	"strings"
	"testing"
)

func TestAccessLogCaptureLinksUseExactICAPID(t *testing.T) {
	db, done := setupTestDB(t)
	defer done()
	first, second := strings.Repeat("a", 32), strings.Repeat("b", 32)
	a := parseSquidLine(lineAllowed + " " + first)
	b := parseSquidLine(lineAllowed + " " + second)
	legacy := parseSquidLine(lineAllowed)
	invalid := parseSquidLine(lineAllowed + " ../../invalid")
	if a["capture_id"] != first || b["capture_id"] != second || legacy["capture_id"] != "" || invalid["capture_id"] != "" {
		t.Fatal("capture ID parsing failed")
	}
	if err := insertLogBatch(db, []map[string]any{a, b, legacy}); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query("SELECT capture_id FROM http_capture_links ORDER BY log_id")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) != 2 || ids[0] != first || ids[1] != second {
		t.Fatalf("identical URL requests mixed: %v", ids)
	}
	if _, err := db.Exec("DELETE FROM proxy_logs"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM http_capture_links").Scan(&count); err != nil || count != 0 {
		t.Fatal("capture links not removed with access logs", count, err)
	}
}
