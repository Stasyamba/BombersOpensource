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

const PotentialNonlinearLayout = PotentialLayout + ";tail59:4x(b,W10);3x(c,V4);tanh/tanh;amplitude1;rounded-f64;neutral-exact-v1"

type PotentialNonlinearGenes [121]float64

func (g *PotentialNonlinearGenes) UnmarshalJSON(raw []byte) error {
	var xs []json.RawMessage
	if err := json.Unmarshal(raw, &xs); err != nil || len(xs) != 121 {
		return fmt.Errorf("potential-v2 requires121genes")
	}
	var value PotentialNonlinearGenes
	for i, x := range xs {
		if bytes.Equal(bytes.TrimSpace(x), []byte("null")) {
			return fmt.Errorf("null potential-v2 gene")
		}
		if err := json.Unmarshal(x, &value[i]); err != nil {
			return err
		}
		if math.IsNaN(value[i]) || math.IsInf(value[i], 0) || value[i] < -1 || value[i] > 1 {
			return fmt.Errorf("potential-v2 finite gene bounds")
		}
		if value[i] == 0 {
			value[i] = 0
		}
	}
	*g = value
	return nil
}

type PotentialNonlinearDefinition struct {
	SchemaVersion int                     `json:"schema_version"`
	ModelID       string                  `json:"model_id"`
	Layout        string                  `json:"layout"`
	Genes         PotentialNonlinearGenes `json:"genes"`
}

func (d *PotentialNonlinearDefinition) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 4 {
		return fmt.Errorf("potential-v2 fields differ")
	}
	for _, key := range []string{"schema_version", "model_id", "layout", "genes"} {
		if _, ok := fields[key]; !ok {
			return fmt.Errorf("potential-v2 missingfield")
		}
	}
	type plain PotentialNonlinearDefinition
	var value plain
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	*d = PotentialNonlinearDefinition(value)
	return nil
}
func CanonicalPotentialNonlinear(g PotentialNonlinearGenes) ([]byte, string, error) {
	var b bytes.Buffer
	b.WriteString(`{"schema_version":2,"model_id":"candidate-potential-v2","layout":`)
	layout, _ := json.Marshal(PotentialNonlinearLayout)
	b.Write(layout)
	b.WriteString(`,"genes":[`)
	for i, x := range g {
		if math.IsNaN(x) || math.IsInf(x, 0) || x < -1 || x > 1 {
			return nil, "", fmt.Errorf("potential-v2 genes outofbounds")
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
func ValidatePotentialNonlinear(d PotentialNonlinearDefinition) (string, error) {
	raw, id, err := CanonicalPotentialNonlinear(d.Genes)
	if err != nil {
		return "", err
	}
	var want PotentialNonlinearDefinition
	if json.Unmarshal(raw, &want) != nil || d != want {
		return "", fmt.Errorf("potential-v2 mapping/schema differs")
	}
	return id, nil
}
func PotentialNonlinearResearchFacts(descriptor PreviewDescriptor, d PotentialNonlinearDefinition, id string) (PreviewFacts, error) {
	actual, err := ValidatePotentialNonlinear(d)
	if err != nil || actual != id {
		return PreviewFacts{}, fmt.Errorf("potential-v2 ID differs")
	}
	var prefix PotentialGenes
	copy(prefix[:], d.Genes[:62])
	raw, prefixID, err := CanonicalPotential(prefix)
	if err != nil {
		return PreviewFacts{}, err
	}
	var old PotentialDefinition
	if err = json.Unmarshal(raw, &old); err != nil {
		return PreviewFacts{}, err
	}
	facts, err := PotentialResearchFacts(descriptor, old, prefixID)
	if err != nil {
		return PreviewFacts{}, err
	}
	head := potentialNonlinearHead{neutral: true, id: id}
	for i := 62; i < 106; i++ {
		head.hidden[(i-62)/11][(i-62)%11] = d.Genes[i]
		head.neutral = head.neutral && d.Genes[i] == 0
	}
	for i := 106; i < 121; i++ {
		head.output[(i-106)/5][(i-106)%5] = d.Genes[i]
		head.neutral = head.neutral && d.Genes[i] == 0
	}
	facts.potential.head = &head
	return facts, nil
}
