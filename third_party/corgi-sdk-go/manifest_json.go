package corgi

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type crObject = map[string]any

var errManifest = errors.New("invalid manifest")

func crCanonical(v any, key string, schema bool) (string, error) {
	return encodeManifest(v, key, schema, true)
}

func textSHA256(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func crHash(s string) string     { return "sha256:" + textSHA256(s) }

func crQuote(s string) string {
	// JSON marshaling escapes HTML and line separators even where literal UTF-8 is shorter.
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		if r < 32 || r == '"' || r == '\\' {
			enc, _ := json.Marshal(string(r))
			b.Write(enc[1 : len(enc)-1])
		} else {
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func encodeManifest(v any, key string, schema, normalize bool) (string, error) {
	schema = schema || key == "inputSchema" || key == "outputSchema" || key == "parameters"
	switch x := v.(type) {
	case crObject:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for i, k := range keys {
			value, err := encodeManifest(x[k], k, schema, normalize)
			if err != nil {
				return "", err
			}
			keys[i] = crQuote(k) + ":" + value
		}
		return "{" + strings.Join(keys, ",") + "}", nil
	case []any:
		items := make([]string, len(x))
		for i, item := range x {
			value, err := encodeManifest(item, "", schema, normalize)
			if err != nil {
				return "", err
			}
			items[i] = value
		}
		if normalize && !schema {
			switch key {
			case "agents", "resources", "requiredSkills", "optionalSkills", "requiredTools", "requiredCapabilities", "skills", "members":
				slices.Sort(items)
			}
		}
		return "[" + strings.Join(items, ",") + "]", nil
	case string:
		return crQuote(x), nil
	case json.Number:
		if !normalize {
			return x.String(), nil
		}
		return decimal(x)
	case bool:
		return fmt.Sprint(x), nil
	case nil:
		if schema || !normalize {
			return "null", nil
		}
	}
	return "", errManifest
}

var jsonDecimal = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// Move the decimal point using the original digits. Never allocate a power
// of ten or round through binary floating point, even for huge exponents.
func decimal(n json.Number) (string, error) {
	s := n.String()
	if !jsonDecimal.MatchString(s) {
		return "", errManifest
	}
	s, neg := strings.CutPrefix(s, "-")
	mantissa, exp, _ := strings.Cut(strings.ToLower(s), "e")
	whole, frac, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimLeft(whole+frac, "0")
	if digits == "" {
		return "0", nil
	}
	point := len(digits) - len(frac)
	if exp != "" {
		e, err := strconv.ParseInt(exp, 10, 32)
		if err != nil || e > manifestBytes || e < -manifestBytes {
			return "", errManifest
		}
		point += int(e)
	}
	digits = strings.TrimRight(digits, "0")
	if point > 16 || len(digits)-point > 6 {
		return "", errManifest
	}
	switch {
	case point <= 0:
		s = "0." + strings.Repeat("0", -point) + digits
	case point >= len(digits):
		s = digits + strings.Repeat("0", point-len(digits))
	default:
		s = digits[:point] + "." + digits[point:]
	}
	if point == 16 && s > "9007199254740991" {
		return "", errManifest
	}
	if neg {
		s = "-" + s
	}
	return s, nil
}
