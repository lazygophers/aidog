package platform

import (
	"encoding/json"
	"errors"
	"fmt"

	"gopkg.in/yaml.v3"
)

// ShareParse reads a shared platform (YAML or JSON text).
func ShareParse(text string) (SharePlatform, error) {
	var out SharePlatform
	parse := func() error {
		var doc any
		if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
			return err
		}
		b, err := json.Marshal(doc)
		if err != nil {
			return err
		}
		v, _ := jsonValue(string(b))
		return Decode(v, &out)
	}
	if err := parse(); err != nil {
		return out, fmt.Errorf("not a valid aidog platform share: %w", err)
	}
	if out.Version == 0 {
		return out, errors.New("missing aidog_platform_share marker")
	}
	return out, nil
}
