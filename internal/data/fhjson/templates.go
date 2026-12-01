package fhjson

import (
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/playbymail/fh/internal/model"
)

// templatesName is the file that holds the home system templates. fhc keeps
// them in binary homesystem<N>.dat files and does not export them.
const templatesName = "home-system-templates.json"

// templatesFile is the JSON form of the home system templates: one list of
// planets, in orbit order, per template.
type templatesFile struct {
	Templates []templateJSON `json:"templates"`
}

type templateJSON struct {
	NumPlanets int          `json:"num_planets"`
	Planets    []planetJSON `json:"planets"`
}

// ReadTemplates reads dir's home system templates, keyed by number of
// planets. A missing file holds none.
func ReadTemplates(dir string) (map[int][]*model.Planet, error) {
	var tf templatesFile
	if err := readJSON(filepath.Join(dir, templatesName), &tf); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	templates := map[int][]*model.Planet{}
	for _, t := range tf.Templates {
		for i, jp := range t.Planets {
			templates[t.NumPlanets] = append(templates[t.NumPlanets], planetFromJSON(jp, i+1))
		}
	}
	return templates, nil
}

// WriteTemplates writes the home system templates to dir, or removes the
// file when there are none.
func WriteTemplates(dir string, templates map[int][]*model.Planet) error {
	path := filepath.Join(dir, templatesName)
	if len(templates) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	var tf templatesFile
	for _, n := range slices.Sorted(maps.Keys(templates)) {
		t := templateJSON{NumPlanets: n}
		for _, p := range templates[n] {
			t.Planets = append(t.Planets, planetToJSON(p))
		}
		tf.Templates = append(tf.Templates, t)
	}
	return writeJSON(path, tf)
}
