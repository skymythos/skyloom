package operation

import (
	"regexp"
	"time"

	"github.com/dlclark/regexp2"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

func compileSchemaRegexp(pattern string) (jsonschema.Regexp, error) {
	if compiled, err := regexp.Compile(pattern); err == nil {
		return compiled, nil
	}
	compiled, err := regexp2.Compile(pattern, regexp2.ECMAScript)
	if err != nil {
		return nil, err
	}
	// OpenAPI 允许前后查找；限制求值时间，超时按不匹配处理。
	compiled.MatchTimeout = 100 * time.Millisecond
	return schemaRegexp{compiled}, nil
}

type schemaRegexp struct {
	*regexp2.Regexp
}

func (compiled schemaRegexp) MatchString(value string) bool {
	matched, err := compiled.Regexp.MatchString(value)
	return err == nil && matched
}
