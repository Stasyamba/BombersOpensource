package botbehavior

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"strings"

	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
)

const LiveCombatFacts = "live-fixed-legacy-v1-dyn2-fixed5"
const OrdinaryCatalogVersion = "ordinary-pair-v1"
const AdvancedAID = "potential-sha256:a927861936b75853868af6ad92a1c95ceb7b6a26071dc01d6327936f4d80fb92"
const AdvancedBID = "potential-sha256:08a94c92e4e013a951a12f223eee8be9bfe25379e0ae31b919b0fe726465efe5"
const OrdinaryViewSHA = "efe30a92bd653d608ea5abdccc041dbb2f5d52c2ad201f814941fc84c343019f"

type catalogModel struct {
	Variant    string                       `json:"variant"`
	ID         string                       `json:"id"`
	Definition PotentialNonlinearDefinition `json:"definition"`
}
type catalogDefinition struct {
	Version   string              `json:"version"`
	LiveFacts string              `json:"live_facts"`
	Envelope  string              `json:"envelope"`
	View      PotentialActiveView `json:"view"`
	ViewSHA   string              `json:"view_sha256"`
	Models    []catalogModel      `json:"models"`
}
type catalogEntry struct {
	binding botcontrol.CatalogBinding
	facts   PreviewFacts
}

// OrdinaryCatalog is startup-only validated state. Its entries, definitions and
// ordering are private and cannot be changed by assignment/reconnect callers.
type OrdinaryCatalog struct{ entries [3]catalogEntry }

func LoadOrdinaryCatalog(path string) (*OrdinaryCatalog, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(f, 32769))
	_ = f.Close()
	if err != nil || len(raw) > 32768 {
		return nil, ErrPreviewCompatibility
	}
	return ParseOrdinaryCatalog(raw)
}

func ParseOrdinaryCatalog(raw []byte) (*OrdinaryCatalog, error) {
	var d catalogDefinition
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&d) != nil || dec.Decode(&struct{}{}) != io.EOF || d.Version != OrdinaryCatalogVersion || d.LiveFacts != LiveCombatFacts || d.Envelope != PreviewEngineContract || d.ViewSHA != OrdinaryViewSHA || len(d.Models) != 2 {
		return nil, ErrPreviewCompatibility
	}
	canonical, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(canonical)
	catalogID := d.Version + "/sha256:" + hex.EncodeToString(sum[:])
	descriptor := FixedPreviewDescriptor("controller-envelope-v1")
	descriptor.Utilities = append(descriptor.Utilities, RegisterUtility(StandardArbitrationUtilityDefinition()))
	basic, err := NewPreviewFacts(descriptor, descriptor.ServerBuild)
	if err != nil {
		return nil, err
	}
	result := &OrdinaryCatalog{}
	result.entries[0] = catalogEntry{botcontrol.CatalogBinding{Mode: botcontrol.CatalogMode, Catalog: catalogID, Variant: "basic", ModelID: CanonicalBasicUtilityID, LiveFacts: d.LiveFacts, Envelope: PreviewRulesID + "/" + d.Envelope, Safety: botcontrol.SafetyLegacy}, basic}
	for i, want := range []string{AdvancedAID, AdvancedBID} {
		model := d.Models[i]
		variant := []string{"a", "b"}[i]
		if model.Variant != variant || model.ID != want || d.View.ValidateGenes(model.Definition.Genes, d.ViewSHA) != nil {
			return nil, ErrPreviewCompatibility
		}
		facts, err := PotentialNonlinearResearchFacts(descriptor, model.Definition, want)
		if err != nil {
			return nil, err
		}
		facts, err = facts.WithPotentialSafetyVersion(botcontrol.SafetySpiralTransit)
		if err != nil {
			return nil, err
		}
		binding := result.entries[0].binding
		binding.Variant, binding.ModelID, binding.Safety = variant, want, botcontrol.SafetySpiralTransit
		result.entries[i+1] = catalogEntry{binding, facts}
	}
	// Percent of eligible late-fire waits shortened by the ordinary executor.
	for i, percent := range []int{24, 12, 12} {
		result.entries[i].facts.ordinary = true
		result.entries[i].facts.lateFirePercent = percent
	}
	return result, nil
}

func (c *OrdinaryCatalog) Binding(slot int, basic bool) (botcontrol.CatalogBinding, error) {
	if c == nil || slot < 1 {
		return botcontrol.CatalogBinding{}, ErrPreviewCompatibility
	}
	i := (slot - 1) % len(c.entries)
	if basic {
		i = 0
	}
	return c.entries[i].binding, nil
}

func (c *OrdinaryCatalog) Resolve(binding botcontrol.CatalogBinding) (PreviewFacts, error) {
	if c != nil {
		for _, entry := range c.entries {
			if binding == entry.binding {
				return entry.facts, nil
			}
		}
	}
	return PreviewFacts{}, ErrPreviewCompatibility
}

// InstalledModelID reconstructs actual immutable installed weights. It never
// returns an assignment's model ID and never runs on the Observe path.
func (f PreviewFacts) InstalledModelID() (string, error) {
	if !f.valid {
		return "", ErrPreviewCompatibility
	}
	if f.potential == nil {
		p, err := NewUtilityProfile(f.utility.Definition())
		return p.ID(), err
	}
	if f.evolution == nil || f.potential.head == nil {
		return "", ErrPreviewCompatibility
	}
	var genes PotentialNonlinearGenes
	for i, row := range f.evolution.genes {
		copy(genes[i*8:(i+1)*8], row[:])
	}
	for i, row := range f.potential.local {
		copy(genes[32+i*10:32+(i+1)*10], row[:])
	}
	for i, row := range f.potential.head.hidden {
		copy(genes[62+i*11:62+(i+1)*11], row[:])
	}
	for i, row := range f.potential.head.output {
		copy(genes[106+i*5:106+(i+1)*5], row[:])
	}
	_, id, err := CanonicalPotentialNonlinear(genes)
	if err != nil || id != f.potential.head.id || !strings.HasPrefix(id, "potential-sha256:") {
		return "", ErrPreviewCompatibility
	}
	return id, nil
}
