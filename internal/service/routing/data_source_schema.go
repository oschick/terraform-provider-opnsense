package routing

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	rschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
)

// lookupSchema derives the schema of a by-name data source from the matching
// resource schema, so the two can't drift: `name` becomes the required
// argument, every other attribute is computed. The description replaces the
// resource's.
func lookupSchema(description string, res rschema.Schema) schema.Schema {
	attrs := make(map[string]schema.Attribute, len(res.Attributes))
	for name, a := range res.Attributes {
		attrs[name] = lookupAttribute(name, a)
	}
	return schema.Schema{MarkdownDescription: description, Attributes: attrs}
}

func lookupAttribute(name string, a rschema.Attribute) schema.Attribute {
	required := name == "name"
	switch a := a.(type) {
	case rschema.StringAttribute:
		return schema.StringAttribute{MarkdownDescription: a.MarkdownDescription, Required: required, Computed: !required}
	case rschema.BoolAttribute:
		return schema.BoolAttribute{MarkdownDescription: a.MarkdownDescription, Computed: true}
	case rschema.Int64Attribute:
		return schema.Int64Attribute{MarkdownDescription: a.MarkdownDescription, Computed: true}
	case rschema.SetNestedAttribute:
		nested := make(map[string]schema.Attribute, len(a.NestedObject.Attributes))
		for n, na := range a.NestedObject.Attributes {
			nested[n] = lookupAttribute(n, na)
		}
		return schema.SetNestedAttribute{
			MarkdownDescription: a.MarkdownDescription,
			Computed:            true,
			NestedObject:        schema.NestedAttributeObject{Attributes: nested},
		}
	}
	panic(fmt.Sprintf("lookupSchema: unsupported attribute type %T for %q", a, name))
}
