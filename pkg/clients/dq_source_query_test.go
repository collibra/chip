package clients

import (
	"strings"
	"testing"
)

func TestBuildDqSourceQueryPostgresComposesAll(t *testing.T) {
	q := BuildDqSourceQuery(DqSourceQueryInput{
		DatabaseProduct: "POSTGRES",
		SchemaName:      "sales",
		TableName:       "customers",
		SelectedColumns: []string{"id", "balance"},
		FilterColumn:    "is_active",
		FilterOperator:  "=",
		FilterValue:     "true",
		TimeSliceColumn: "created_at",
		SampleSize:      137,
	})
	for _, want := range []string{
		`"id", "balance"`,          // column subset, escaped
		`FROM "sales"."customers"`, // escaped relation
		`"is_active" = 'true'`,     // filter, value single-quoted
		`"created_at" >= '${rd}' AND "created_at" < '${rdEnd}'`, // time slice
		`RANDOM() < (137::float`,                                // postgres sampling
		`LIMIT 137`,
	} {
		if !strings.Contains(q, want) {
			t.Errorf("postgres query missing %q\n got: %s", want, q)
		}
	}
	// The sample's total_rows count must include the filter+slice (sample of the filtered subset).
	if !strings.Contains(q, `total_rows AS (SELECT COUNT(*) AS total FROM "sales"."customers" WHERE "created_at" >= '${rd}'`) {
		t.Errorf("expected total_rows count to include the WHERE predicate, got: %s", q)
	}
}

func TestBuildDqSourceQueryDialectSampling(t *testing.T) {
	cases := map[string]string{
		"SNOWFLAKE": "TABLESAMPLE (50 ROWS)",
		"SQLSERVER": "SELECT TOP 50",
		"DB2":       "FETCH FIRST 50 ROWS ONLY",
		"MYSQL":     "LIMIT 50",
		"ORACLE":    "ORDER BY DBMS_RANDOM.VALUE",
	}
	for dialect, want := range cases {
		q := BuildDqSourceQuery(DqSourceQueryInput{
			DatabaseProduct: dialect, SchemaName: "s", TableName: "t", SampleSize: 50,
		})
		if !strings.Contains(q, want) {
			t.Errorf("%s: expected %q in query, got: %s", dialect, want, q)
		}
	}
}

func TestBuildDqSourceQueryEscapingAndBigQuery(t *testing.T) {
	// SQL Server bracket-escapes identifiers.
	q := BuildDqSourceQuery(DqSourceQueryInput{DatabaseProduct: "SQLSERVER", SchemaName: "dbo", TableName: "orders", SelectedColumns: []string{"id"}})
	if !strings.Contains(q, "[dbo].[orders]") || !strings.Contains(q, "[id]") {
		t.Errorf("sqlserver escaping wrong: %s", q)
	}
	// BigQuery wraps the relation in backticks and leaves numeric filter values bare.
	q = BuildDqSourceQuery(DqSourceQueryInput{
		DatabaseProduct: "BIGQUERY", SchemaName: "ds", TableName: "evt",
		FilterColumn: "amount", FilterOperator: ">", FilterValue: "100",
	})
	if !strings.Contains(q, "`ds.evt`") {
		t.Errorf("bigquery relation should be backtick-wrapped: %s", q)
	}
	if !strings.Contains(q, "amount > 100") || strings.Contains(q, "amount > '100'") {
		t.Errorf("bigquery numeric filter should be bare: %s", q)
	}
}

func TestBuildDqSourceQueryDoesNotDoubleQuote(t *testing.T) {
	// A caller that pre-quotes the value must not produce ''US'' (the live failure).
	for _, v := range []string{"US", "'US'"} {
		q := BuildDqSourceQuery(DqSourceQueryInput{
			DatabaseProduct: "POSTGRES", SchemaName: "s", TableName: "t",
			FilterColumn: "country", FilterOperator: "=", FilterValue: v,
		})
		if !strings.Contains(q, `"country" = 'US'`) || strings.Contains(q, `''US''`) {
			t.Errorf("value %q: expected single-quoted 'US', got: %s", v, q)
		}
	}
}

func TestBuildDqSourceQueryPlainWhenNoOptions(t *testing.T) {
	q := BuildDqSourceQuery(DqSourceQueryInput{DatabaseProduct: "POSTGRES", SchemaName: "sales", TableName: "customers"})
	if q != `SELECT * FROM "sales"."customers"` {
		t.Errorf("unexpected plain query: %q", q)
	}
}

