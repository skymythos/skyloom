package emit

import (
	"github.com/coder/acp-go-sdk/cmd/generate/internal/util"
	"slices"
	"sort"
	"strings"

	"github.com/coder/acp-go-sdk/cmd/generate/internal/ir"
	"github.com/coder/acp-go-sdk/cmd/generate/internal/load"
)

// 引用与单元素 allOf 不改变必填字段的类型；否则 serverId 这类别名会漏掉校验。
func validationPropertyType(def *load.Definition, schema *load.Schema) string {
	seen := make(map[*load.Definition]bool)
	for def != nil && !seen[def] {
		seen[def] = true
		if kind := ir.PrimaryType(def); kind != "" {
			return kind
		}
		if name, ok := strings.CutPrefix(def.Ref, "#/$defs/"); ok {
			def = schema.Defs[name]
		} else if len(def.AllOf) == 1 {
			def = def.AllOf[0]
		} else {
			return ""
		}
	}
	return ""
}

func emitValidateJen(f *File, name string, def *load.Definition, schema *load.Schema) {
	if name == "ToolCallUpdate" {
		f.Func().Params(Id("t").Op("*").Id(name)).Id("Validate").Params().Error().Block(
			If(Id("t").Dot("ToolCallId").Op("==").Lit("")).Block(Return(Qual("fmt", "Errorf").Call(Lit("toolCallId is required")))),
			Return(Nil()),
		)
		return
	}
	if def == nil || ir.PrimaryType(def) != "object" {
		return
	}
	if !strings.HasSuffix(name, "Request") && !strings.HasSuffix(name, "Response") && !strings.HasSuffix(name, "Notification") {
		return
	}
	f.Func().Params(Id("v").Op("*").Id(name)).Id("Validate").Params().Error().BlockFunc(func(g *Group) {
		emitRequiredFields(g, name, def, schema)
		g.Return(Nil())
	})
}

func emitRequiredFields(g *Group, name string, def *load.Definition, schema *load.Schema) {
	keys := slices.Clone(def.Required)
	sort.Strings(keys)
	for _, property := range keys {
		kind := ir.PrimaryType(def.Properties[property])
		if strings.HasPrefix(name, "UnstableMessageMcp") {
			kind = validationPropertyType(def.Properties[property], schema)
		}
		field := Id("v").Dot(util.ToExportedField(property))
		failure := Return(Qual("fmt", "Errorf").Call(Lit(property + " is required")))
		switch kind {
		case "string":
			g.If(field.Op("==").Lit("")).Block(failure)
		case "array":
			g.If(field.Op("==").Nil()).Block(failure)
		}
	}
}
