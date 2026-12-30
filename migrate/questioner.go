package migrate

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Samarthegde/go-painless/schema"
)

// Questioner answers the autodetector's questions about changes it can't
// judge alone: whether a model or field was renamed, and what to put in
// existing rows when a field becomes required.
type Questioner interface {
	// AskRenameModel asks whether model old was renamed to new.
	AskRenameModel(old, new *ModelState) (bool, error)
	// AskRenameField asks whether field oldName of m was renamed to newName.
	AskRenameField(m *ModelState, oldName, newName string) (bool, error)
	// AskAddDefault asks for a one-off default for existing rows when the
	// non-null field f without a Default is added to m. It returns the value
	// or an error; it never returns nil without an error.
	AskAddDefault(m *ModelState, f Field) (any, error)
	// AskAlterDefault asks for a one-off default for rows holding NULL when
	// the nullable field f of m becomes non-null. nil means leave them.
	AskAlterDefault(m *ModelState, f Field) (any, error)
}

// InteractiveQuestioner asks on Out and reads answers from In, as
// makemigrations does without --noinput.
type InteractiveQuestioner struct {
	in  *bufio.Reader
	out io.Writer
}

// NewInteractiveQuestioner returns a questioner that reads answers from in
// and writes questions to out.
func NewInteractiveQuestioner(in io.Reader, out io.Writer) *InteractiveQuestioner {
	return &InteractiveQuestioner{in: bufio.NewReader(in), out: out}
}

// errNoAnswer is returned when input ends before a question is answered.
var errNoAnswer = errors.New("input ended before the question was answered; run makemigrations --noinput to answer no to renames and refuse missing defaults")