func TestBuildDqSourceQueryEscapesFilterValueQuotes(t *testing.T) {
	// A value carrying a single quote must NOT break out of the string literal — the quote is doubled.
	q := BuildDqSourceQuery(DqSourceQueryInput{
		DatabaseProduct: "POSTGRES",
		SchemaName:      "sales",
		TableName:       "customers",
		FilterColumn:    "country",
		FilterOperator:  "=",
		FilterValue:     "x' OR '1'='1",
	})
	if !strings.Contains(q, `"country" = 'x'' OR ''1''=''1'`) {
		t.Fatalf("filter value not escaped as a literal: %q", q)
	}
	// The raw un-escaped break-out form must be absent.
	if strings.Contains(q, `'x' OR '1'='1'`) {
		t.Fatalf("query contains an unescaped break-out: %q", q)
	}
}

func TestBuildDqSourceQueryStripsWrappingThenEscapes(t *testing.T) {
	// A caller-wrapped value has its outer pair stripped, then embedded quotes are escaped.
	q := BuildDqSourceQuery(DqSourceQueryInput{
		DatabaseProduct: "POSTGRES", SchemaName: "s", TableName: "t",
		FilterColumn: "name", FilterOperator: "=", FilterValue: "'O'Brien'",
	})
	if !strings.Contains(q, `"name" = 'O''Brien'`) {
		t.Fatalf("expected stripped-then-escaped literal, got %q", q)
	}
}

func TestIsAllowedDqFilterOperator(t *testing.T) {
	for _, ok := range []string{"=", "!=", "<>", ">", ">=", "<", "<=", "LIKE", "like", "IS NULL", "is null", "IS  NOT  NULL"} {
		if !IsAllowedDqFilterOperator(ok) {
			t.Errorf("expected %q to be allowed", ok)
		}
	}
	for _, bad := range []string{"", "==", "= 1 OR 1=1", "IN", "; DROP TABLE t", "LIKE '%x%' OR 1=1"} {
		if IsAllowedDqFilterOperator(bad) {
			t.Errorf("expected %q to be rejected", bad)
		}
	}
}

func identifierQuery(t *testing.T, dialect, name string) string {
	t.Helper()
	return BuildDqSourceQuery(DqSourceQueryInput{
		DatabaseProduct: dialect,
		SchemaName:      name,
		TableName:       name,
		SelectedColumns: []string{name},
		FilterColumn:    name,
		FilterOperator:  "=",
		FilterValue:     "x",
	})
}

