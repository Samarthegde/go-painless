package rest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/schema"
)

// maxBodyBytes is the largest request body read: Django's default
// DATA_UPLOAD_MAX_MEMORY_SIZE, 2.5 MiB.
const maxBodyBytes = 2621440

// readData reads the request body as DRF's request.data does with only its
// JSONParser: nil for an empty body or one without a Content-Type, and the
// decoded JSON otherwise, numbers kept as json.Number. A body of another
// media type is refused with 415, malformed JSON with 400.
func readData(req *http.Request) (any, error) {
	body, err := io.ReadAll(http.MaxBytesReader(nil, req.Body, maxBodyBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return nil, APIError{Status: http.StatusRequestEntityTooLarge,
			Detail: fmt.Sprintf("Request body exceeded %d bytes.", maxBodyBytes)}
	}
	if err != nil {
		return nil, fmt.Errorf("painless: reading the request body: %w", err)
	}
	contentType := req.Header.Get("Content-Type")
	if len(body) == 0 || contentType == "" {
		return nil, nil
	}
	if mediaType, _, err := mime.ParseMediaType(contentType); err != nil || mediaType != "application/json" {
		return nil, APIError{Status: http.StatusUnsupportedMediaType,
			Detail: fmt.Sprintf("Unsupported media type \"%s\" in request.", contentType)}
	}
	if !utf8.Valid(body) {
		return nil, parseError("invalid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var data any
	err = dec.Decode(&data)
	if err == nil && len(bytes.TrimLeft(body[dec.InputOffset():], " \t\r\n")) == 0 {
		return data, nil
	}
	// The body is not exactly one JSON value. json.Unmarshal names the
	// problem as Go does elsewhere ("unexpected end of JSON input",
	// "invalid character 'x' after top-level value"), where the Decoder
	// says "unexpected EOF" or nothing at all for trailing data; only a
	// bad body is read this second time.
	if unmarshalErr := json.Unmarshal(body, new(any)); unmarshalErr != nil {
		err = unmarshalErr
	}
	return nil, parseError(err.Error())
}

// parseError is DRF's ParseError for a body that isn't JSON. The message
// after the dash is Go's decoder's, not Python's.
func parseError(msg string) error {
	return APIError{Status: http.StatusBadRequest, Detail: "JSON parse error - " + msg}
}

// asObject returns request data as the JSON object a serializer reads, or
// DRF's errors for no data and for data that isn't an object.
func asObject(data any) (map[string]any, error) {
	switch v := data.(type) {
	case nil:
		return nil, FieldError(NonFieldErrors, "No data provided")
	case map[string]any:
		return v, nil
	default:
		return nil, FieldError(NonFieldErrors, fmt.Sprintf("Invalid data. Expected a dictionary, but got %s.", pythonType(data)))
	}
}

// fieldValue is the validated input of one field.
type fieldValue struct {
	field *painless.Field
	// value is the Go value: string, int64, float64, bool, time.Time or
	// painless.Date; an int64 id for a foreign key; []int64 for a
	// many-to-many field; nil for NULL.
	value any
}

// toInternal validates data, a request's JSON object, against the plan's
// writable fields, like DRF's to_internal_value: it converts each field sent,
// reports a missing required field unless partial (a PATCH), and checks that
// related ids exist and unique values are not taken by a row other than the
// one with id instanceID (0 for a new object). Keys that aren't writable
// fields are ignored. Every field's error is reported together, as a
// *ValidationErrors returned with the values of the fields that are valid,
// so their Validate<Field> hooks can still run; any other error is a
// database failure.
func (p *serializerPlan) toInternal(r *Request, data map[string]any, partial bool, instanceID int64) ([]fieldValue, error) {
	var values []fieldValue
	invalid := &ValidationErrors{}
	fail := func(f *painless.Field, msgs ...string) {
		invalid.merge(&ValidationErrors{Fields: map[string][]string{f.Name: msgs}})
	}
	for _, sf := range p.fields {
		f := sf.Field
		if sf.readOnly {
			continue
		}
		raw, sent := data[f.Name]
		switch {
		case !sent:
			if !partial && requiredField(f) {
				fail(f, msgRequired)
			}
			continue
		case raw == nil:
			if !f.Null {
				fail(f, msgNull)
				continue
			}
			values = append(values, fieldValue{field: f})
			continue
		}
		var value any
		var msgs []string
		var err error
		switch f.Type {
		case schema.TypeForeignKey:
			value, msgs, err = foreignKeyValue(r, f, raw)
		case schema.TypeManyToMany:
			value, msgs, err = manyToManyValue(r, f, raw)
		default:
			value, msgs = toInternalValue(f, raw)
		}
		if err != nil {
			return nil, err
		}
		if len(msgs) > 0 {
			fail(f, msgs...)
			continue
		}
		if f.Unique && value != nil {
			taken, err := p.taken(r, instanceID, []*painless.Field{f}, []any{value})
			if err != nil {
				return nil, err
			}
			if taken {
				fail(f, uniqueMessage(p.info, f))
				continue
			}
		}
		values = append(values, fieldValue{field: f, value: value})
	}
	if len(invalid.Fields) > 0 {
		return values, invalid
	}
	return values, nil
}

// checkUniqueTogether checks each unique_together set whose fields the
// plan all writes, against obj, the model struct with the input applied,
// like DRF's UniqueTogetherValidator. A set with a NULL value is not
// checked, since NULLs never collide.
func (p *serializerPlan) checkUniqueTogether(r *Request, obj reflect.Value, instanceID int64) error {
	writable := map[string]bool{}
	for _, f := range p.fields {
		writable[f.Name] = !f.readOnly
	}
	for _, set := range p.info.UniqueTogether {
		if slices.ContainsFunc(set, func(n string) bool { return !writable[n] }) {
			continue
		}
		fields := make([]*painless.Field, len(set))
		args := make([]any, len(set))
		null := false
		for i, name := range set {
			fields[i] = p.info.Field(name)
			args[i], null = columnValue(fields[i], obj.FieldByIndex(fields[i].Index))
			if null {
				break
			}
		}
		if null {
			continue
		}
		taken, err := p.taken(r, instanceID, fields, args)
		if err != nil {
			return err
		}
		if taken {
			return FieldError(NonFieldErrors, uniqueTogetherMessage(set))
		}
	}
	return nil
}

// columnValue returns the value field f stores from fv, and whether it is
// NULL.
func columnValue(f *painless.Field, fv reflect.Value) (any, bool) {
	if f.Type == schema.TypeForeignKey {
		id := fv.FieldByName("ID").Int()
		return id, id == 0
	}
	if fv.Kind() == reflect.Pointer {
		if fv.IsNil() {
			return nil, true
		}
		fv = fv.Elem()
	}
	return fv.Interface(), false
}

// taken reports whether a row other than instanceID already has values in
// fields, compared exactly, as Django's unique checks do.
func (p *serializerPlan) taken(r *Request, instanceID int64, fields []*painless.Field, values []any) (bool, error) {
	conds := make([]string, len(fields))
	for i, f := range fields {
		conds[i] = fmt.Sprintf("%s = $%d", pgx.Identifier{f.Column}.Sanitize(), i+1)
	}
	sql := fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM %s WHERE %s AND id <> $%d)",
		pgx.Identifier{p.info.Table}.Sanitize(), strings.Join(conds, " AND "), len(fields)+1)
	var exists bool
	if err := r.DB.QueryRow(r.Context(), sql, append(values, instanceID)...).Scan(&exists); err != nil {
		return false, fmt.Errorf("painless: checking unique values of %s: %w", p.info.Label(), err)
	}
	return exists, nil
}

// uniqueMessage is Django's unique error as DRF's ModelSerializer words it,
// such as "product with this title already exists.".
func uniqueMessage(info *painless.ModelInfo, f *painless.Field) string {
	return fmt.Sprintf("%s with this %s already exists.", verboseName(info.Name), f.VerboseName)
}

// uniqueTogetherMessage is DRF's UniqueTogetherValidator message.
func uniqueTogetherMessage(set []string) string {
	return fmt.Sprintf("The fields %s must make a unique set.", strings.Join(set, ", "))
}

// verboseName is Django's default verbose_name of a model, from
// camel_case_to_spaces: OrderItem is "order item". A capital starts a word
// when it follows a lowercase letter, or when the next letter isn't a
// capital, so HTTPServer is "http server".
func verboseName(name string) string {
	runes := []rune(name)
	var b strings.Builder
	for i, r := range runes {
		if unicode.IsUpper(r) {
			afterLower := i > 0 && unicode.IsLower(runes[i-1])
			beforeLower := i+1 < len(runes) && !unicode.IsUpper(runes[i+1])
			if afterLower || beforeLower {
				b.WriteByte(' ')
			}
		}
		b.WriteRune(r)
	}
	return strings.ToLower(strings.TrimSpace(b.String()))
}

// foreignKeyValue reads a foreign key's id, as DRF's PrimaryKeyRelatedField
// does, and checks that the related row exists.
func foreignKeyValue(r *Request, f *painless.Field, raw any) (any, []string, error) {
	if _, isBool := raw.(bool); isBool {
		return nil, []string{fmt.Sprintf(msgIncorrectType, "bool")}, nil
	}
	id, msg := relatedID(raw)
	if msg != "" {
		return nil, []string{msg}, nil
	}
	existing, err := existingIDs(r, f.Related, []int64{id})
	if err != nil {
		return nil, nil, err
	}
	if !existing[id] {
		return nil, []string{fmt.Sprintf(msgDoesNotExist, pkValue(raw))}, nil
	}
	return id, nil, nil
}

// manyToManyValue reads a many-to-many field's list of ids, as DRF's
// ManyRelatedField does: a list, not empty unless the field is blank, of
// ids that exist. Like DRF, it reports the first item that fails. Unlike
// Python, which iterates an object's keys, it refuses a JSON object as not
// a list.
func manyToManyValue(r *Request, f *painless.Field, raw any) (any, []string, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, []string{fmt.Sprintf(msgNotAList, pythonType(raw))}, nil
	}
	if len(items) == 0 && !f.Blank {
		return nil, []string{msgEmptyList}, nil
	}
	ids := make([]int64, len(items))
	msgs := make([]string, len(items))
	for i, item := range items {
		_, isBool := item.(bool)
		switch {
		case item == nil:
			msgs[i] = msgNull
		case isBool:
			msgs[i] = fmt.Sprintf(msgIncorrectType, "bool")
		default:
			ids[i], msgs[i] = relatedID(item)
		}
	}
	// Only the items before the first unreadable one need to exist for
	// the reported error to be the first in the list.
	firstBad := slices.IndexFunc(msgs, func(m string) bool { return m != "" })
	toCheck := ids
	if firstBad >= 0 {
		toCheck = ids[:firstBad]
	}
	existing, err := existingIDs(r, f.Related, toCheck)
	if err != nil {
		return nil, nil, err
	}
	for i, item := range items {
		if msgs[i] != "" {
			return nil, []string{msgs[i]}, nil
		}
		if !existing[ids[i]] {
			return nil, []string{fmt.Sprintf(msgDoesNotExist, pkValue(item))}, nil
		}
	}
	return ids, nil, nil
}

