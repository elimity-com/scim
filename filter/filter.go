package filter

import (
	"fmt"
	"github.com/elimity-com/scim/schema"
	"github.com/scim2/filter-parser/v2"
)

// resolveAttributePath resolves attrPath against the given schemas and returns the matching schema and attribute.
func resolveAttributePath(schemas []schema.Schema, attrPath filter.AttributePath) (schema.Schema, schema.CoreAttribute, error) {
	if uri := attrPath.URI(); uri != "" {
		var firstErr error
		for _, s := range schemas {
			if s.ID != uri {
				continue
			}
			attr, err := validateAttributePath(s, attrPath)
			if err == nil {
				return s, attr, nil
			}
			if firstErr == nil {
				firstErr = err
			}
		}
		if firstErr != nil {
			return schema.Schema{}, schema.CoreAttribute{}, firstErr
		}
		return schema.Schema{}, schema.CoreAttribute{}, fmt.Errorf("the uri does not match the schema id: %s", uri)
	}

	var firstErr error
	var attrMatchErr error
	for _, s := range schemas {
		attr, err := validateAttributePath(s, attrPath)
		if err == nil {
			return s, attr, nil
		}
		if firstErr == nil {
			firstErr = err
		}
		if attrMatchErr == nil {
			if _, ok := s.Attributes.ContainsAttribute(attrPath.AttributeName); ok {
				// Prefer sub-attribute errors from a matching attribute over missing-attribute errors from other schemas.
				attrMatchErr = err
			}
		}
	}
	if attrMatchErr != nil {
		return schema.Schema{}, schema.CoreAttribute{}, attrMatchErr
	}
	if firstErr != nil {
		return schema.Schema{}, schema.CoreAttribute{}, firstErr
	}
	return schema.Schema{}, schema.CoreAttribute{}, fmt.Errorf(
		"the reference schema does not have an attribute with the name: %s",
		attrPath.AttributeName,
	)
}

// validateAttributePath checks whether the given attribute path is a valid path within the given reference schema.
func validateAttributePath(ref schema.Schema, attrPath filter.AttributePath) (schema.CoreAttribute, error) {
	if uri := attrPath.URI(); uri != "" && uri != ref.ID {
		return schema.CoreAttribute{}, fmt.Errorf("the uri does not match the schema id: %s", uri)
	}

	attr, ok := ref.Attributes.ContainsAttribute(attrPath.AttributeName)
	if !ok {
		return schema.CoreAttribute{}, fmt.Errorf(
			"the reference schema does not have an attribute with the name: %s",
			attrPath.AttributeName,
		)
	}
	// e.g. name.givenName
	//           ^________
	if subAttrName := attrPath.SubAttributeName(); subAttrName != "" {
		if err := validateSubAttribute(attr, subAttrName); err != nil {
			return schema.CoreAttribute{}, err
		}
	}
	return attr, nil
}

// validateExpression checks whether the given expression is a valid expression within the given reference schema.
func validateExpression(ref schema.Schema, e filter.Expression) error {
	return validateExpressionInSchemas([]schema.Schema{ref}, e)
}

// validateExpressionInSchemas checks whether the given expression is valid across the given schemas.
func validateExpressionInSchemas(schemas []schema.Schema, e filter.Expression) error {
	switch e := e.(type) {
	case *filter.ValuePath:
		matchedSchema, attr, err := resolveAttributePath(schemas, e.AttributePath)
		if err != nil {
			return err
		}
		if err := validateExpressionInSchemas(
			[]schema.Schema{{
				ID:         matchedSchema.ID,
				Attributes: attr.SubAttributes(),
			}},
			e.ValueFilter,
		); err != nil {
			return err
		}
		return nil
	case *filter.AttributeExpression:
		_, attr, err := resolveAttributePath(schemas, e.AttributePath)
		if err != nil {
			return err
		}
		resolved := attr
		if sub := e.AttributePath.SubAttributeName(); sub != "" {
			if a, ok := attr.SubAttributes().ContainsAttribute(sub); ok {
				resolved = a
			}
		}
		if err := validateOperator(resolved, e.Operator); err != nil {
			return err
		}
		return nil
	case *filter.LogicalExpression:
		if err := validateExpressionInSchemas(schemas, e.Left); err != nil {
			return err
		}
		if err := validateExpressionInSchemas(schemas, e.Right); err != nil {
			return err
		}
		return nil
	case *filter.NotExpression:
		if err := validateExpressionInSchemas(schemas, e.Expression); err != nil {
			return err
		}
		return nil
	default:
		panic(fmt.Sprintf("unknown expression type: %s", e))
	}
}

