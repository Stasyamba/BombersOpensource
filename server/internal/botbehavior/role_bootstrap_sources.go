package botbehavior

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type RoleSourceBinding struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// ValidateRoleBootstrapSources is called only by cold bootstrap/admission.
// The registry/controller receive detached validated metadata, never file paths.
func ValidateRoleBootstrapSources(roles []RoleRegistration, pair *SelectedPairAdmission, sources []RoleSourceBinding) error {
	if len(sources) < 1 || len(sources) > 8 {
		return ErrPreviewCompatibility
	}
	verified := map[string][]byte{}
	for _, source := range sources {
		if !filepath.IsAbs(source.Path) || len(source.SHA256) != 64 {
			return ErrPreviewCompatibility
		}
		file, err := os.Open(source.Path)
		if err != nil {
			return fmt.Errorf("role bootstrap source: %w", err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(file, 1048577))
		closeErr := file.Close()
		if readErr != nil || closeErr != nil || len(raw) > 1048576 {
			return ErrPreviewCompatibility
		}
		sum := sha256.Sum256(raw)
		actual := hex.EncodeToString(sum[:])
		if source.SHA256 != actual {
			return ErrPreviewCompatibility
		}
		if _, duplicate := verified[actual]; duplicate {
			return ErrPreviewCompatibility
		}
		verified[actual] = raw
	}
	if pair != nil {
		if !pair.Valid() {
			return ErrPreviewCompatibility
		}
		required := []string{pair.BundleSHA, pair.ReceiptSHA, pair.OutcomeSHA, pair.PlanSHA}
		if pair.SafetyVersion != "" {
			required = append(required, pair.SafetyPlanSHA)
		}
		for _, hash := range required {
			if _, ok := verified[hash]; !ok {
				return ErrPreviewCompatibility
			}
		}

		var receipt struct {
			IDs        []string `json:"candidate_ids"`
			Source     string   `json:"native_commit"`
			Binary     string   `json:"native_binary_sha256"`
			SourceHash string   `json:"native_source_sha256"`
			View       string   `json:"active_view_sha"`
		}
		if json.Unmarshal(verified[pair.ReceiptSHA], &receipt) != nil || len(receipt.IDs) != 2 || receipt.IDs[0] != pair.IDs[0] || receipt.IDs[1] != pair.IDs[1] || receipt.Source != pair.SourceCommit || receipt.Binary != pair.BinarySHA || receipt.SourceHash != pair.SourceHash || receipt.View != pair.ViewSHA {
			return ErrPreviewCompatibility
		}
	}
	for _, role := range roles {
		if role.Kind != "potential-v2" {
			continue
		}
		p := role.Provenance
		if p == nil {
			return ErrPreviewCompatibility
		}
		if _, ok := verified[p.OutcomeAcceptanceSHA]; !ok {
			return ErrPreviewCompatibility
		}
		raw, ok := verified[p.RoleArtifactSHA]
		if !ok {
			return ErrPreviewCompatibility
		}
		var artifact struct {
			Kind   string          `json:"kind"`
			ID     string          `json:"genome_id"`
			Genome json.RawMessage `json:"genome"`
			View   string          `json:"gene_view_sha"`
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&artifact) != nil || decoder.Decode(&struct{}{}) != io.EOF || artifact.Kind != role.Kind || artifact.ID != role.ID || artifact.View != role.GeneViewSHA {
			return ErrPreviewCompatibility
		}
		var actual, want any
		if json.Unmarshal(artifact.Genome, &actual) != nil || json.Unmarshal(role.Definition, &want) != nil {
			return ErrPreviewCompatibility
		}
		a, err := json.Marshal(actual)
		if err != nil {
			return err
		}
		b, err := json.Marshal(want)
		if err != nil {
			return err
		}
		if !bytes.Equal(a, b) {
			return ErrPreviewCompatibility
		}
	}
	return nil
}
