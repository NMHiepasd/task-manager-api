package repository

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestQueriesSoftDeleteLint verifies that every SQL query in queries/*.sql
// referencing a soft-deletable table (a table with a `deleted_at` column
// inferred from migrations/*.up.sql) filters `deleted_at IS NULL` unless
// explicitly exempted with `-- soft-delete-ignored(<table>): <non-empty reason>`.
//
// Limitations:
//   - Uses lightweight line/regex scanning rather than a full SQL AST parser.
//   - Does not track table aliases across complex nested CTEs or subqueries.
//   - Intended as a static guardrail for standard sqlc queries in queries/*.sql.
func TestQueriesSoftDeleteLint(t *testing.T) {
	root := filepath.Join("..", "..")
	softDeleteTables := discoverSoftDeleteTables(t, filepath.Join(root, "migrations"))
	if len(softDeleteTables) == 0 {
		t.Fatal("expected at least one soft-deletable table from migrations/*.up.sql, found 0")
	}

	queryFiles, err := filepath.Glob(filepath.Join(root, "queries", "*.sql"))
	if err != nil {
		t.Fatalf("glob queries: %v", err)
	}
	sort.Strings(queryFiles)
	if len(queryFiles) == 0 {
		t.Fatal("expected query files in queries/*.sql, found 0")
	}

	var failures []string
	for _, path := range queryFiles {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		blocks := parseSQLCBlocks(string(data))
		relPath := filepath.ToSlash(filepath.Join("queries", filepath.Base(path)))

		for _, block := range blocks {
			failures = append(failures, lintQueryBlock(relPath, block, softDeleteTables)...)
		}
	}

	if len(failures) > 0 {
		t.Fatalf("soft-delete lint failed (%d issue(s)):\n  - %s", len(failures), strings.Join(failures, "\n  - "))
	}
}

type sqlcBlock struct {
	name string
	raw  string
}

var (
	createTableStartRe = regexp.MustCompile(`(?i)^\s*CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-zA-Z_][a-zA-Z0-9_]*)\s*\(`)
	alterTableAddColRe = regexp.MustCompile(`(?i)\bALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?([a-zA-Z_][a-zA-Z0-9_]*)\s+ADD\s+(?:COLUMN\s+)?(?:IF\s+NOT\s+EXISTS\s+)?deleted_at\b`)
	deletedAtColRe     = regexp.MustCompile(`(?i)^\s*deleted_at\s+`)
	queryNameRe        = regexp.MustCompile(`^\s*--\s*name:\s*([A-Za-z0-9_]+)\s*:`)
	ignoreAnnotationRe = regexp.MustCompile(`^\s*--\s*soft-delete-ignored\(\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*\)\s*:(.*)$`)
	tableRefRe         = regexp.MustCompile(`(?i)\b(?:FROM|JOIN|UPDATE)\s+([a-zA-Z_][a-zA-Z0-9_]*)(?:\s+(?:AS\s+)?([a-zA-Z_][a-zA-Z0-9_]*))?`)
	sqlLineCommentRe   = regexp.MustCompile(`--[^\n]*`)
	sqlStringLitRe     = regexp.MustCompile(`'[^']*'`)
)

var sqlKeywords = map[string]bool{
	"where": true, "set": true, "on": true, "using": true,
	"join": true, "left": true, "right": true, "inner": true,
	"outer": true, "cross": true, "full": true, "natural": true,
	"order": true, "group": true, "having": true, "limit": true,
	"offset": true, "returning": true, "union": true, "intersect": true,
	"except": true, "values": true, "into": true, "and": true, "or": true,
}

func discoverSoftDeleteTables(t *testing.T, migrationsDir string) map[string]bool {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(migrationsDir, "*.up.sql"))
	if err != nil {
		t.Fatalf("glob migrations: %v", err)
	}
	sort.Strings(files)

	tables := make(map[string]bool)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read migration %s: %v", f, err)
		}
		lines := strings.Split(string(raw), "\n")
		currentTable := ""
		for _, line := range lines {
			if m := createTableStartRe.FindStringSubmatch(line); m != nil {
				currentTable = strings.ToLower(m[1])
				continue
			}
			if currentTable != "" {
				if deletedAtColRe.MatchString(line) {
					tables[currentTable] = true
				}
				if strings.Contains(line, ");") || strings.TrimSpace(line) == ")" {
					currentTable = ""
				}
			}
		}
		for _, m := range alterTableAddColRe.FindAllStringSubmatch(string(raw), -1) {
			tables[strings.ToLower(m[1])] = true
		}
	}
	return tables
}

func parseSQLCBlocks(content string) []sqlcBlock {
	lines := strings.Split(content, "\n")
	var blocks []sqlcBlock
	var current *sqlcBlock

	for _, line := range lines {
		if m := queryNameRe.FindStringSubmatch(line); m != nil {
			if current != nil {
				blocks = append(blocks, *current)
			}
			current = &sqlcBlock{name: m[1], raw: line + "\n"}
			continue
		}
		if current != nil {
			current.raw += line + "\n"
		}
	}
	if current != nil {
		blocks = append(blocks, *current)
	}
	return blocks
}

func lintQueryBlock(relPath string, block sqlcBlock, softDeleteTables map[string]bool) []string {
	ignored := make(map[string]bool)
	var issues []string

	for _, line := range strings.Split(block.raw, "\n") {
		if m := ignoreAnnotationRe.FindStringSubmatch(line); m != nil {
			tbl := strings.ToLower(m[1])
			reason := strings.TrimSpace(m[2])
			if reason == "" {
				issues = append(issues, relPath+" ("+block.name+"): soft-delete-ignored("+tbl+") requires a non-empty reason")
				continue
			}
			ignored[tbl] = true
		}
	}

	cleaned := sqlLineCommentRe.ReplaceAllString(block.raw, " ")
	cleaned = sqlStringLitRe.ReplaceAllString(cleaned, "''")

	type tableRef struct {
		table string
		alias string
	}
	var refs []tableRef
	seen := make(map[string]bool)

	for _, m := range tableRefRe.FindAllStringSubmatch(cleaned, -1) {
		tbl := strings.ToLower(m[1])
		if !softDeleteTables[tbl] {
			continue
		}
		alias := strings.ToLower(m[2])
		if alias == "" || sqlKeywords[alias] {
			alias = ""
		}
		key := tbl + ":" + alias
		if !seen[key] {
			seen[key] = true
			refs = append(refs, tableRef{table: tbl, alias: alias})
		}
	}

	for _, ref := range refs {
		if ignored[ref.table] {
			continue
		}
		if hasDeletedAtFilter(cleaned, ref.table, ref.alias, len(refs) == 1) {
			continue
		}
		target := ref.table
		if ref.alias != "" {
			target = ref.table + " (" + ref.alias + ")"
		}
		issues = append(issues, relPath+" ("+block.name+"): missing deleted_at IS NULL filter for table "+target)
	}

	return issues
}

func hasDeletedAtFilter(sqlText, table, alias string, singleSoftDeleteRef bool) bool {
	if alias != "" {
		re := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(alias) + `\.deleted_at\s+IS\s+NULL\b`)
		if re.MatchString(sqlText) {
			return true
		}
	}
	qualifiedRe := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(table) + `\.deleted_at\s+IS\s+NULL\b`)
	if qualifiedRe.MatchString(sqlText) {
		return true
	}
	if alias == "" && singleSoftDeleteRef {
		unqualifiedRe := regexp.MustCompile(`(?i)(^|[^.\w])deleted_at\s+IS\s+NULL\b`)
		return unqualifiedRe.MatchString(sqlText)
	}
	return false
}

func TestLintQueryBlock_UpdateSoftDeleteTable(t *testing.T) {
	tables := map[string]bool{"tasks": true}

	missing := lintQueryBlock("queries/tasks.sql", sqlcBlock{
		name: "UpdateTaskUnsafe",
		raw:  "-- name: UpdateTaskUnsafe :exec\nUPDATE tasks SET title = $2 WHERE id = $1;\n",
	}, tables)
	if len(missing) != 1 {
		t.Fatalf("expected 1 lint issue for UPDATE missing deleted_at IS NULL, got %d: %v", len(missing), missing)
	}

	ok := lintQueryBlock("queries/tasks.sql", sqlcBlock{
		name: "UpdateTaskSafe",
		raw:  "-- name: UpdateTaskSafe :exec\nUPDATE tasks SET title = $2 WHERE id = $1 AND deleted_at IS NULL;\n",
	}, tables)
	if len(ok) != 0 {
		t.Fatalf("expected 0 lint issues for safe UPDATE, got %v", ok)
	}
}