// readLine prints prompt and returns the next line of input, trimmed.
func (q *InteractiveQuestioner) readLine(prompt string) (string, error) {
	if _, err := io.WriteString(q.out, prompt); err != nil {
		return "", err
	}
	line, err := q.in.ReadString('\n')
	if errors.Is(err, io.EOF) && line == "" {
		return "", errNoAnswer
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// askYesNo asks question until the answer is yes, no or empty (no).
func (q *InteractiveQuestioner) askYesNo(question string) (bool, error) {
	for {
		answer, err := q.readLine(question + " [y/N] ")
		if err != nil {
			return false, err
		}
		switch strings.ToLower(answer) {
		case "y", "yes":
			return true, nil
		case "", "n", "no":
			return false, nil
		}
		if _, err := fmt.Fprintln(q.out, "Please answer y or n."); err != nil {
			return false, err
		}
	}
}

// AskRenameModel asks "Was the model catalog.Item renamed to Product? [y/N]".
func (q *InteractiveQuestioner) AskRenameModel(old, new *ModelState) (bool, error) {
	return q.askYesNo(fmt.Sprintf("Was the model %s renamed to %s?", old.Label(), new.Name))
}

// AskRenameField asks "Was product.name renamed to product.title? [y/N]".
func (q *InteractiveQuestioner) AskRenameField(m *ModelState, oldName, newName string) (bool, error) {
	model := strings.ToLower(m.Name)
	return q.askYesNo(fmt.Sprintf("Was %s.%s renamed to %s.%s?", model, oldName, model, newName))
}

// AskAddDefault asks for a one-off default for the rows already in m's
// table. An empty answer quits.
func (q *InteractiveQuestioner) AskAddDefault(m *ModelState, f Field) (any, error) {
	intro := fmt.Sprintf("It is impossible to add a non-nullable field '%s' to %s without specifying a default. "+
		"This is because the database needs something to populate existing rows.\n"+
		"Enter a one-off default for the existing rows (%s), or press Enter to quit and change the model first.\n",
		f.Name, strings.ToLower(m.Name), valueHint(f))
	v, err := q.askValue(intro, f)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, fmt.Errorf("stopped: give %s.%s a default or make it nullable, then run makemigrations again", m.Label(), f.Name)
	}
	return v, nil
}

// AskAlterDefault asks for a one-off default for rows holding NULL. An empty
// answer leaves them, so the migration fails if any row holds NULL.
func (q *InteractiveQuestioner) AskAlterDefault(m *ModelState, f Field) (any, error) {
	intro := fmt.Sprintf("It is impossible to change a nullable field '%s' on %s to non-nullable without providing a default. "+
		"Existing rows may hold NULL.\n"+
		"Enter a one-off default for rows holding NULL (%s), or press Enter to leave them "+
		"(migrate then fails if any row holds NULL, unless you add a RunSQL operation that fills them first).\n",
		f.Name, strings.ToLower(m.Name), valueHint(f))
	return q.askValue(intro, f)
}

// askValue prints intro and reads a value for f until one parses. An empty
// answer returns nil.
func (q *InteractiveQuestioner) askValue(intro string, f Field) (any, error) {
	if _, err := io.WriteString(q.out, intro); err != nil {
		return nil, err
	}
	for {
		answer, err := q.readLine(">>> ")
		if err != nil {
			return nil, err
		}
		if answer == "" {
			return nil, nil
		}
		v, err := ParseOneOffDefault(f, answer)
		if err == nil {
			return v, nil
		}
		if _, err := fmt.Fprintf(q.out, "%v. Please try again.\n", err); err != nil {
			return nil, err
		}
	}
}

// valueHint describes the value a field's one-off default takes.
func valueHint(f Field) string {
	switch f.Type {
	case Varchar, Text:
		return `a quoted string, such as "draft"`
	case BigInt, Integer, SmallInt:
		return "a whole number"
	case Double, Real:
		return "a number"
	case Boolean:
		return "true or false"
	case Timestamp:
		return TimestampNow + ", or a time such as 2026-01-02T15:04:05Z"
	case Date:
		return TimestampNow + " for the day it runs, or a date such as 2026-01-02"
	case ForeignKey:
		return "the id of an existing " + f.To + " row"
	default:
		return string(f.Type)
	}
}

// ParseOneOffDefault reads a one-off default typed at a prompt for field f:
// a Go-quoted string, a number, true or false, for a Timestamp
// TimestampNow or an RFC 3339 time, and for a Date TimestampNow or a date
// such as 2026-01-02.
func ParseOneOffDefault(f Field, s string) (any, error) {
	switch f.Type {
	case Varchar, Text:
		v, err := strconv.Unquote(s)
		if err != nil || !strings.HasPrefix(s, `"`) && !strings.HasPrefix(s, "`") {
			return nil, fmt.Errorf(`%s is not a quoted string such as "draft"`, s)
		}
		if f.Type == Varchar && utf8.RuneCountInString(v) > f.MaxLength {
			return nil, fmt.Errorf("%s is longer than max_length %d", s, f.MaxLength)
		}
		return v, nil
	case BigInt, Integer, SmallInt, ForeignKey:
		bits := map[FieldType]int{Integer: 32, SmallInt: 16}[f.Type]
		if bits == 0 {
			bits = 64
		}
		n, err := strconv.ParseInt(s, 10, bits)
		if err != nil {
			return nil, fmt.Errorf("%s is not a whole number that fits a %s column", s, columnType(f))
		}
		return n, nil
	case Double, Real:
		bits := map[FieldType]int{Double: 64, Real: 32}[f.Type]
		x, err := strconv.ParseFloat(s, bits)
		if err != nil {
			return nil, fmt.Errorf("%s is not a number", s)
		}
		return x, nil
	case Boolean:
		switch strings.ToLower(s) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
		return nil, fmt.Errorf("%s is not true or false", s)
	case Timestamp:
		if strings.EqualFold(s, TimestampNow) {
			return TimestampNow, nil
		}
		if _, err := time.Parse(time.RFC3339, s); err != nil {
			return nil, fmt.Errorf("%s is not %s or a time such as 2026-01-02T15:04:05Z", s, TimestampNow)
		}
		return s, nil
	case Date:
		if strings.EqualFold(s, TimestampNow) {
			return TimestampNow, nil
		}
		if _, err := schema.ParseDate(s); err != nil {
			return nil, fmt.Errorf("%s is not %s or a date such as 2026-01-02", s, TimestampNow)
		}
		return s, nil
	default:
		return nil, fmt.Errorf("a %s field takes no one-off default", f.Type)
	}
}

// NonInteractiveQuestioner answers without asking, as makemigrations
// --noinput does: no model or field was renamed, a missing default for a new
// field is an error, and a field becoming non-null gets no one-off default,
// with a warning written to Out.
type NonInteractiveQuestioner struct {
	Out io.Writer
}

// AskRenameModel answers no.
func (NonInteractiveQuestioner) AskRenameModel(*ModelState, *ModelState) (bool, error) {
	return false, nil
}

// AskRenameField answers no.
func (NonInteractiveQuestioner) AskRenameField(*ModelState, string, string) (bool, error) {
	return false, nil
}

// AskAddDefault refuses to invent a default, with an error naming the field.
func (NonInteractiveQuestioner) AskAddDefault(m *ModelState, f Field) (any, error) {
	return nil, fmt.Errorf("It is impossible to add the non-nullable field '%s' to %s without specifying a default. "+
		"Give %s.%s a default, make it nullable, or run makemigrations without --noinput to enter a one-off default.",
		f.Name, m.Label(), m.Label(), f.Name)
}

// AskAlterDefault leaves rows holding NULL as they are, and warns that the
// migration fails if there are any.
func (q NonInteractiveQuestioner) AskAlterDefault(m *ModelState, f Field) (any, error) {
	_, err := fmt.Fprintf(q.Out, "Warning: %s.%s becomes non-nullable without a one-off default; "+
		"migrate fails if any row holds NULL.\n", m.Label(), f.Name)
	return nil, err
}
