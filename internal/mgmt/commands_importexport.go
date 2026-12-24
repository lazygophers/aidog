package mgmt

// Import and export commands (ticket 35). export_to_file stays forbidden here (commands.go);
// the desktop shell calls importexport.ExportToFile.

import (
	"errors"
	"fmt"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/importexport"
	"github.com/lazygophers/aidog/internal/platform"
)

// ConflictDecision is ConflictDecision as serde reads it.
type ConflictDecision struct {
	Scope    string `json:"scope" serde:"req"`
	Key      string `json:"key" serde:"req"`
	Decision any    `json:"decision" serde:"req"`
}

// tagged reads the internally tagged enum Decision.
func tagged(v any) (kind, newKey string, err error) {
	o, ok := v.(map[string]any)
	if !ok {
		msg := platform.Decode(v, new(bool)).Error()
		got, _, _ := strings.Cut(msg, ", expected ")
		return "", "", errors.New(got + ", expected internally tagged enum Decision")
	}
	tag, ok := o["kind"]
	if !ok {
		return "", "", errors.New("missing field `kind`")
	}
	if err := platform.Decode(tag, &kind); err != nil {
		return "", "", err
	}
	switch kind {
	case "overwrite", "skip":
	case "rename":
		v, ok := o["new_key"]
		if !ok {
			return "", "", errors.New("missing field `new_key`")
		}
		err = platform.Decode(v, &newKey)
	default:
		err = fmt.Errorf("unknown variant `%s`, expected one of `overwrite`, `skip`, `rename`", kind)
	}
	return kind, newKey, err
}

func decisionsArg(args any) ([]importexport.Decision, error) {
	list, err := argument[[]ConflictDecision](args, "decisions")
	if err != nil {
		return nil, err
	}
	out := []importexport.Decision{}
	for _, d := range list {
		kind, newKey, err := tagged(d.Decision)
		if err != nil {
			return nil, badArg("decisions", err.Error())
		}
		out = append(out, importexport.Decision{Scope: d.Scope, Key: d.Key, Kind: kind, NewKey: newKey})
	}
	return out, nil
}

// selectionArg is Option<Vec<(String, String)>>.
func selectionArg(args any) (importexport.Selection, error) {
	list, err := argument[*[]any](args, "selection")
	if err != nil || list == nil {
		return nil, err
	}
	sel := importexport.Selection{}
	for _, v := range *list {
		pair, ok := v.([]any)
		if !ok {
			msg := platform.Decode(v, new(bool)).Error()
			got, _, _ := strings.Cut(msg, ", expected ")
			return nil, badArg("selection", got+", expected a tuple of size 2")
		}
		if len(pair) != 2 {
			return nil, badArg("selection", fmt.Sprintf("invalid length %d, expected a tuple of size 2", len(pair)))
		}
		var key [2]string
		for i, x := range pair {
			if err := platform.Decode(x, &key[i]); err != nil {
				return nil, badArg("selection", err.Error())
			}
		}
		sel[key] = true
	}
	return sel, nil
}

func init() {
	domains = append(domains, func(d *db.DB) []Command {
		// foreign runs a ccswitch / sub2api import; group is used when autoGroup is on.
		foreign := func(source, group string) func(any) (any, error) {
			return func(args any) (any, error) {
				rows, err := argument[[]any](args, "platform_payload")
				if err != nil {
					return nil, err
				}
				decisions, err := decisionsArg(args)
				if err != nil {
					return nil, err
				}
				auto, err := argument[bool](args, "auto_group")
				if err != nil {
					return nil, err
				}
				attach := ""
				if auto {
					attach = group
				}
				return importexport.ImportPlatforms(d, source, rows, decisions, attach)
			}
		}
		return []Command{
			query("export_preview", with1("scopes", func(scopes []string) (any, error) { return importexport.ExportPreview(d, scopes) })),
			query("import_read_file", with1("path", func(path string) (any, error) { return importexport.PreviewFile(d, path) })),
			mutate("import_apply", func(args any) (any, error) {
				path, err := argument[string](args, "path")
				if err != nil {
					return nil, err
				}
				decisions, err := decisionsArg(args)
				if err != nil {
					return nil, err
				}
				sel, err := selectionArg(args)
				if err != nil {
					return nil, err
				}
				return importexport.ImportFile(d, path, decisions, sel)
			}),
			query("ccswitch_detect", with1("override_path", func(p *string) (any, error) { return importexport.Detect(p) })),
			query("ccswitch_read", with1("path", func(p *string) (any, error) { return importexport.Read(p) })),
			mutate("ccswitch_import", foreign("cc-switch-import", "cc-switch")),
			mutate("sub2api_import", foreign("sub2api-import", "sub2api")),
		}
	})
}
