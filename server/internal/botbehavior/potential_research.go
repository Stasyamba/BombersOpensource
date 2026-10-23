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

const PotentialModelID = "candidate-potential-v1"
const PotentialLayout = "base32-e1;ROOT_BOMB,MOVE,NON_HEAL_BONUS;gold,speed,power,capacity,ray-rivals/3,first-crates/4,ray-injury-mean,ray-protected-fraction,physical-neighbors/4,nearest-rival/(W+H-2);U=canonical-A0-AttackEnemy140"

type PotentialGenes [62]float64

func (g *PotentialGenes) UnmarshalJSON(raw []byte) error {
	var xs []json.RawMessage
	if err := json.Unmarshal(raw, &xs); err != nil || len(xs) != 62 {
		return fmt.Errorf("potential requires62genes")
	}
	var value PotentialGenes
	for i, x := range xs {
		if bytes.Equal(bytes.TrimSpace(x), []byte("null")) {
			return fmt.Errorf("null potential gene")
		}
		if err := json.Unmarshal(x, &value[i]); err != nil {
			return err
		}
		if math.IsNaN(value[i]) || math.IsInf(value[i], 0) || value[i] < -1 || value[i] > 1 {
			return fmt.Errorf("potential finite gene bounds")
		}
		if value[i] == 0 {
			value[i] = 0
		}
	}
	*g = value
	return nil
}

type PotentialDefinition struct {
	SchemaVersion int            `json:"schema_version"`
	ModelID       string         `json:"model_id"`
	Layout        string         `json:"layout"`
	Genes         PotentialGenes `json:"genes"`
}

func (d *PotentialDefinition) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 4 {
		return fmt.Errorf("potential fields differ")
	}
	for _, k := range []string{"schema_version", "model_id", "layout", "genes"} {
		if _, ok := fields[k]; !ok {
			return fmt.Errorf("potential missingfield")
		}
	}
	type plain PotentialDefinition
	var value plain
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&value); err != nil {
		return err
	}
	*d = PotentialDefinition(value)
	return nil
}
func CanonicalPotential(g PotentialGenes) ([]byte, string, error) {
	var b bytes.Buffer
	b.WriteString(`{"schema_version":1,"model_id":"candidate-potential-v1","layout":`)
	layout, _ := json.Marshal(PotentialLayout)
	b.Write(layout)
	b.WriteString(`,"genes":[`)
	for i, x := range g {
		if math.IsNaN(x) || math.IsInf(x, 0) || x < -1 || x > 1 {
			return nil, "", fmt.Errorf("potential genes outofbounds")
		}
		if i > 0 {
			b.WriteByte(',')
		}
		if x == 0 {
			x = 0
		}
		b.WriteString(strconv.FormatFloat(x, 'g', -1, 64))
	}
	b.WriteString(`]}`)
	raw := b.Bytes()
	sum := sha256.Sum256(raw)
	return append([]byte(nil), raw...), "potential-sha256:" + hex.EncodeToString(sum[:]), nil
}
func ValidatePotential(d PotentialDefinition) (string, error) {
	raw, id, err := CanonicalPotential(d.Genes)
	if err != nil {
		return "", err
	}
	var want PotentialDefinition
	if json.Unmarshal(raw, &want) != nil || d != want {
		return "", fmt.Errorf("potential mapping/schema differs")
	}
	return id, nil
}
func PotentialResearchFacts(descriptor PreviewDescriptor, d PotentialDefinition, id string) (PreviewFacts, error) {
	actual, err := ValidatePotential(d)
	if err != nil || actual != id {
		return PreviewFacts{}, fmt.Errorf("potential ID differs")
	}
	var base EvolutionGenes
	var local [3][10]float64
	for i := 0; i < 32; i++ {
		base[i/8][i%8] = d.Genes[i]
	}
	for i := 32; i < 62; i++ {
		local[(i-32)/10][(i-32)%10] = d.Genes[i]
	}
	raw, baseID, err := CanonicalEvolution(base)
	if err != nil {
		return PreviewFacts{}, err
	}
	var bd EvolutionDefinition
	if err := json.Unmarshal(raw, &bd); err != nil {
		return PreviewFacts{}, err
	}
	facts, err := EvolutionResearchFacts(descriptor, bd, baseID)
	if err != nil {
		return PreviewFacts{}, err
	}
	facts.potential = &potentialPreferences{local: local}
	return facts, nil
}
