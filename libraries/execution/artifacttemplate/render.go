// Package artifacttemplate renders data-only Mustache templates shared by the
// control plane and Harness. It never resolves partials from the filesystem.
package artifacttemplate

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"

	"github.com/cbroglie/mustache"
)

var ErrTemplate = errors.New("invalid artifact Mustache template")
var ErrContext = errors.New("invalid artifact template context")

type partials map[string]string

func (p partials) Get(name string) (string, error) {
	s, ok := p[name]
	if !ok {
		return "", ErrTemplate
	}
	return s, nil
}

// Text uses standard Mustache escaping. Configuration callers can select raw
// string interpolation; JSON callers should use JSON to preserve JSON syntax.
func Text(source string, context json.RawMessage, raw bool, includes map[string]string) (string, error) {
	var data any
	if decode(context, &data) != nil {
		return "", ErrContext
	}
	tmpl, err := parse(source, raw, includes, map[string]bool{}, nil)
	if err != nil {
		return "", err
	}
	out, err := boundedRender(tmpl, data)
	if err != nil {
		return "", ErrTemplate
	}
	return out, nil
}

func parse(source string, raw bool, includes map[string]string, stack map[string]bool, refs map[string]bool) (*mustache.Template, error) {
	tmpl, err := mustache.ParseStringPartialsRaw(source, partials(includes), raw)
	if err != nil {
		return nil, ErrTemplate
	}
	var visit func([]mustache.Tag) error
	visit = func(tags []mustache.Tag) error {
		for _, tag := range tags {
			if tag.Type() == mustache.Partial {
				name := tag.Name()
				content, ok := includes[name]
				if !ok || stack[name] || len(stack) > 32 {
					return ErrTemplate
				}
				stack[name] = true
				_, err := parse(content, raw, includes, stack, refs)
				delete(stack, name)
				if err != nil {
					return err
				}
			} else {
				if refs != nil {
					refs[tag.Name()] = true
				}
				if tag.Type() == mustache.Section || tag.Type() == mustache.InvertedSection {
					if err := visit(tag.Tags()); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	if err := visit(tmpl.Tags()); err != nil {
		return nil, err
	}
	return tmpl, nil
}

// ReferencesJSON validates each string template and returns its parsed tag
// names, including sections. JSON object keys are structural, never templates.
func ReferencesJSON(source json.RawMessage) ([]string, error) {
	refs := map[string]bool{}
	_, err := walkJSON(source, func(s string) (string, error) { _, e := parse(s, true, nil, map[string]bool{}, refs); return s, e })
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(refs))
	for n := range refs {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, nil
}

func JSON(source, context json.RawMessage) (json.RawMessage, error) {
	var data any
	if decode(context, &data) != nil {
		return nil, ErrContext
	}
	return walkJSON(source, func(s string) (string, error) {
		tmpl, err := parse(s, true, nil, map[string]bool{}, nil)
		if err != nil {
			return "", err
		}
		out, err := boundedRender(tmpl, data)
		if err != nil {
			return "", ErrTemplate
		}
		return out, nil
	})
}

func walkJSON(source json.RawMessage, render func(string) (string, error)) (json.RawMessage, error) {
	var value any
	if decode(source, &value) != nil {
		return nil, ErrTemplate
	}
	var walk func(any) (any, error)
	walk = func(v any) (any, error) {
		switch x := v.(type) {
		case string:
			return render(x)
		case []any:
			for i, n := range x {
				r, e := walk(n)
				if e != nil {
					return nil, e
				}
				x[i] = r
			}
		case map[string]any:
			for k, n := range x {
				if strings.Contains(k, "{{") {
					return nil, ErrTemplate
				}
				r, e := walk(n)
				if e != nil {
					return nil, e
				}
				x[k] = r
			}
		}
		return v, nil
	}
	result, err := walk(value)
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

// ReferencesText returns parsed tag names without reading external partials.
func ReferencesText(source string) ([]string, error) {
	refs := map[string]bool{}
	if _, err := parse(source, true, nil, map[string]bool{}, refs); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(refs))
	for name := range refs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

type limitedBuffer struct {
	bytes.Buffer
	exceeded bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 8<<20 {
		b.exceeded = true
		return 0, ErrTemplate
	}
	return b.Buffer.Write(p)
}
func boundedRender(tmpl *mustache.Template, data any) (string, error) {
	var output limitedBuffer
	if err := tmpl.FRender(&output, data); err != nil || output.exceeded {
		return "", ErrTemplate
	}
	return output.String(), nil
}

func decode(source []byte, value *any) error {
	decoder := json.NewDecoder(bytes.NewReader(source))
	decoder.UseNumber()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return ErrContext
	}
	return nil
}
