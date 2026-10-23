package botbehavior

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
)

func activeViewFields(raw []byte, required []string) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, fmt.Errorf("active view object required")
	}
	for _, key := range required {
		value, ok := fields[key]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, fmt.Errorf("active view missing/null field %q", key)
		}
	}
	return fields, nil
}
func decodeActiveViewJSON(raw []byte, target any) error {
	if len(raw) == 0 || len(raw) > 32768 {
		return fmt.Errorf("active view JSON bound")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 64 {
			return fmt.Errorf("active view nesting bound")
		}
		token, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			keys := map[string]bool{}
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return err
				}
				name, ok := key.(string)
				if !ok || keys[name] {
					return fmt.Errorf("duplicate active view key")
				}
				keys[name] = true
				if err := walk(depth + 1); err != nil {
					return err
				}
			}
		case '[':
			for d.More() {
				if err := walk(depth + 1); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("unexpected active view delimiter")
		}
		_, err = d.Token()
		return err
	}
	if err := walk(0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("active view trailing data")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func roleMetadataFields(raw []byte, required []string, optional []string) error {
	f, err := activeViewFields(raw, required)
	if err != nil {
		return err
	}
	allowed := map[string]bool{}
	for _, k := range required {
		allowed[k] = true
	}
	for _, k := range optional {
		allowed[k] = true
	}
	for key := range f {
		if !allowed[key] {
			return fmt.Errorf("role metadata exact keys required")
		}
	}
	return nil
}
func (r *RoleRegistration) UnmarshalJSON(raw []byte) error {
	if err := roleMetadataFields(raw, []string{"kind", "id", "definition"}, []string{"gene_view_sha256", "provenance", "admission_version", "active_view", "safety_version"}); err != nil {
		return err
	}
	type plain RoleRegistration
	var value plain
	if err := decodeActiveViewJSON(raw, &value); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields) // Already validated exact object/duplicate keys.
	if _, explicit := fields["safety_version"]; explicit {
		if value.SafetyVersion != botcontrol.SafetySpiralTransit || value.Kind != botcontrol.RolePotentialV2 || value.AdmissionVersion != ActiveRoleAdmission || value.Provenance == nil || (value.Provenance.Purpose != botcontrol.SelectedPairPurposeV2 && value.Provenance.Purpose != "QA") {
			return ErrPreviewCompatibility
		}
	}
	*r = RoleRegistration(value)
	return nil
}
func (p *RoleProvenance) UnmarshalJSON(raw []byte) error {
	if err := roleMetadataFields(raw, []string{"purpose", "series", "outcome_acceptance_sha256", "role_artifact_sha256", "descriptor_sha256", "prefix_id"}, []string{"source_commit", "source_hash", "binary_sha256"}); err != nil {
		return err
	}
	type plain RoleProvenance
	var value plain
	if err := decodeActiveViewJSON(raw, &value); err != nil {
		return err
	}
	*p = RoleProvenance(value)
	return nil
}
func (p *SelectedPairAdmission) UnmarshalJSON(raw []byte) error {
	if err := roleMetadataFields(raw, []string{"purpose", "bundle_sha256", "receipt_sha256", "outcome_sha256", "plan_sha256", "view_sha256", "ids", "role_artifacts", "qa_artifacts", "series", "source_commit", "source_hash", "binary_sha256"}, []string{"safety_version", "safety_plan_sha256"}); err != nil {
		return err
	}
	type plain SelectedPairAdmission
	var value plain
	if err := decodeActiveViewJSON(raw, &value); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields) // Already validated exact object/duplicate keys.
	_, safetyPresent := fields["safety_version"]
	_, planPresent := fields["safety_plan_sha256"]
	if value.Purpose == botcontrol.SelectedPairPurposeV2 {
		if !safetyPresent || !planPresent {
			return ErrPreviewCompatibility
		}
	} else if safetyPresent || planPresent {
		return ErrPreviewCompatibility
	}
	*p = SelectedPairAdmission(value)
	if !p.Valid() {
		return ErrPreviewCompatibility
	}
	return nil
}
