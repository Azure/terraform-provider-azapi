package types

import (
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
)

var _ TypeBase = &ResourceType{}

type ResourceType struct {
	Type           string
	Name           string
	ReadableScopes []ScopeType
	WritableScopes []ScopeType
	Body           *TypeReference
}

func (t *ResourceType) GetReadOnly(i interface{}) interface{} {
	if t == nil || i == nil {
		return nil
	}
	if t.Body != nil && t.Body.Type != nil {
		return (*t.Body.Type).GetReadOnly(i)
	}
	return i
}

func (t *ResourceType) GetWriteOnly(body interface{}) interface{} {
	if t == nil || body == nil {
		return nil
	}
	if t.Body != nil && t.Body.Type != nil {
		return (*t.Body.Type).GetWriteOnly(body)
	}
	return nil
}

func (t *ResourceType) Validate(body attr.Value, path string) []error {
	if t == nil || body == nil || body.IsNull() || body.IsUnknown() {
		return []error{}
	}
	errors := make([]error, 0)
	if t.Body != nil && t.Body.Type != nil {
		errors = append(errors, (*t.Body.Type).Validate(body, path)...)
	}
	return errors
}

func (t *ResourceType) StringLiterals(path ...string) []string {
	if t == nil {
		return nil
	}
	ref := t.Body
	for _, name := range path {
		if ref == nil || ref.Type == nil {
			return nil
		}
		objectType, ok := (*ref.Type).(*ObjectType)
		if !ok {
			return nil
		}
		ref = objectType.Properties[name].Type
	}
	if ref == nil || ref.Type == nil {
		return nil
	}
	unionType, ok := (*ref.Type).(*UnionType)
	if !ok {
		return nil
	}
	return unionType.stringLiterals()
}

func (t *ResourceType) AsTypeBase() *TypeBase {
	typeBase := TypeBase(t)
	return &typeBase
}

func (t *ResourceType) IsReadOnly() bool {
	// A resource is read-only if WritableScopes is empty or only contains Unknown (None)
	if len(t.WritableScopes) == 0 {
		return true
	}
	for _, scope := range t.WritableScopes {
		if scope != Unknown {
			return false
		}
	}
	return true
}

func (t *ResourceType) UnmarshalJSON(body []byte) error {
	var m map[string]*json.RawMessage
	err := json.Unmarshal(body, &m)
	if err != nil {
		return err
	}
	for k, v := range m {
		switch k {
		case "$type":
			if v != nil {
				var typeRef string
				err := json.Unmarshal(*v, &typeRef)
				if err != nil {
					return err
				}
				t.Type = typeRef
			}
		case "name":
			if v != nil {
				var name string
				err := json.Unmarshal(*v, &name)
				if err != nil {
					return err
				}
				t.Name = name
			}
		case "scopeType", "readableScopes":
			if v != nil {
				var scopeType int
				err := json.Unmarshal(*v, &scopeType)
				if err != nil {
					return err
				}
				scopeTypes := make([]ScopeType, 0)
				for _, f := range PossibleScopeTypeValues() {
					if scopeType&int(f) != 0 {
						scopeTypes = append(scopeTypes, f)
					}
				}
				if scopeType == 0 {
					scopeTypes = append(scopeTypes, Unknown)
				}
				t.ReadableScopes = scopeTypes
			}
		case "writableScopes":
			if v != nil {
				var scopeType int
				err := json.Unmarshal(*v, &scopeType)
				if err != nil {
					return err
				}
				scopeTypes := make([]ScopeType, 0)
				for _, f := range PossibleScopeTypeValues() {
					if scopeType&int(f) != 0 {
						scopeTypes = append(scopeTypes, f)
					}
				}
				if scopeType == 0 {
					scopeTypes = append(scopeTypes, Unknown)
				}
				t.WritableScopes = scopeTypes
			}
		case "readOnlyScopes":
			// Legacy field, ignored in modern format
			// ReadableScopes already includes these scopes
		case "body":
			if v != nil {
				var typeRef TypeReference
				err := json.Unmarshal(*v, &typeRef)
				if err != nil {
					return err
				}
				t.Body = &typeRef
			}
		case "flags":
			// Legacy field, ignored in modern format
			// Read-only status is now determined by WritableScopes == 0
		default:
			return fmt.Errorf("unmarshalling resource type, unrecognized key: %s", k)
		}
	}
	return nil
}

type ScopeType int

const (
	Unknown ScopeType = 0

	Tenant ScopeType = 1 << 0

	ManagementGroup ScopeType = 1 << 1

	Subscription ScopeType = 1 << 2

	ResourceGroup ScopeType = 1 << 3

	Extension ScopeType = 1 << 4
)

func (scope ScopeType) String() string {
	switch scope {
	case Unknown:
		return "Unknown"

	case Tenant:
		return "Tenant"

	case ManagementGroup:
		return "ManagementGroup"

	case Subscription:
		return "Subscription"

	case ResourceGroup:
		return "ResourceGroup"

	case Extension:
		return "Extension"
	}
	return ""
}

func PossibleScopeTypeValues() []ScopeType {
	return []ScopeType{Unknown, Tenant, ManagementGroup, Subscription, ResourceGroup, Extension}
}
