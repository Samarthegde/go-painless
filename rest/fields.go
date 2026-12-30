package rest

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/schema"
)

// supportedType reports whether serializers can read and write fields of
// type t.
func supportedType(t schema.FieldType) bool {
	switch t {
	case schema.TypeAuto, schema.TypeVarchar, schema.TypeText,
		schema.TypeBigInt, schema.TypeInteger, schema.TypeSmallInt,
		schema.TypeDouble, schema.TypeReal, schema.TypeBoolean, schema.TypeTimestamp, schema.TypeDate,
		schema.TypeForeignKey, schema.TypeManyToMany:
		return true
	default:
		return false
	}
}

// representField returns the JSON value of field f, held in fv.
func representField(r *Request, f *painless.Field, fv reflect.Value) (any, error) {
	switch f.Type {
	case schema.TypeForeignKey:
		// With the null option, 0 means NULL; other keys are never 0 once saved.
		if id := fv.FieldByName("ID").Int(); id != 0 {
			return id, nil
		}
		return nil, nil
	case schema.TypeManyToMany:
		return manyToManyIDs(r, fv)
	}
	if fv.Kind() == reflect.Pointer {
		if fv.IsNil() {
			return nil, nil
		}
		fv = fv.Elem()
	}
	switch f.Type {
	case schema.TypeTimestamp:
		return formatDateTime(fv.Interface().(time.Time)), nil
	case schema.TypeDate:
		// DRF's DateField prints Python's date.isoformat(), such as 2026-01-02.
		return fv.Interface().(painless.Date).String(), nil
	case schema.TypeAuto, schema.TypeBigInt, schema.TypeInteger, schema.TypeSmallInt:
		return fv.Int(), nil
	case schema.TypeDouble:
		return fv.Float(), nil
	case schema.TypeReal:
		// As float32, JSON prints 0.1 rather than 0.10000000149011612.
		return float32(fv.Float()), nil
	case schema.TypeBoolean:
		return fv.Bool(), nil
	case schema.TypeVarchar, schema.TypeText:
		return fv.String(), nil
	default:
		return nil, fmt.Errorf("unsupported field type %s", f.Type)
	}
}

// formatDateTime prints t as DRF's DateTimeField does with Python's
// isoformat: in UTC with a Z, and microseconds only when they are not zero,
// such as 2026-01-02T03:04:05Z or 2026-01-02T03:04:05.000123Z.
func formatDateTime(t time.Time) string {
	t = t.UTC()
	s := t.Format("2006-01-02T15:04:05")
	if us := t.Nanosecond() / int(time.Microsecond); us != 0 {
		s += fmt.Sprintf(".%06d", us)
	}
	return s + "Z"
}

// idsGetter is implemented by painless.ManyToMany[T].
type idsGetter interface {
	IDs() ([]int64, bool)
}

// manyToManyIDs returns the related ids of the ManyToMany in fv, never nil.
// Lists prefetch them; when they were not loaded, as for an object from a
// custom query, they are read with one query.
func manyToManyIDs(r *Request, fv reflect.Value) ([]int64, error) {
	m2m := fv.Addr()
	ids, loaded := m2m.Interface().(idsGetter).IDs()
	if !loaded {
		// ManyToMany[T].All(ctx, db) returns ([]T, error) for the related
		// type T, which only reflection can call without knowing T.
		out := m2m.MethodByName("All").Call([]reflect.Value{
			reflect.ValueOf(r.Context()), reflect.ValueOf(&r.DB).Elem(),
		})
		if err, _ := out[1].Interface().(error); err != nil {
			return nil, err
		}
		if ids, loaded = m2m.Interface().(idsGetter).IDs(); !loaded {
			return nil, errors.New("related ids were not loaded")
		}
	}
	if ids == nil {
		ids = []int64{}
	}
	return ids, nil
}

