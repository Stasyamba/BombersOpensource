package botbehavior

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// SHA implementation carried from immutable d387 active-view admission.
func (v *PotentialActiveView) UnmarshalJSON(raw []byte) error {
	fields, err := activeViewFields(raw, []string{"version", "model_id", "model_layout", "full_dimension", "active_indices", "bounds", "frozen"})
	if err != nil || len(fields) != 7 {
		return fmt.Errorf("active view fields differ")
	}
	for _, name := range []string{"active_indices", "bounds", "frozen"} {
		var xs []json.RawMessage
		if json.Unmarshal(fields[name], &xs) != nil || strings.TrimSpace(string(fields[name])) == "null" {
			return fmt.Errorf("active view array required")
		}
		for _, x := range xs {
			if strings.TrimSpace(string(x)) == "null" {
				return fmt.Errorf("null active view coordinate")
			}
			if name == "bounds" {
				var pair []json.RawMessage
				if json.Unmarshal(x, &pair) != nil || len(pair) != 2 {
					return fmt.Errorf("active view bounds pair required")
				}
				for _, y := range pair {
					if strings.TrimSpace(string(y)) == "null" {
						return fmt.Errorf("null active bound")
					}
				}
			}
			if name == "frozen" {
				f, e := activeViewFields(x, []string{"index", "value"})
				if e != nil || len(f) != 2 || strings.TrimSpace(string(f["index"])) == "null" || strings.TrimSpace(string(f["value"])) == "null" {
					return fmt.Errorf("frozen coordinate fields differ")
				}
			}
		}
	}
	type plain PotentialActiveView
	var value plain
	if err := decodeActiveViewJSON(raw, &value); err != nil {
		return err
	}
	*v = PotentialActiveView(value)
	_, err = v.SHA()
	return err
}

func activeFloatHex(x float64) string {
	if x == 0 {
		x = 0
	}
	return fmt.Sprintf("%016x", math.Float64bits(x))
}

// A fixed ASCII/f64-bits encoding avoids cross-language JSON float formatting.
func (v PotentialActiveView) SHA() (string, error) {
	if v.Version != PotentialActiveViewVersion || v.ModelID != PotentialNonlinearModelID || v.Layout != PotentialNonlinearLayout || v.Dimension != 121 || len(v.Active) == 0 || len(v.Bounds) != len(v.Active) || len(v.Active)+len(v.Frozen) != 121 || v.Frozen == nil {
		return "", fmt.Errorf("active view model/dimension differs")
	}
	var out strings.Builder
	out.WriteString(PotentialActiveViewVersion + "\n" + v.ModelID + "\n" + v.Layout + "\n121\n")
	seen := [121]bool{}
	previous := -1
	for j, index := range v.Active {
		if index < 0 || index >= 121 || index <= previous || len(v.Bounds[j]) != 2 {
			return "", fmt.Errorf("active view ordered indices/bounds differ")
		}
		lo, hi := v.Bounds[j][0], v.Bounds[j][1]
		if math.IsNaN(lo) || math.IsNaN(hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) || lo < -1 || hi > 1 || lo >= hi {
			return "", fmt.Errorf("active view finite bounds differ")
		}
		seen[index] = true
		previous = index
		out.WriteString("a:" + strconv.Itoa(index) + ":" + activeFloatHex(lo) + ":" + activeFloatHex(hi) + "\n")
	}
	previous = -1
	for _, row := range v.Frozen {
		if row.Index < 0 || row.Index >= 121 || row.Index <= previous || seen[row.Index] || math.IsNaN(row.Value) || math.IsInf(row.Value, 0) || row.Value < -1 || row.Value > 1 {
			return "", fmt.Errorf("active view frozen complement differs")
		}
		seen[row.Index] = true
		previous = row.Index
		out.WriteString("f:" + strconv.Itoa(row.Index) + ":" + activeFloatHex(row.Value) + "\n")
	}
	return activeViewHash([]byte(out.String())), nil
}

func activeViewHash(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// ValidateGenes shares the admitted d387 bounds/frozen semantics, without changing a controller.
func (v PotentialActiveView) ValidateGenes(genes PotentialNonlinearGenes, expected string) error {
	sha, err := v.SHA()
	if err != nil {
		return err
	}
	for _, gene := range genes {
		if math.IsNaN(gene) || math.IsInf(gene, 0) || gene < -1 || gene > 1 {
			return fmt.Errorf("active gene finite bounds")
		}
	}
	if sha != expected {
		return fmt.Errorf("active gene view SHA differs")
	}
	for j, index := range v.Active {
		if genes[index] < v.Bounds[j][0] || genes[index] > v.Bounds[j][1] {
			return fmt.Errorf("active gene outside bounds")
		}
	}
	for _, row := range v.Frozen {
		if genes[row.Index] != row.Value {
			return fmt.Errorf("active frozen gene differs")
		}
	}
	return nil
}

// InstalledRoleAdmission reads validated immutable facts, not an assignment echo.
func (facts PreviewFacts) InstalledRoleAdmission() (view, version string, errorValue error) {
	if !facts.valid || facts.potential == nil || facts.potential.head == nil || facts.installedGeneViewSHA == "" {
		return "", "", ErrPreviewCompatibility
	}
	return facts.installedGeneViewSHA, facts.installedRoleAdmission, nil
}