// validateOperator checks whether the given operator is compatible with the attribute type.
// Per RFC 7644 Section 3.4.2.2, boolean and binary attributes do not support gt, lt, ge, or le.
func validateOperator(attr schema.CoreAttribute, op filter.CompareOperator) error {
	switch attr.AttributeType() {
	case "boolean", "binary":
		switch op {
		case filter.GT, filter.LT, filter.GE, filter.LE:
			return fmt.Errorf("operator %q is not supported for %s attributes", op, attr.AttributeType())
		}
	}
	return nil
}

// validateSubAttribute checks whether the given attribute name is a attribute within the given reference attribute.
func validateSubAttribute(attr schema.CoreAttribute, subAttrName string) error {
	if !attr.HasSubAttributes() {
		return fmt.Errorf("the attribute has no sub-attributes")
	}

	if _, ok := attr.SubAttributes().ContainsAttribute(subAttrName); !ok {
		return fmt.Errorf("the attribute has no sub-attributes named: %s", subAttrName)
	}
	return nil
}

// Validator represents a filter validator.
type Validator struct {
	filter     filter.Expression
	schema     schema.Schema
	extensions []schema.Schema
}

// NewFilterValidator constructs a new filter validator.
func NewFilterValidator(exp filter.Expression, s schema.Schema, exts ...schema.Schema) Validator {
	return Validator{
		filter:     exp,
		schema:     s,
		extensions: exts,
	}
}

// NewValidator constructs a new filter validator.
func NewValidator(exp string, s schema.Schema, exts ...schema.Schema) (Validator, error) {
	e, err := filter.ParseFilter([]byte(exp))
	if err != nil {
		return Validator{}, err
	}
	return Validator{
		filter:     e,
		schema:     s,
		extensions: exts,
	}, nil
}

// GetFilter returns the filter contained within the validator.
func (v Validator) GetFilter() filter.Expression {
	return v.filter
}