// DRF's field error messages.
const (
	msgRequired       = "This field is required."
	msgNull           = "This field may not be null."
	msgBlank          = "This field may not be blank."
	msgInvalidString  = "Not a valid string."
	msgMaxLength      = "Ensure this field has no more than %d characters."
	msgNullCharacters = "Null characters are not allowed."
	msgInvalidInteger = "A valid integer is required."
	msgStringTooLarge = "String value too large."
	msgMaxValue       = "Ensure this value is less than or equal to %s."
	msgMinValue       = "Ensure this value is greater than or equal to %s."
	msgInvalidNumber  = "A valid number is required."
	msgFloatOverflow  = "Integer value too large to convert to float"
	msgInvalidBoolean = "Must be a valid boolean."
	msgInvalidDate    = "Datetime has wrong format. Use one of these formats instead: YYYY-MM-DDThh:mm[:ss[.uuuuuu]][+HH:MM|-HH:MM|Z]."
	msgInvalidDay     = "Date has wrong format. Use one of these formats instead: YYYY-MM-DD."
	msgDoesNotExist   = "Invalid pk \"%s\" - object does not exist."
	msgIncorrectType  = "Incorrect type. Expected pk value, received %s."
	msgNotAList       = "Expected a list of items but got type \"%s\"."
	msgEmptyList      = "This list may not be empty."
)

// maxStringLength is DRF's MAX_STRING_LENGTH: longer strings are refused
// by number fields before they are parsed.
const maxStringLength = 1000

// The values DRF's BooleanField reads as true, false and, on a nullable
// field, null.
var (
	trueStrings = map[string]bool{"t": true, "T": true, "y": true, "Y": true, "yes": true, "Yes": true, "YES": true,
		"true": true, "True": true, "TRUE": true, "on": true, "On": true, "ON": true, "1": true}
	falseStrings = map[string]bool{"f": true, "F": true, "n": true, "N": true, "no": true, "No": true, "NO": true,
		"false": true, "False": true, "FALSE": true, "off": true, "Off": true, "OFF": true, "0": true}
	nullStrings = map[string]bool{"null": true, "Null": true, "NULL": true, "": true}
)

// requiredField reports whether input must include f, as DRF's
// ModelSerializer decides: unless it has a default, blank or null.
func requiredField(f *painless.Field) bool {
	return f.Default == nil && !f.Blank && !f.Null
}

// toInternalValue converts the JSON value of a scalar field to its Go
// value, as DRF's field to_internal_value and validators do. raw is never
// nil: null is handled before. It returns the messages of a value that
// isn't valid.
func toInternalValue(f *painless.Field, raw any) (any, []string) {
	switch f.Type {
	case schema.TypeVarchar, schema.TypeText:
		return stringValue(f, raw)
	case schema.TypeBigInt, schema.TypeInteger, schema.TypeSmallInt:
		return integerValue(f, raw)
	case schema.TypeDouble, schema.TypeReal:
		return floatValue(f, raw)
	case schema.TypeBoolean:
		return booleanValue(f, raw)
	case schema.TypeTimestamp:
		if s, ok := raw.(string); ok {
			if t, ok := parseDateTime(s); ok {
				return t, nil
			}
		}
		return nil, []string{msgInvalidDate}
	case schema.TypeDate:
		if s, ok := raw.(string); ok {
			if d, ok := parseDate(s); ok {
				return d, nil
			}
		}
		return nil, []string{msgInvalidDay}
	default:
		return nil, []string{fmt.Sprintf("unsupported field type %s", f.Type)}
	}
}

// stringValue is DRF's CharField: strings and numbers are accepted and
// trimmed, other types are not.
func stringValue(f *painless.Field, raw any) (any, []string) {
	var s string
	switch v := raw.(type) {
	case string:
		s = v
	case json.Number:
		s = pythonNumber(v)
	default:
		return nil, []string{msgInvalidString}
	}
	s = strings.TrimSpace(s)
	if s == "" {
		if !f.Blank {
			return nil, []string{msgBlank}
		}
		return "", nil
	}
	var msgs []string
	if f.MaxLength > 0 && utf8.RuneCountInString(s) > f.MaxLength {
		msgs = append(msgs, fmt.Sprintf(msgMaxLength, f.MaxLength))
	}
	if strings.ContainsRune(s, 0) {
		msgs = append(msgs, msgNullCharacters)
	}
	if len(msgs) > 0 {
		return nil, msgs
	}
	return s, nil
}

