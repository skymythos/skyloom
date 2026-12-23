// Package decode implements strict transport decoding shared by HTTP handlers.
package decode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	DefaultBodyLimit = 1 << 20
	DefaultPage      = 1
	DefaultSize      = 20
	MaxSize          = 100
)

var (
	ErrInvalidJSON            = errors.New("invalid JSON body")
	ErrUnsupportedContentType = errors.New("unsupported content type")
	ErrBodyTooLarge           = errors.New("request body too large")
	ErrUnknownQueryParameter  = errors.New("unknown query parameter")
	ErrRepeatedQueryParameter = errors.New("repeated scalar query parameter")
	ErrMissingQueryParameter  = errors.New("missing required query parameter")
	ErrInvalidQuery           = errors.New("invalid query")
	ErrInvalidPagination      = errors.New("invalid pagination")
)

// JSON 使用严格 JSONBody 契约解码强类型请求体并返回结构值。
func JSON[T any](request *http.Request, maxBytes int64) (T, error) {
	var target T
	err := JSONBody(request, &target, maxBytes)
	return target, err
}

// JSONMaxBytes 在不强制要求 Content-Type 头的前提下，按严格单对象、禁止未知字段与体积上限解码请求体。
func JSONMaxBytes[T any](writer http.ResponseWriter, request *http.Request, maxBytes int64) (T, error) {
	var target T
	if request == nil || request.Body == nil {
		return target, ErrInvalidJSON
	}
	if maxBytes <= 0 {
		maxBytes = DefaultBodyLimit
	}
	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&target); err != nil {
		return target, fmt.Errorf("%w: %w", ErrInvalidJSON, err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return target, ErrInvalidJSON
	}
	return target, nil
}

// JSONBody decodes one JSON value, rejects unknown fields and rejects a second
// JSON value. Handlers map these stable errors to their response Faults.
func JSONBody(request *http.Request, target any, maxBytes int64) error {
	if request == nil || request.Body == nil || target == nil {
		return ErrInvalidJSON
	}
	if maxBytes <= 0 {
		maxBytes = DefaultBodyLimit
	}
	if !isJSONContentType(request.Header.Get("Content-Type")) {
		return ErrUnsupportedContentType
	}
	body, err := io.ReadAll(io.LimitReader(request.Body, maxBytes+1))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidJSON, err)
	}
	if int64(len(body)) > maxBytes {
		return ErrBodyTooLarge
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidJSON, err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("%w: multiple JSON values", ErrInvalidJSON)
		}
		return fmt.Errorf("%w: %v", ErrInvalidJSON, err)
	}
	return nil
}

func isJSONContentType(value string) bool {
	mediaType, _, err := mime.ParseMediaType(value)
	return err == nil && strings.EqualFold(mediaType, "application/json")
}

// Field describes one OpenAPI-declared query parameter. Generated operation
// code provides this specification; transport handlers do not infer it from
// ad-hoc request structs.
type Field struct {
	Name     string
	Required bool
	Repeated bool
}

// Spec is the complete query contract for one operation.
type Spec struct {
	Fields []Field
}

// Values is a strictly validated query parameter set.
type Values struct {
	values url.Values
}

// Query parses and validates the query string against an operation Spec.
func Query(request *http.Request, spec Spec) (Values, error) {
	if request == nil || request.URL == nil {
		return Values{}, ErrInvalidQuery
	}
	values, err := url.ParseQuery(request.URL.RawQuery)
	if err != nil {
		return Values{}, fmt.Errorf("%w: %v", ErrInvalidQuery, err)
	}
	fields := make(map[string]Field, len(spec.Fields))
	for _, field := range spec.Fields {
		if field.Name == "" {
			return Values{}, fmt.Errorf("%w: empty specification field", ErrInvalidQuery)
		}
		if _, exists := fields[field.Name]; exists {
			return Values{}, fmt.Errorf("%w: duplicate specification field %q", ErrInvalidQuery, field.Name)
		}
		fields[field.Name] = field
	}
	for name, items := range values {
		field, exists := fields[name]
		if !exists {
			return Values{}, fmt.Errorf("%w: %s", ErrUnknownQueryParameter, name)
		}
		if !field.Repeated && len(items) != 1 {
			return Values{}, fmt.Errorf("%w: %s", ErrRepeatedQueryParameter, name)
		}
	}
	for _, field := range spec.Fields {
		if field.Required && strings.TrimSpace(values.Get(field.Name)) == "" {
			return Values{}, fmt.Errorf("%w: %s", ErrMissingQueryParameter, field.Name)
		}
	}
	return Values{values: values}, nil
}

// String returns the validated scalar value. Empty means absent or explicitly
// empty; required-field enforcement happens in Query.
func (values Values) String(name string) string {
	return values.values.Get(name)
}

// Strings returns a copy so callers cannot mutate the validated values.
func (values Values) Strings(name string) []string {
	return append([]string(nil), values.values[name]...)
}

// Pagination returns one-based pagination with the common 1/20 defaults and
// a hard maximum size of 100.
func (values Values) Pagination() (Page, error) {
	page, err := positiveQueryInt(values.String("page"), DefaultPage)
	if err != nil {
		return Page{}, err
	}
	size, err := positiveQueryInt(values.String("size"), DefaultSize)
	if err != nil || size > MaxSize {
		return Page{}, ErrInvalidPagination
	}
	return Page{Page: page, Size: size}, nil
}

func positiveQueryInt(value string, fallback int) (int, error) {
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 1 {
		return 0, ErrInvalidPagination
	}
	return parsed, nil
}

type Page struct {
	Page int
	Size int
}
