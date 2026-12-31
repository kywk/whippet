// Package notice owns every fixed sentence the platform shows to people.
// Each sentence has one stable code, so clients can translate it. Flow control
// uses codes and typed errors, never the sentence.
package notice

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Code string

// Text is one sentence with the code and parameters that produced it.
type Text struct {
	Code    Code           `json:"code"`
	Params  map[string]any `json:"params,omitempty"`
	Message string         `json:"message"`
}

func (c Code) template() string {
	if text, ok := texts[c]; ok {
		return text
	}
	return workerTexts[c]
}

// Text fills the sentence from name and value pairs. Parameters may only hold
// what the sentence itself already reveals.
func (c Code) Text(pairs ...any) Text {
	text := Text{Code: c, Message: c.template()}
	for i := 0; i+1 < len(pairs); i += 2 {
		name := pairs[i].(string)
		if text.Params == nil {
			text.Params = map[string]any{}
		}
		text.Params[name] = pairs[i+1]
		text.Message = strings.ReplaceAll(text.Message, "{"+name+"}", fmt.Sprint(pairs[i+1]))
	}
	return text
}

// Error adds a sentence to a base error without changing how it is classified.
type Error struct {
	Text
	base error
}

func Wrap(base error, code Code) error { return &Error{Text: code.Text(), base: base} }

func (e *Error) Error() string {
	if e.base == nil {
		return e.Message
	}
	return e.base.Error() + ": " + e.Message
}
func (e *Error) Unwrap() error { return e.base }

// Codes lists every code with its sentence.
func Codes() map[Code]string {
	all := maps.Clone(texts)
	maps.Copy(all, workerTexts)
	return all
}

// general error codes have one meaning each, so clients may translate them when
// an error carries no reason. invalid_request and conflict have many causes and
// are left out.
var general = []Code{"unauthorized", "forbidden", "not_found", "internal_error"}

// PublishedCodes is the list clients need a translation for.
func PublishedCodes() []Code {
	return slices.Sorted(slices.Values(append(slices.Collect(maps.Keys(Codes())), general...)))
}

type pattern struct {
	code   Code
	match  *regexp.Regexp
	params []string
}

var placeholder = regexp.MustCompile(`\\\{(\w+)\\\}`)

// Longest first, so a sentence that begins with a shorter one still matches whole.
var workerPatterns = func() []pattern {
	codes := slices.SortedFunc(maps.Keys(workerTexts), func(a, b Code) int {
		return len(workerTexts[b]) - len(workerTexts[a])
	})
	out := make([]pattern, 0, len(codes))
	for _, code := range codes {
		p := pattern{code: code}
		source := regexp.QuoteMeta(workerTexts[code])
		for _, m := range placeholder.FindAllStringSubmatch(source, -1) {
			p.params = append(p.params, m[1])
		}
		p.match = regexp.MustCompile(`^` + placeholder.ReplaceAllString(source, `([0-9]{1,9})`))
		out = append(out, p)
	}
	return out
}()

// FromWorker names the fixed sentences at the start of Worker output. The
// output format is closed to new fields, so older and newer Workers stay
// compatible. Free text is only allowed after the remaining-work label.
func FromWorker(content string) []Text {
	var found []Text
	rest := content
	for rest != "" {
		text, size := matchWorker(rest)
		if size == 0 {
			return nil
		}
		found = append(found, text)
		rest = rest[size:]
		if text.Code == WorkerRemainingWork {
			break
		}
		rest = strings.TrimPrefix(rest, "\n")
	}
	return found
}

func matchWorker(content string) (Text, int) {
	for _, p := range workerPatterns {
		m := p.match.FindStringSubmatch(content)
		if m == nil {
			continue
		}
		pairs := make([]any, 0, 2*len(p.params))
		for i, name := range p.params {
			n, _ := strconv.Atoi(m[i+1])
			pairs = append(pairs, name, n)
		}
		return p.code.Text(pairs...), len(m[0])
	}
	return Text{}, 0
}

// Encode stores notices next to the message. No notices store NULL.
func Encode(notices []Text) any {
	if len(notices) == 0 {
		return nil
	}
	raw, err := json.Marshal(notices)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// List scans stored notices. Rows written before notices existed hold NULL.
type List []Text

func (l *List) Scan(value any) error {
	*l = nil
	switch raw := value.(type) {
	case nil:
		return nil
	case []byte:
		return json.Unmarshal(raw, l)
	case string:
		return json.Unmarshal([]byte(raw), l)
	}
	return fmt.Errorf("unsupported notices type %T", value)
}
