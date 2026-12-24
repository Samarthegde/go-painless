package schema

import (
	"crypto/md5"
	"encoding/hex"
	"strings"
	"unicode"
)

// MaxIdentifierLength is Postgres's limit for table, column, index and
// constraint names. Longer names are silently truncated by Postgres, so we
// shorten them ourselves, with a hash to keep them unique.
const MaxIdentifierLength = 63

// SnakeCase turns a Go name into Django's snake_case field name:
// InStock → in_stock, CategoryID → category_id, HTTPServer → http_server.
func SnakeCase(name string) string {
	runes := []rune(name)
	var b strings.Builder
	for i, r := range runes {
		if !unicode.IsUpper(r) {
			b.WriteRune(r)
			continue
		}
		if i > 0 && startsWord(runes, i) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// startsWord reports whether the upper-case rune at i begins a new word.
func startsWord(runes []rune, i int) bool {
	prev := runes[i-1]
	if unicode.IsLower(prev) || unicode.IsDigit(prev) {
		return true
	}
	if !unicode.IsUpper(prev) || i+1 >= len(runes) || !unicode.IsLower(runes[i+1]) {
		return false
	}
	// The last letter of an acronym followed by a plural s stays in the
	// acronym: TagIDs → tag_ids, not tag_i_ds.
	pluralEnd := runes[i+1] == 's' && (i+2 == len(runes) || !unicode.IsLower(runes[i+2]))
	return !pluralEnd
}

// TableName is Django's default db_table: the app label and the lowercased
// model name, so OrderItem in app catalog → catalog_orderitem.
func TableName(appLabel, modelName string) string {
	return TruncateName(appLabel + "_" + strings.ToLower(modelName))
}

// JoinTableName is the default table of a many-to-many field: the model's
// table and the field name, such as catalog_product_tags.
func JoinTableName(modelTable, fieldName string) string {
	return TruncateName(modelTable + "_" + fieldName)
}

// TruncateName shortens a name longer than MaxIdentifierLength the way
// Django does: it keeps the start and appends 4 characters of a hash of the
// whole name.
func TruncateName(name string) string {
	if len(name) <= MaxIdentifierLength {
		return name
	}
	const hashLen = 4
	return name[:MaxIdentifierLength-hashLen] + namesDigest(hashLen, name)
}

// ConstraintName builds a name for an index or constraint on table's columns,
// following Django's _create_index_name: table, columns and a hash, plus a
// suffix such as "_uniq". Long names are shortened so the result stays within
// MaxIdentifierLength and still differs for different columns.
func ConstraintName(table string, columns []string, suffix string) string {
	hashSuffix := namesDigest(8, append([]string{table}, columns...)...) + suffix
	joined := strings.Join(columns, "_")
	name := table + "_" + joined + "_" + hashSuffix
	if len(name) <= MaxIdentifierLength {
		return name
	}
	if len(hashSuffix) > MaxIdentifierLength/3 {
		hashSuffix = hashSuffix[:MaxIdentifierLength/3]
	}
	other := (MaxIdentifierLength-len(hashSuffix))/2 - 1
	name = prefix(table, other) + "_" + prefix(joined, other) + "_" + hashSuffix
	if name[0] == '_' || unicode.IsDigit(rune(name[0])) {
		name = "D" + name[:len(name)-1]
	}
	return name
}

// UniqueName is the name migrations give the unique constraint of a unique
// field's column, following Django's _create_index_name with suffix _uniq.
func UniqueName(table, column string) string {
	return ConstraintName(table, []string{column}, "_uniq")
}

// UniqueTogetherName is the name migrations give the unique constraint of a
// unique_together set of columns, and of a join table's pair of columns.
func UniqueTogetherName(table string, columns []string) string {
	return ConstraintName(table, columns, "_uniq")
}

// ForeignKeyName is the name migrations give the foreign key constraint of a
// column, following Django's _create_index_name with suffix _fk.
func ForeignKeyName(table, column string) string {
	return ConstraintName(table, []string{column}, "_fk")
}

// IndexName is the name Django gives a Meta index without one, such as
// catalog_pro_categor_3f2a1b_idx. Columns of descending fields carry a
// leading "-", which changes the hash but not the readable part.
func IndexName(table string, orderedColumns []string) string {
	first := strings.TrimPrefix(orderedColumns[0], "-")
	hashData := append(append([]string{table}, orderedColumns...), "idx")
	name := prefix(table, 11) + "_" + prefix(first, 7) + "_" + namesDigest(6, hashData...) + "_idx"
	if name[0] == '_' || unicode.IsDigit(rune(name[0])) {
		name = "D" + name[1:]
	}
	return name
}

// namesDigest is Django's names_digest: the first n hex digits of the MD5 of
// the names joined together. MD5 here only makes short stable names.
func namesDigest(n int, names ...string) string {
	sum := md5.Sum([]byte(strings.Join(names, "")))
	return hex.EncodeToString(sum[:])[:n]
}

func prefix(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