// PassesFilter checks whether given resources passes the filter.
func (v Validator) PassesFilter(resource map[string]interface{}) error {
	switch e := v.filter.(type) {
	case *filter.ValuePath:
		ref, attr, ok := v.referenceContains(e.AttributePath)
		if !ok {
			return fmt.Errorf("could not find an attribute that matches the attribute path: %s", e.AttributePath)
		}
		if !attr.MultiValued() {
			return fmt.Errorf("value path filters can only be applied to multi-valued attributes")
		}

		value, ok := resource[attr.Name()]
		if !ok {
			// Also try with the id as prefix.
			value, ok = resource[fmt.Sprintf("%s:%s", ref.ID, attr.Name())]
			if !ok {
				return fmt.Errorf("the resource does contain the attribute specified in the filter")
			}
		}
		valueFilter := Validator{
			filter: e.ValueFilter,
			schema: schema.Schema{
				ID:         ref.ID,
				Attributes: attr.SubAttributes(),
			},
		}
		switch value := value.(type) {
		case []interface{}:
			for _, a := range value {
				attr, ok := a.(map[string]interface{})
				if !ok {
					return fmt.Errorf("the target is not a complex attribute")
				}
				if err := valueFilter.PassesFilter(attr); err == nil {
					// Found an attribute that passed the value filter.
					return nil
				}
			}
		}
		return fmt.Errorf("the resource does not pass the filter")
	case *filter.AttributeExpression:
		ref, attr, ok := v.referenceContains(e.AttributePath)
		if !ok {
			return fmt.Errorf("could not find an attribute that matches the attribute path: %s", e.AttributePath)
		}

		value, ok := resource[attr.Name()]
		if !ok {
			// Also try with the id as prefix.
			value, ok = resource[fmt.Sprintf("%s:%s", ref.ID, attr.Name())]
			if !ok {
				return fmt.Errorf("the resource does contain the attribute specified in the filter")
			}
		}

		var (
			// cmpAttr will be the attribute to validate the filter against.
			cmpAttr = attr

			subAttr     schema.CoreAttribute
			subAttrName = e.AttributePath.SubAttributeName()
		)

		if subAttrName != "" {
			if !attr.HasSubAttributes() {
				// The attribute has no sub-attributes.
				return fmt.Errorf("the specified attribute has no sub-attributes")
			}
			subAttr, ok = attr.SubAttributes().ContainsAttribute(subAttrName)
			if !ok {
				return fmt.Errorf("the resource has no sub-attribute named: %s", subAttrName)
			}

			attr, ok := value.(map[string]interface{})
			if !ok {
				return fmt.Errorf("the target is not a complex attribute")
			}
			value, ok = attr[subAttr.Name()]
			if !ok {
				return fmt.Errorf("the resource does contain the attribute specified in the filter")
			}

			cmpAttr = subAttr
		}

		// If the attribute has a non-empty or non-null value or if it contains a non-empty node for complex attributes, there is a match.
		if e.Operator == filter.PR {
			// We already found a value.
			return nil
		}

		cmp, err := createCompareFunction(e, cmpAttr)
		if err != nil {
			return err
		}

		if !attr.MultiValued() {
			if err := cmp(value); err != nil {
				return fmt.Errorf("the resource does not pass the filter: %s", err)
			}
			return nil
		}

		switch value := value.(type) {
		case []interface{}:
			var err error
			for _, v := range value {
				if err = cmp(v); err == nil {
					return nil
				}
			}
			return fmt.Errorf("the resource does not pass the filter: %s", err)
		default:
			panic(fmt.Sprintf("given value is not a []interface{}: %v", value))
		}
	case *filter.LogicalExpression:
		switch e.Operator {
		case filter.AND:
			leftValidator := Validator{
				e.Left,
				v.schema,
				v.extensions,
			}
			if err := leftValidator.PassesFilter(resource); err != nil {
				return err
			}
			rightValidator := Validator{
				e.Right,
				v.schema,
				v.extensions,
			}
			return rightValidator.PassesFilter(resource)
		case filter.OR:
			leftValidator := Validator{
				e.Left,
				v.schema,
				v.extensions,
			}
			if err := leftValidator.PassesFilter(resource); err == nil {
				return nil
			}
			rightValidator := Validator{
				e.Right,
				v.schema,
				v.extensions,
			}
			return rightValidator.PassesFilter(resource)
		}
		return fmt.Errorf("the resource does not pass the filter")
	case *filter.NotExpression:
		validator := Validator{
			e.Expression,
			v.schema,
			v.extensions,
		}
		if err := validator.PassesFilter(resource); err != nil {
			return nil
		}
		return fmt.Errorf("the resource does not pass the filter")
	default:
		panic(fmt.Sprintf("unknown expression type: %s", e))
	}
}

// Validate checks whether the expression is a valid path within the given reference schemas.
func (v Validator) Validate() error {
	schemas := append([]schema.Schema{v.schema}, v.extensions...)
	return validateExpressionInSchemas(schemas, v.filter)
}

// referenceContains returns the schema and attribute to which the attribute path applies.
func (v Validator) referenceContains(attrPath filter.AttributePath) (schema.Schema, schema.CoreAttribute, bool) {
	for _, s := range append([]schema.Schema{v.schema}, v.extensions...) {
		if uri := attrPath.URI(); uri != "" && s.ID != uri {
			continue
		}
		if attr, ok := s.Attributes.ContainsAttribute(attrPath.AttributeName); ok {
			return s, attr, true
		}
	}
	return schema.Schema{}, schema.CoreAttribute{}, false
}
