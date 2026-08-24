// Package frontmatter parses and writes Obsidian YAML frontmatter.
package frontmatter

import (
	"bytes"
	"fmt"
	"time"

	"gopkg.in/yaml.v3"
)

const managedCreated = "created"
const managedUpdated = "updated"
const managedGeneratedBy = "generated-by"

type Frontmatter struct {
	GeneratedBy string
	Created     time.Time
	Updated     time.Time
	Fields      map[string]any // all other keys, preserved
}

// Parse splits data into frontmatter and body. Missing/invalid frontmatter
// yields an empty Frontmatter with the whole input as body.
func Parse(data []byte) (Frontmatter, []byte, error) {
	fm := Frontmatter{Fields: map[string]any{}}
	body := data
	if !bytes.HasPrefix(data, []byte("---\n")) {
		return fm, body, nil
	}
	rest := data[4:]
	idx := bytes.Index(rest, []byte("\n---\n"))
	if idx < 0 {
		return fm, body, nil // no closing delimiter: treat as plain body
	}
	front := rest[:idx]
	body = rest[idx+5:]

	raw := map[string]any{}
	if err := yaml.Unmarshal(front, &raw); err != nil {
		return fm, body, fmt.Errorf("frontmatter yaml: %w", err)
	}
	if v, ok := raw[managedGeneratedBy]; ok {
		if s, ok := v.(string); ok {
			fm.GeneratedBy = s
		}
		delete(raw, managedGeneratedBy)
	}
	if v, ok := raw[managedCreated]; ok {
		if t, err := parseTime(v); err == nil {
			fm.Created = t
		}
		delete(raw, managedCreated)
	}
	if v, ok := raw[managedUpdated]; ok {
		if t, err := parseTime(v); err == nil {
			fm.Updated = t
		}
		delete(raw, managedUpdated)
	}
	fm.Fields = raw
	return fm, body, nil
}

// Marshal renders frontmatter (managed keys first, then Fields) plus body.
// If there is nothing to render, the frontmatter block is omitted entirely.
func Marshal(fm Frontmatter, body []byte) ([]byte, error) {
	raw := map[string]any{}
	if fm.GeneratedBy != "" {
		raw[managedGeneratedBy] = fm.GeneratedBy
	}
	if !fm.Created.IsZero() {
		raw[managedCreated] = fm.Created.UTC().Format(time.RFC3339)
	}
	if !fm.Updated.IsZero() {
		raw[managedUpdated] = fm.Updated.UTC().Format(time.RFC3339)
	}
	for k, v := range fm.Fields {
		raw[k] = v
	}
	if len(raw) == 0 {
		return bytes.TrimLeft(body, "\n"), nil
	}
	var buf bytes.Buffer
	buf.WriteString("---\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(raw); err != nil {
		return nil, fmt.Errorf("marshal frontmatter: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	buf.WriteString("---\n")
	buf.Write(body)
	return buf.Bytes(), nil
}

// StripGeneratedBy removes only the generated-by key, preserving everything else.
func StripGeneratedBy(data []byte) ([]byte, error) {
	fm, body, err := Parse(data)
	if err != nil {
		return nil, err
	}
	if fm.GeneratedBy == "" {
		return data, nil // nothing to strip
	}
	fm.GeneratedBy = ""
	return Marshal(fm, body)
}

func (fm Frontmatter) Tags() []string {
	v, ok := fm.Fields["tags"]
	if !ok {
		return nil
	}
	var out []string
	switch t := v.(type) {
	case []any:
		for _, e := range t {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
	case string:
		out = append(out, t)
	}
	return out
}

func (fm Frontmatter) Area() string { return strField(fm.Fields, "area") }
func (fm Frontmatter) Topic() string { return strField(fm.Fields, "topic") }

func strField(m map[string]any, key string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// parseTime handles both YAML timestamps (parsed to time.Time by yaml.v3)
// and RFC3339 strings.
func parseTime(v any) (time.Time, error) {
	switch t := v.(type) {
	case time.Time:
		return t, nil
	case string:
		return time.Parse(time.RFC3339, t)
	default:
		return time.Time{}, fmt.Errorf("not a timestamp: %v", v)
	}
}