// decimalSuffix is DRF IntegerField's re_decimal: a trailing ".0", which
// it strips, so "5.0" is 5.
var decimalSuffix = regexp.MustCompile(`\.0*\s*$`)

// integerRange holds the Postgres range of each integer type, which
// Django's integer fields validate.
var integerRange = map[schema.FieldType][2]int64{
	schema.TypeSmallInt: {math.MinInt16, math.MaxInt16},
	schema.TypeInteger:  {math.MinInt32, math.MaxInt32},
	schema.TypeBigInt:   {math.MinInt64, math.MaxInt64},
}

// integerValue is DRF's IntegerField: int(str(value)) after stripping a
// trailing ".0", then the column type's range.
func integerValue(f *painless.Field, raw any) (any, []string) {
	var s string
	switch v := raw.(type) {
	case string:
		if utf8.RuneCountInString(v) > maxStringLength {
			return nil, []string{msgStringTooLarge}
		}
		s = v
	case json.Number:
		s = pythonNumber(v)
	default:
		// str() of a bool, list or object is never an integer.
		return nil, []string{msgInvalidInteger}
	}
	n, ok := pythonInt(decimalSuffix.ReplaceAllString(s, ""))
	if !ok {
		return nil, []string{msgInvalidInteger}
	}
	limits := integerRange[f.Type]
	if n.Cmp(big.NewInt(limits[1])) > 0 {
		return nil, []string{fmt.Sprintf(msgMaxValue, strconv.FormatInt(limits[1], 10))}
	}
	if n.Cmp(big.NewInt(limits[0])) < 0 {
		return nil, []string{fmt.Sprintf(msgMinValue, strconv.FormatInt(limits[0], 10))}
	}
	return n.Int64(), nil
}

// pythonIntPattern is what Python's int() reads in base 10, once spaces are
// trimmed: an optional sign and digits, with single underscores between
// them.
var pythonIntPattern = regexp.MustCompile(`^[+-]?[0-9]+(_[0-9]+)*$`)

// pythonInt parses s as Python's int(s) does.
func pythonInt(s string) (*big.Int, bool) {
	s = strings.TrimSpace(s)
	if !pythonIntPattern.MatchString(s) {
		return nil, false
	}
	return new(big.Int).SetString(strings.ReplaceAll(s, "_", ""), 10)
}

// pythonFloatPattern is what Python's float() reads as a finite number, once
// spaces are trimmed.
var pythonFloatPattern = regexp.MustCompile(`^[+-]?([0-9](_?[0-9])*(\.([0-9](_?[0-9])*)?)?|\.[0-9](_?[0-9])*)([eE][+-]?[0-9](_?[0-9])*)?$`)

// floatValue is DRF's FloatField: float(value), refusing NaN and infinity.
// Like Python, it reads true and false as 1 and 0.
func floatValue(f *painless.Field, raw any) (any, []string) {
	var x float64
	switch v := raw.(type) {
	case bool:
		if v {
			x = 1
		}
	case json.Number:
		if isIntNumber(v) {
			n, _ := new(big.Float).SetString(string(v))
			if x, _ = n.Float64(); math.IsInf(x, 0) {
				return nil, []string{msgFloatOverflow}
			}
		} else if parsed, err := strconv.ParseFloat(string(v), 64); err == nil {
			x = parsed
		} else {
			// Python's json reads 1e400 as infinity, which is refused below.
			x = math.Inf(1)
		}
	case string:
		if utf8.RuneCountInString(v) > maxStringLength {
			return nil, []string{msgStringTooLarge}
		}
		s := strings.TrimSpace(v)
		if !pythonFloatPattern.MatchString(s) {
			return nil, []string{msgInvalidNumber}
		}
		parsed, err := strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64)
		if err != nil {
			return nil, []string{msgInvalidNumber}
		}
		x = parsed
	default:
		return nil, []string{msgInvalidNumber}
	}
	if math.IsInf(x, 0) || math.IsNaN(x) {
		return nil, []string{msgInvalidNumber}
	}
	if f.Type == schema.TypeReal && math.Abs(x) > math.MaxFloat32 {
		// Postgres would refuse it; Django answers that with a 500.
		return nil, []string{msgInvalidNumber}
	}
	return x, nil
}

