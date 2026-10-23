package botbehavior

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

const EvolutionResolverID = "affine-clamped-a0-v1"
const EvolutionFeatures = "injury=1-Health/MaxHealth;power=clamp(OrdinaryPowerCells/17);speed=Speed/(Speed+1000);charges=Charges/(Charges+1);alive-distinct-rivals/3;current-crates/187;reachable/187;ratios-clamp01;invalid-all-neutral"
const EvolutionOutputs = "AttackEnemy;AttackCrate;Gold-Speed-Power-Capacity;PathPenalty-nonHeal;clamp(1+b+dot,.25,4)"

type EvolutionGenes [4][8]float64

// Fixed Go arrays alone silently pad/truncate JSON arrays; validate shape first.
func (g *EvolutionGenes) UnmarshalJSON(raw []byte) error {
	var cells [][]json.RawMessage
	if err := json.Unmarshal(raw, &cells); err != nil {
		return err
	}
	for _, row := range cells {
		for _, x := range row {
			if bytes.Equal(bytes.TrimSpace(x), []byte("null")) {
				return fmt.Errorf("gene must be a number")
			}
		}
	}
	var rows [][]float64
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 4 {
		return fmt.Errorf("evolution genes require four rows")
	}
	var value EvolutionGenes
	for i, row := range rows {
		if len(row) != 8 {
			return fmt.Errorf("evolution row requires eight genes")
		}
		for j, x := range row {
			if math.IsNaN(x) || math.IsInf(x, 0) || x < -1 || x > 1 {
				return fmt.Errorf("evolution gene outside finite [-1,1]")
			}
			if x == 0 {
				x = 0
			} // canonicalize negative zero
			value[i][j] = x
		}
	}
	*g = value
	return nil
}

type EvolutionDefinition struct {
	SchemaVersion int            `json:"schema_version"`
	ResolverID    string         `json:"resolver_id"`
	BaseID        string         `json:"base_id"`
	Features      string         `json:"features"`
	Outputs       string         `json:"outputs"`
	Genes         EvolutionGenes `json:"genes"`
}

func (d *EvolutionDefinition) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 6 {
		return fmt.Errorf("evolution definition fields differ")
	}
	for _, key := range []string{"schema_version", "resolver_id", "base_id", "features", "outputs", "genes"} {
		if _, ok := fields[key]; !ok {
			return fmt.Errorf("missing evolution field %s", key)
		}
	}
	type plain EvolutionDefinition
	var value plain
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	*d = EvolutionDefinition(value)
	return nil
}

// This is the sole canonical float64 writer. Python requests it through the
// tagged CLI and hashes these exact bytes, never recreates float formatting.
func CanonicalEvolution(g EvolutionGenes) ([]byte, string, error) {
	base, err := NewUtilityProfile(StandardArbitrationUtilityDefinition())
	if err != nil {
		return nil, "", err
	}
	d := EvolutionDefinition{1, EvolutionResolverID, base.ID(), EvolutionFeatures, EvolutionOutputs, g}
	var b bytes.Buffer
	b.WriteString(`{"schema_version":1`)
	for _, f := range [][2]string{{"resolver_id", d.ResolverID}, {"base_id", d.BaseID}, {"features", d.Features}, {"outputs", d.Outputs}} {
		key, _ := json.Marshal(f[0])
		value, _ := json.Marshal(f[1])
		b.WriteByte(',')
		b.Write(key)
		b.WriteByte(':')
		b.Write(value)
	}
	b.WriteString(`,"genes":[`)
	for i, row := range g {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('[')
		for j, x := range row {
			if math.IsNaN(x) || math.IsInf(x, 0) || x < -1 || x > 1 {
				return nil, "", fmt.Errorf("invalid evolution genes")
			}
			if j > 0 {
				b.WriteByte(',')
			}
			if x == 0 {
				x = 0
			}
			b.WriteString(strconv.FormatFloat(x, 'g', -1, 64))
		}
		b.WriteByte(']')
	}
	b.WriteString(`]}`)
	raw := b.Bytes()
	sum := sha256.Sum256(raw)
	return append([]byte(nil), raw...), "evolution-sha256:" + hex.EncodeToString(sum[:]), nil
}

func ValidateEvolution(d EvolutionDefinition) (string, error) {
	raw, id, err := CanonicalEvolution(d.Genes)
	if err != nil {
		return "", err
	}
	var want EvolutionDefinition
	if err := json.Unmarshal(raw, &want); err != nil || d != want {
		return "", fmt.Errorf("evolution schema/resolver/base mapping differs")
	}
	return id, nil
}

func EvolutionResearchFacts(descriptor PreviewDescriptor, d EvolutionDefinition, id string) (PreviewFacts, error) {
	actual, err := ValidateEvolution(d)
	if err != nil || actual != id {
		return PreviewFacts{}, fmt.Errorf("evolution identity differs")
	}
	descriptor.Policy = BasicV2Preview
	registry, err := NewPreviewRegistry(descriptor, descriptor.ServerBuild)
	if err != nil {
		return PreviewFacts{}, err
	}
	base := StandardArbitrationUtilityDefinition()
	facts, err := registry.Resolve(base.PolicyID, base.Version, d.BaseID)
	if err != nil {
		return PreviewFacts{}, err
	}
	facts.evolution = &evolutionPreferences{genes: [4][8]float64(d.Genes)}
	return facts, nil
}
