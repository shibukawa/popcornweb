package pwruntime

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// The URI templates of Resources, and the arguments built from a matched URI.
//
// RFC 6570 can describe far more than can be matched back. Expanding a
// template is a function; matching is its inverse, and for most operators the
// inverse is ambiguous. So a Resource may use the two forms whose inverse is
// exact:
//   - a simple path variable, {id}, which never contains '/'
//   - one form-style query block at the end, {?q,limit,cursor}
// A value is percent-decoded once. A query variable may repeat (tags=a&tags=b)
// or be comma-separated (tags=a,b) when its schema says array.

type uriTemplate struct {
	parts []templatePart
	query []string
}

type templatePart struct {
	literal  string
	variable string
}

func parseURITemplate(text string) (uriTemplate, error) {
	var t uriTemplate
	rest := text
	for rest != "" {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			t.parts = append(t.parts, templatePart{literal: rest})
			break
		}
		if open > 0 {
			t.parts = append(t.parts, templatePart{literal: rest[:open]})
		}
		end := strings.IndexByte(rest[open:], '}')
		if end < 0 {
			return uriTemplate{}, fmt.Errorf("URI template %q: unclosed {", text)
		}
		expression := rest[open+1 : open+end]
		rest = rest[open+end+1:]
		if strings.HasPrefix(expression, "?") {
			if rest != "" {
				return uriTemplate{}, fmt.Errorf("URI template %q: a query block must come last", text)
			}
			for _, name := range strings.Split(expression[1:], ",") {
				if !validVariableName(name) {
					return uriTemplate{}, fmt.Errorf("URI template %q: bad variable %q", text, name)
				}
				t.query = append(t.query, name)
			}
			continue
		}
		if !validVariableName(expression) {
			return uriTemplate{}, fmt.Errorf("URI template %q: only {name} and a trailing {?a,b} are supported, not {%s}", text, expression)
		}
		if n := len(t.parts); n > 0 && t.parts[n-1].variable != "" {
			return uriTemplate{}, fmt.Errorf("URI template %q: two variables need literal text between them", text)
		}
		t.parts = append(t.parts, templatePart{variable: expression})
	}
	seen := map[string]bool{}
	for _, name := range t.variables() {
		if seen[name] {
			return uriTemplate{}, fmt.Errorf("URI template %q: variable {%s} appears twice", text, name)
		}
		seen[name] = true
	}
	if strings.ContainsAny(t.literalText(), "?#") {
		return uriTemplate{}, fmt.Errorf("URI template %q: a literal may not contain ? or #", text)
	}
	return t, nil
}

func validVariableName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

func (t uriTemplate) variables() []string {
	var names []string
	for _, part := range t.parts {
		if part.variable != "" {
			names = append(names, part.variable)
		}
	}
	return append(names, t.query...)
}

// HasPathVariables reports whether the template needs values to name a
// single resource. A template with none, only an optional query block, is a
// concrete resource that resources/list can name.
func (t uriTemplate) hasPathVariables() bool {
	for _, part := range t.parts {
		if part.variable != "" {
			return true
		}
	}
	return false
}

func (t uriTemplate) literalText() string {
	var b strings.Builder
	for _, part := range t.parts {
		b.WriteString(part.literal)
	}
	return b.String()
}

func (t uriTemplate) literalLength() int { return len(t.literalText()) }

// ConcreteURI is the template's URI when it has no path variables, without
// its query block.
func (r Resource) ConcreteURI() (string, bool) {
	if r.template.hasPathVariables() {
		return "", false
	}
	return r.template.literalText(), true
}

// match matches a relative URI. matched is false when the URI's shape is not
// this template's. err is set when the shape matched but a value is bad, such
// as an unknown query parameter, so that the caller reports it rather than
// trying the next template.
func (t uriTemplate) match(relative string) (values map[string][]string, matched bool, err error) {
	path, rawQuery, _ := strings.Cut(relative, "?")
	if i := strings.IndexByte(rawQuery, '#'); i >= 0 {
		rawQuery = rawQuery[:i]
	}
	values = map[string][]string{}
	rest := path
	for i, part := range t.parts {
		if part.variable == "" {
			if !strings.HasPrefix(rest, part.literal) {
				return nil, false, nil
			}
			rest = rest[len(part.literal):]
			continue
		}
		end := len(rest)
		if i+1 < len(t.parts) {
			next := t.parts[i+1].literal
			end = strings.Index(rest, next)
			if end < 0 {
				return nil, false, nil
			}
		}
		raw := rest[:end]
		if raw == "" || strings.Contains(raw, "/") {
			return nil, false, nil
		}
		decoded, decodeErr := url.PathUnescape(raw)
		if decodeErr != nil {
			return nil, false, nil
		}
		values[part.variable] = []string{decoded}
		rest = rest[end:]
	}
	if rest != "" {
		return nil, false, nil
	}
	if rawQuery == "" {
		return values, true, nil
	}
	if len(t.query) == 0 {
		return nil, false, nil
	}
	query, parseErr := url.ParseQuery(rawQuery)
	if parseErr != nil {
		return values, true, &ArgumentError{Err: errors.New("malformed query")}
	}
	allowed := map[string]bool{}
	for _, name := range t.query {
		allowed[name] = true
	}
	for name, list := range query {
		if !allowed[name] {
			return values, true, &ArgumentError{Err: fmt.Errorf("unknown query parameter %q", name)}
		}
		values[name] = list
	}
	return values, true, nil
}