// booleanValue is DRF's BooleanField: true and false, its words, and the
// numbers 1 and 0.
func booleanValue(f *painless.Field, raw any) (any, []string) {
	switch v := raw.(type) {
	case bool:
		return v, nil
	case string:
		switch {
		case trueStrings[v]:
			return true, nil
		case falseStrings[v]:
			return false, nil
		case f.Null && nullStrings[v]:
			return nil, nil
		}
	case json.Number:
		// In Python, 1 == 1.0 == True and 0 == 0.0 == False.
		if x, err := strconv.ParseFloat(string(v), 64); err == nil {
			switch x {
			case 1:
				return true, nil
			case 0:
				return false, nil
			}
		}
	}
	return nil, []string{msgInvalidBoolean}
}

// The ISO 8601 forms Django's parse_datetime reads: its datetime_re, and a
// date alone, which Python's fromisoformat reads as midnight.
var (
	dateTimePattern = regexp.MustCompile(`^([0-9]{4})-([0-9]{1,2})-([0-9]{1,2})[T ]([0-9]{1,2}):([0-9]{1,2})` +
		`(?::([0-9]{1,2})(?:[.,]([0-9]{1,6})[0-9]{0,6})?)?\s*(Z|[+-][0-9]{2}(?::?[0-9]{2})?)?$`)
	datePattern = regexp.MustCompile(`^([0-9]{4})-([0-9]{2})-([0-9]{2})$`)
)

// dayPattern is Django's date_re, which parse_date falls back to when
// Python's date.fromisoformat refuses a string: it also reads 2026-1-2.
var dayPattern = regexp.MustCompile(`^([0-9]{4})-([0-9]{1,2})-([0-9]{1,2})$`)

// parseDate reads a date as DRF's DateField does with Django's parse_date:
// YYYY-MM-DD, with one-digit months and days allowed, naming a date that
// exists.
func parseDate(s string) (painless.Date, bool) {
	m := dayPattern.FindStringSubmatch(s)
	if m == nil {
		return painless.Date{}, false
	}
	year, _ := strconv.Atoi(m[1])
	month, _ := strconv.Atoi(m[2])
	day, _ := strconv.Atoi(m[3])
	d := painless.Date{Year: year, Month: time.Month(month), Day: day}
	return d, d.IsValid()
}

// parseDateTime reads an ISO 8601 datetime, as DRF's DateTimeField does. A
// time without an offset is in UTC.
func parseDateTime(s string) (time.Time, bool) {
	var parts []string
	if m := dateTimePattern.FindStringSubmatch(s); m != nil {
		parts = m[1:]
	} else if m := datePattern.FindStringSubmatch(s); m != nil {
		parts = append(m[1:], "0", "0", "", "", "")
	} else {
		return time.Time{}, false
	}
	num := func(i int) int {
		n, _ := strconv.Atoi(parts[i])
		return n
	}
	year, month, day, hour, minute, second := num(0), num(1), num(2), num(3), num(4), num(5)
	micro := 0
	if parts[6] != "" {
		micro, _ = strconv.Atoi(parts[6] + strings.Repeat("0", 6-len(parts[6])))
	}
	loc := time.UTC
	if tz := parts[7]; tz != "" && tz != "Z" {
		digits := strings.ReplaceAll(tz[1:], ":", "")
		hours, _ := strconv.Atoi(digits[:2])
		minutes := 0
		if len(digits) == 4 {
			minutes, _ = strconv.Atoi(digits[2:])
		}
		offset := hours*3600 + minutes*60
		if hours > 23 || minutes > 59 {
			return time.Time{}, false
		}
		if tz[0] == '-' {
			offset = -offset
		}
		loc = time.FixedZone("", offset)
	}
	if month < 1 || month > 12 || hour > 23 || minute > 59 || second > 59 {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, hour, minute, second, micro*1000, loc)
	if t.Day() != day {
		return time.Time{}, false // such as February 30
	}
	return t.UTC(), true
}

