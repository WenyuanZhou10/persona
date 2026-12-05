package botcard

import (
	"encoding/json"
	"strings"
	"testing"
)

func decodeTableBlock(t *testing.T, tbl map[string]any) map[string]any {
	t.Helper()
	if tbl == nil {
		t.Fatal("TableBlock returned nil")
	}
	b, err := json.Marshal(tbl)
	if err != nil {
		t.Fatalf("marshal table: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal table: %v", err)
	}
	return got
}

func tableRows(t *testing.T, got map[string]any) []map[string]any {
	t.Helper()
	raw, ok := got["rows"].([]any)
	if !ok {
		t.Fatalf("rows is %T", got["rows"])
	}
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			t.Fatalf("row is %T", r)
		}
		out = append(out, m)
	}
	return out
}

func tableColumns(t *testing.T, got map[string]any) []map[string]any {
	t.Helper()
	raw, ok := got["columns"].([]any)
	if !ok {
		t.Fatalf("columns is %T", got["columns"])
	}
	out := make([]map[string]any, 0, len(raw))
	for _, c := range raw {
		m, ok := c.(map[string]any)
		if !ok {
			t.Fatalf("column is %T", c)
		}
		out = append(out, m)
	}
	return out
}

func TestTableBlockOptionsColumnsAndSafeLinks(t *testing.T) {
	cols := []TableColumn{
		NewTableColumnWith("status", "Status", WithTableColumnDataType("options")),
		NewTableColumn("title", "Run"),
		NewTableColumn("when", "When"),
	}
	rows := []map[string]any{
		{
			"status": NewTableOptionCell("Done", "green"),
			"title":  NewTableLinkCell("周会备稿", "https://hub.example/persona/task1"),
			"when":   "mac · 12:00",
		},
		{
			"status": NewTableOptionCell("Failed", "red"),
			"title":  "plain | text [x](https://evil.test)",
			"when":   "merlin · 09:00",
		},
		{
			"status": NewTableOptionCell("Weird", "wathet"),
			"title":  NewTableLinkCell("bad link", "javascript:alert(1)"),
			"when":   NewTableLinkCell("paren", "https://example.com/chart(v2)?q=1"),
		},
	}
	tbl := TableBlock(cols, rows, WithTablePageSize(8))
	got := decodeTableBlock(t, tbl)
	if got["page_size"] != float64(8) {
		t.Fatalf("page_size = %v, want 8", got["page_size"])
	}
	columns := tableColumns(t, got)
	if columns[0]["data_type"] != "options" {
		t.Fatalf("status column data_type = %v, want options", columns[0]["data_type"])
	}
	if columns[1]["data_type"] != "lark_md" {
		t.Fatalf("title column data_type = %v, want lark_md", columns[1]["data_type"])
	}
	if columns[2]["data_type"] != "lark_md" {
		t.Fatalf("when column data_type = %v, want lark_md", columns[2]["data_type"])
	}

	rs := tableRows(t, got)
	st0 := rs[0]["status"].(map[string]any)
	if st0["text"] != "Done" || st0["color"] != "green" {
		t.Fatalf("option cell 0 = %v, want {Done green}", st0)
	}
	st1 := rs[1]["status"].(map[string]any)
	if st1["color"] != "red" || st1["text"] != "Failed" {
		t.Fatalf("option cell 1 = %v, want {Failed red}", st1)
	}
	// Header-palette alias wathet normalizes to a legal table option color (blue).
	st2 := rs[2]["status"].(map[string]any)
	if st2["color"] != "blue" {
		t.Fatalf("wathet option color = %v, want blue", st2["color"])
	}

	// Validated deep link survives as a real Markdown link with the label unescaped.
	title0 := rs[0]["title"].(string)
	if want := "[周会备稿](https://hub.example/persona/task1)"; title0 != want {
		t.Fatalf("link cell = %q, want %q", title0, want)
	}
	if strings.Contains(title0, "&#91;") || strings.Contains(title0, "&#40;") {
		t.Fatalf("safe link label/parens were escaped: %q", title0)
	}

	// A plain string cell keeps the strict escaping: pipe and link syntax are neutralized.
	title1 := rs[1]["title"].(string)
	if strings.Contains(title1, "|") || !strings.Contains(title1, "&#124;") {
		t.Fatalf("plain cell pipe not escaped: %q", title1)
	}
	if strings.Contains(title1, "[x](https://evil.test)") || !strings.Contains(title1, "&#91;") {
		t.Fatalf("plain cell link syntax not escaped: %q", title1)
	}

	// An unsafe URL degrades to the escaped plain title; no javascript: link is emitted.
	title2 := rs[2]["title"].(string)
	if strings.Contains(strings.ToLower(title2), "javascript:") {
		t.Fatalf("unsafe URL reached the cell: %q", title2)
	}
	if !strings.Contains(title2, "bad link") {
		t.Fatalf("degraded link cell lost its title: %q", title2)
	}
	// Parentheses in a safe URL are percent-encoded so the Markdown link address stays intact.
	when2 := rs[2]["when"].(string)
	if want := "[paren](https://example.com/chart%28v2%29?q=1)"; when2 != want {
		t.Fatalf("encoded link cell = %q, want %q", when2, want)
	}

	// The table is root-level and passes the nesting validator; component count stays under cap.
	card := NewCard("Task results", Blue, "Task results")
	card.Body.Elements = append(card.Body.Elements, tbl)
	raw := card.JSON()
	if err := ValidateCardNesting(raw); err != nil {
		t.Fatalf("root table failed nesting validation: %v\n%s", err, raw)
	}
	if n := CountComponents(card.Body.Elements); n > MaxFeishuCardComponents {
		t.Fatalf("component count %d exceeds %d", n, MaxFeishuCardComponents)
	}
}