// buildArguments turns matched string values into a JSON arguments object.
// The input schema decides each value's JSON type. A string that does not
// parse as the type it should be is passed through as a string, so the binder
// rejects it with the same error a JSON caller would get for the same mistake.
func buildArguments(values map[string][]string, kinds map[string]schemaKind) ([]byte, error) {
	object := make(map[string]json.RawMessage, len(values))
	for name, list := range values {
		kind := kinds[name]
		if kind.base == kindArray {
			var items []json.RawMessage
			for _, value := range list {
				for _, element := range strings.Split(value, ",") {
					items = append(items, coerce(element, kind.items))
				}
			}
			encoded, err := json.Marshal(items)
			if err != nil {
				return nil, err
			}
			object[name] = encoded
			continue
		}
		if len(list) != 1 {
			return nil, &ArgumentError{Err: fmt.Errorf("%s takes one value", name)}
		}
		object[name] = coerce(list[0], kind.base)
	}
	return json.Marshal(object)
}

func coerce(value string, kind kindName) json.RawMessage {
	switch kind {
	case kindInteger:
		// The canonical form, so that "007" or "+5" becomes valid JSON.
		if n, err := strconv.ParseInt(value, 10, 64); err == nil {
			return json.RawMessage(strconv.FormatInt(n, 10))
		}
	case kindNumber:
		if f, err := strconv.ParseFloat(value, 64); err == nil {
			return json.RawMessage(strconv.FormatFloat(f, 'g', -1, 64))
		}
	case kindBoolean:
		if value == "true" || value == "false" {
			return json.RawMessage(value)
		}
	}
	encoded, _ := json.Marshal(value)
	return encoded
}

// The part of a JSON Schema that matching needs: the type of each top-level
// property, and of an array's items.

type kindName uint8

const (
	kindUnknown kindName = iota
	kindString
	kindInteger
	kindNumber
	kindBoolean
	kindArray
	kindObject
)

type schemaKind struct {
	base  kindName
	items kindName
}

func parseObjectSchema(text string) (map[string]schemaKind, error) {
	if text == "" {
		return nil, errors.New("is empty")
	}
	var schema struct {
		Type       json.RawMessage            `json:"type"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal([]byte(text), &schema); err != nil {
		return nil, fmt.Errorf("is not JSON: %w", err)
	}
	if typeName(schema.Type) != "object" {
		return nil, errors.New(`must have "type": "object" at its root`)
	}
	properties := make(map[string]schemaKind, len(schema.Properties))
	for name, raw := range schema.Properties {
		property := nonNullBranch(raw)
		kind := schemaKind{base: kindOf(typeName(property.Type))}
		if kind.base == kindArray {
			kind.items = kindOf(typeName(nonNullBranch(property.Items).Type))
			if kind.items == kindArray || kind.items == kindObject || kind.items == kindUnknown {
				kind.base = kindObject // not something a URI can carry
			}
		}
		properties[name] = kind
	}
	return properties, nil
}

type propertySchema struct {
	Type  json.RawMessage   `json:"type"`
	Items json.RawMessage   `json:"items"`
	AnyOf []json.RawMessage `json:"anyOf"`
}

// nonNullBranch reads a property schema. A pointer field is written by
// tinybind as {"anyOf": [<the type>, {"type": "null"}]}. The branch that is
// not null is the one whose type a URI value is coerced to.
func nonNullBranch(raw json.RawMessage) propertySchema {
	var property propertySchema
	_ = json.Unmarshal(raw, &property)
	if len(property.Type) > 0 || len(property.AnyOf) == 0 {
		return property
	}
	for _, branch := range property.AnyOf {
		var candidate propertySchema
		_ = json.Unmarshal(branch, &candidate)
		if typeName(candidate.Type) != "null" {
			return candidate
		}
	}
	return property
}

// typeName reads a schema's type. A pointer field is written as
// ["integer","null"]; the non-null member is the type that matters.
func typeName(raw json.RawMessage) string {
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return single
	}
	var several []string
	if json.Unmarshal(raw, &several) == nil {
		for _, name := range several {
			if name != "null" {
				return name
			}
		}
	}
	return ""
}

func kindOf(name string) kindName {
	switch name {
	case "string":
		return kindString
	case "integer":
		return kindInteger
	case "number":
		return kindNumber
	case "boolean":
		return kindBoolean
	case "array":
		return kindArray
	case "object":
		return kindObject
	}
	return kindUnknown
}

// ValidateURITemplate reports whether a Resource's URI template uses only the
// forms RegisterResource accepts. pw generate calls it, so a bad template is
// a generation error and not a panic at startup.
func ValidateURITemplate(template string) error {
	_, err := parseURITemplate(template)
	return err
}

// PathTemplate splits the Resource's URI template into its path, written in
// the {name} form OpenAPI uses as well, and the names in its trailing query
// block. It is how the OpenAPI document describes GET /_r/.
func (r Resource) PathTemplate() (path string, query []string) {
	t := r.template
	if len(t.parts) == 0 && len(t.query) == 0 {
		t, _ = parseURITemplate(r.URITemplate)
	}
	var b strings.Builder
	for _, part := range t.parts {
		if part.variable != "" {
			b.WriteString("{" + part.variable + "}")
		} else {
			b.WriteString(part.literal)
		}
	}
	return b.String(), append([]string(nil), t.query...)
}