// relatedID reads a related object's primary key as DRF's
// PrimaryKeyRelatedField and Django's int() lookups do: an integer, a
// float (truncated) or a string of digits. It returns the id, or the
// message of a value that can't be a key. A value no row can have, such as
// one beyond int64, gives id 0.
func relatedID(raw any) (id int64, msg string) {
	switch v := raw.(type) {
	case string:
		n, ok := pythonInt(v)
		if !ok {
			return 0, fmt.Sprintf(msgIncorrectType, "str")
		}
		return bigToID(n), ""
	case json.Number:
		if isIntNumber(v) {
			n, _ := new(big.Int).SetString(string(v), 10)
			return bigToID(n), ""
		}
		x, err := strconv.ParseFloat(string(v), 64)
		if err != nil || math.Abs(x) >= math.MaxInt64 {
			return 0, ""
		}
		return int64(x), ""
	default:
		return 0, fmt.Sprintf(msgIncorrectType, pythonType(raw))
	}
}

func bigToID(n *big.Int) int64 {
	if !n.IsInt64() {
		return 0
	}
	return n.Int64()
}

// pkValue prints a related key as DRF's does_not_exist message shows it,
// with Python's str().
func pkValue(raw any) string {
	switch v := raw.(type) {
	case string:
		return v
	case json.Number:
		return pythonNumber(v)
	default:
		return fmt.Sprint(v)
	}
}

// isIntNumber reports whether a JSON number is an integer to Python's json,
// which reads 5 as int and 5.0 or 5e0 as float.
func isIntNumber(n json.Number) bool {
	return !strings.ContainsAny(string(n), ".eE")
}

// pythonNumber prints a JSON number as Python's str() prints it once
// Python's json has read it: 5 as 5, 5.0 as 5.0, 1e16 as 1e+16.
func pythonNumber(n json.Number) string {
	if isIntNumber(n) {
		if i, ok := new(big.Int).SetString(string(n), 10); ok {
			return i.String()
		}
		return string(n)
	}
	x, err := strconv.ParseFloat(string(n), 64)
	if err != nil {
		return "inf" // too large for a float: Python's json reads infinity
	}
	return pythonFloat(x)
}

// pythonFloat prints x as Python's repr() does.
func pythonFloat(x float64) string {
	switch {
	case math.IsInf(x, 1):
		return "inf"
	case math.IsInf(x, -1):
		return "-inf"
	case math.IsNaN(x):
		return "nan"
	}
	sci := strconv.FormatFloat(x, 'e', -1, 64) // such as 1.5e-05, as Python writes it
	exp, _ := strconv.Atoi(sci[strings.IndexByte(sci, 'e')+1:])
	if exp < -4 || exp >= 16 {
		return sci
	}
	fixed := strconv.FormatFloat(x, 'f', -1, 64)
	if !strings.Contains(fixed, ".") {
		fixed += ".0"
	}
	return fixed
}

// pythonType names the Python type Python's json reads a JSON value as, for
// DRF's messages that name it.
func pythonType(v any) string {
	switch v := v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case json.Number:
		if isIntNumber(v) {
			return "int"
		}
		return "float"
	case []any:
		return "list"
	case map[string]any:
		return "dict"
	default:
		return fmt.Sprintf("%T", v)
	}
}