func TestBuildDqSourceQueryDoublesClosingDelimiter(t *testing.T) {
	cases := []struct {
		dialect string
		name    string
		quoted  string
	}{
		{"SNOWFLAKE", "a\"b", "\"a\"\"b\""},
		{"ORACLE", "a\"b\"c", "\"a\"\"b\"\"c\""},
		{"ATHENA", "a\"\"b", "\"a\"\"\"\"b\""},
		{"POSTGRES", "a\"b", "\"a\"\"b\""},
		{"POSTGRES", "id\", other", "\"id\"\", other\""},
		{"POSTGRES", "a\"b\"c", "\"a\"\"b\"\"c\""},
		{"POSTGRES", "a\"\"b", "\"a\"\"\"\"b\""},
		{"POSTGRES", "a`b", "\"a`b\""},
		{"REDSHIFT", "a\"b", "\"a\"\"b\""},
		{"DENODO", "id\", other", "\"id\"\", other\""},
		{"SAP", "a\"\"b", "\"a\"\"\"\"b\""},
		{"HIVE", "a`b", "`a``b`"},
		{"HIVE", "a`b`c", "`a``b``c`"},
		{"HIVE", "a\"b", "`a\"b`"},
		{"DATABRICKS", "a`b", "`a``b`"},
		{"DATABRICKS", "id`, other", "`id``, other`"},
		{"DATABRICKS", "a``b", "`a````b`"},
		{"SQLSERVER", "a]b", "[a]]b]"},
		{"SQLSERVER", "id], other", "[id]], other]"},
		{"AZURESYNAPSE", "a]b]c", "[a]]b]]c]"},
		{"SYBASE", "a]]b", "[a]]]]b]"},
		{"SYBASE", "a\"b", "[a\"b]"},
	}
	for _, c := range cases {
		t.Run(c.dialect+"/"+c.name, func(t *testing.T) {
			want := "SELECT " + c.quoted + " FROM " + c.quoted + "." + c.quoted + " WHERE " + c.quoted + " = 'x'"
			if got := identifierQuery(t, c.dialect, c.name); got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

func TestBuildDqSourceQueryKeepsPlainNamesBare(t *testing.T) {
	for _, dialect := range []string{"MYSQL", "DB2", "TRINO", "TERADATA", "", "UNKNOWN"} {
		t.Run(dialect, func(t *testing.T) {
			want := "SELECT Col_1 FROM Sch_1.Tbl_1 WHERE Col_1 = 'x'"
			got := BuildDqSourceQuery(DqSourceQueryInput{
				DatabaseProduct: dialect, SchemaName: "Sch_1", TableName: "Tbl_1", SelectedColumns: []string{"Col_1"},
				FilterColumn: "Col_1", FilterOperator: "=", FilterValue: "x",
			})
			if got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
	got := BuildDqSourceQuery(DqSourceQueryInput{
		DatabaseProduct: "BIGQUERY", SchemaName: "ds_1", TableName: "evt", SelectedColumns: []string{"Col_1"},
		FilterColumn: "Col_1", FilterOperator: "=", FilterValue: "x",
	})
	if want := "SELECT Col_1 FROM `ds_1.evt` WHERE Col_1 = 'x'"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestBuildDqSourceQueryQuotesUnsafeNames(t *testing.T) {
	cases := []struct {
		dialect string
		name    string
		quoted  string
	}{
		{"MYSQL", "order date", "`order date`"},
		{"MYSQL", "a`b", "`a``b`"},
		{"MYSQL", "a`b`c", "`a``b``c`"},
		{"MYSQL", "a``b", "`a````b`"},
		{"MYSQL", "a\"b", "`a\"b`"},
		{"MYSQL", "1abc", "`1abc`"},
		{"DB2", "order date", "\"order date\""},
		{"DB2", "a\"b", "\"a\"\"b\""},
		{"TRINO", "a\"b\"c", "\"a\"\"b\"\"c\""},
		{"TERADATA", "a\"\"b", "\"a\"\"\"\"b\""},
		{"TERADATA", "a`b", "\"a`b\""},
		{"UNKNOWN", "id\", other", "\"id\"\", other\""},
		{"UNKNOWN", "order date", "\"order date\""},
	}
	for _, c := range cases {
		t.Run(c.dialect+"/"+c.name, func(t *testing.T) {
			want := "SELECT " + c.quoted + " FROM " + c.quoted + "." + c.quoted + " WHERE " + c.quoted + " = 'x'"
			if got := identifierQuery(t, c.dialect, c.name); got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

func TestBuildDqSourceQueryBigQueryEscapesWithBackslash(t *testing.T) {
	cases := []struct {
		name       string
		schema     string
		table      string
		column     string
		wantColumn string
		wantFrom   string
	}{
		{"backtick", "a`b", "c`d", "e`f", "`e\\`f`", "`a\\`b.c\\`d`"},
		{"backslash", "a\\b", "c\\d", "e\\f", "`e\\\\f`", "`a\\\\b.c\\\\d`"},
		{"both", "a\\`b", "c`\\d", "e\\`f", "`e\\\\\\`f`", "`a\\\\\\`b.c\\`\\\\d`"},
		{"space", "my ds", "my tbl", "order date", "`order date`", "`my ds.my tbl`"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := BuildDqSourceQuery(DqSourceQueryInput{
				DatabaseProduct: "BIGQUERY", SchemaName: c.schema, TableName: c.table, SelectedColumns: []string{c.column},
			})
			if want := "SELECT " + c.wantColumn + " FROM " + c.wantFrom; got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

func TestBuildDqSourceQueryPostgresKeepsSpacedColumnAsOneIdentifier(t *testing.T) {
	got := BuildDqSourceQuery(DqSourceQueryInput{
		DatabaseProduct: "POSTGRES", SchemaName: "sales", TableName: "customers", SelectedColumns: []string{"order date"},
	})
	if want := "SELECT \"order date\" FROM \"sales\".\"customers\""; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestValidateDqIdentifier(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		wantErr string
	}{
		{"plain", "order date", ""},
		{"quotes", "a\"b`c]d", ""},
		{"empty", "", ""},
		{"max length", strings.Repeat("a", 255), ""},
		{"too long", strings.Repeat("a", 256), "tableName is longer than 255 characters"},
		{"newline", "a\nb", "tableName contains a control character"},
		{"tab", "a\tb", "tableName contains a control character"},
		{"nul", "a\x00b", "tableName contains a control character"},
		{"delete", "a\x7fb", "tableName contains a control character"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidateDqIdentifier("tableName", c.value)
			switch {
			case c.wantErr == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case c.wantErr != "" && (err == nil || err.Error() != c.wantErr):
				t.Errorf("got %v, want %q", err, c.wantErr)
			}
		})
	}
}