func TestTableBlockPageSizeClampAndDefault(t *testing.T) {
	cols := []TableColumn{NewTableColumn("a", "A")}
	rows := []map[string]any{{"a": "x"}}

	got := decodeTableBlock(t, TableBlock(cols, rows))
	if got["page_size"] != float64(5) {
		t.Fatalf("default page_size = %v, want 5", got["page_size"])
	}
	for n, want := range map[int]int{0: 1, -3: 1, 1: 1, 4: 4, 5: 5, 10: 10, 11: 10, 99: 10} {
		got := decodeTableBlock(t, TableBlock(cols, rows, WithTablePageSize(n)))
		if got["page_size"] != float64(want) {
			t.Errorf("WithTablePageSize(%d) page_size = %v, want %d", n, got["page_size"], want)
		}
	}
	if TableBlock(nil, rows) != nil {
		t.Error("TableBlock with no columns must return nil")
	}
	if TableBlock(cols, nil) != nil {
		t.Error("TableBlock with no rows must return nil")
	}
	if TableBlock([]TableColumn{{name: "  "}}, rows) != nil {
		t.Error("TableBlock with only blank-name columns must return nil")
	}
}

func TestSafeTableOptionColorWhitelist(t *testing.T) {
	cases := map[string]string{
		"red": "red", "RED": "red", "orange": "orange", "yellow": "yellow",
		"green": "green", "blue": "blue", "purple": "purple", "grey": "grey",
		"gray": "grey", "neutral": "grey", "wathet": "blue",
		"": "grey", "hotpink": "grey", "javascript:1": "grey",
	}
	for in, want := range cases {
		if got := SafeTableOptionColor(in); got != want {
			t.Errorf("SafeTableOptionColor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTableBlockOptionsColumnAcceptsPlainStrings(t *testing.T) {
	cols := []TableColumn{NewTableColumnWith("s", "S", WithTableColumnDataType("options"))}
	tbl := TableBlock(cols, []map[string]any{{"s": "OK"}})
	rs := tableRows(t, decodeTableBlock(t, tbl))
	cell := rs[0]["s"].(map[string]any)
	if cell["text"] != "OK" || cell["color"] != "grey" {
		t.Fatalf("plain string in options column = %v, want {OK grey}", cell)
	}
	// A missing cell in an options column renders a non-empty dash tag.
	tbl = TableBlock(cols, []map[string]any{{}})
	rs = tableRows(t, decodeTableBlock(t, tbl))
	cell = rs[0]["s"].(map[string]any)
	if cell["text"] == "" || cell["color"] != "grey" {
		t.Fatalf("missing options cell = %v, want dash grey tag", cell)
	}
}