// existingIDs returns which of ids are rows of model m, in one query. 0 is
// never a row.
func existingIDs(r *Request, m *painless.ModelInfo, ids []int64) (map[int64]bool, error) {
	ids = slices.DeleteFunc(slices.Clone(ids), func(id int64) bool { return id == 0 })
	found := map[int64]bool{}
	if len(ids) == 0 {
		return found, nil
	}
	sql := "SELECT id FROM " + pgx.Identifier{m.Table}.Sanitize() + " WHERE id = ANY($1)"
	rows, err := r.DB.Query(r.Context(), sql, ids)
	if err != nil {
		return nil, fmt.Errorf("painless: checking %s ids: %w", m.Label(), err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("painless: checking %s ids: %w", m.Label(), err)
		}
		found[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("painless: checking %s ids: %w", m.Label(), err)
	}
	return found, nil
}

// setField stores a validated value in its field of the model struct obj.
// Many-to-many values are not stored here: their links are set once the
// object is saved.
func setField(obj reflect.Value, v fieldValue) error {
	fv := obj.FieldByIndex(v.field.Index)
	if v.field.Type == schema.TypeForeignKey {
		id, _ := v.value.(int64) // nil, NULL, is 0
		fv.FieldByName("ID").SetInt(id)
		return nil
	}
	if fv.Kind() == reflect.Pointer {
		if v.value == nil {
			fv.SetZero()
			return nil
		}
		fv.Set(reflect.New(fv.Type().Elem()))
		fv = fv.Elem()
	}
	switch x := v.value.(type) {
	case string:
		fv.SetString(x)
	case int64:
		fv.SetInt(x)
	case float64:
		fv.SetFloat(x)
	case bool:
		fv.SetBool(x)
	case time.Time, painless.Date:
		fv.Set(reflect.ValueOf(x))
	default:
		return fmt.Errorf("painless: field %s can't hold a %T", v.field.Name, v.value)
	}
	return nil
}
