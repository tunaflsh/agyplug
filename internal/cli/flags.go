package cli

import (
	"fmt"
	"strings"
)

type flagDef struct {
	isBool   bool
	boolPtr  *bool
	strPtr   *string
	canonical string
}

type flagParser struct {
	defs map[string]flagDef
}

func newFlagParser() *flagParser {
	return &flagParser{defs: make(map[string]flagDef)}
}

func (p *flagParser) Bool(dst *bool, names ...string) {
	if len(names) == 0 {
		return
	}
	def := flagDef{isBool: true, boolPtr: dst, canonical: names[0]}
	for _, n := range names {
		p.defs[n] = def
	}
}

func (p *flagParser) String(dst *string, names ...string) {
	if len(names) == 0 {
		return
	}
	def := flagDef{isBool: false, strPtr: dst, canonical: names[0]}
	for _, n := range names {
		p.defs[n] = def
	}
}

// Parse parses interleaved flags and positional arguments.
func (p *flagParser) Parse(args []string) ([]string, error) {
	var pos []string
	stopFlags := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if stopFlags {
			pos = append(pos, arg)
			continue
		}
		if arg == "--" {
			stopFlags = true
			continue
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			pos = append(pos, arg)
			continue
		}

		name := arg
		hasEq := false
		eqVal := ""
		if eq := strings.IndexByte(arg, '='); eq >= 0 {
			name = arg[:eq]
			eqVal = arg[eq+1:]
			hasEq = true
		}

		def, ok := p.defs[name]
		if !ok {
			return nil, fmt.Errorf("unknown flag %q", name)
		}

		if def.isBool {
			if hasEq {
				switch strings.ToLower(eqVal) {
				case "1", "true", "yes":
					*def.boolPtr = true
				case "0", "false", "no":
					*def.boolPtr = false
				default:
					return nil, fmt.Errorf("invalid boolean value %q for %s", eqVal, name)
				}
			} else {
				*def.boolPtr = true
			}
			continue
		}

		if hasEq {
			*def.strPtr = eqVal
			continue
		}
		if i+1 >= len(args) {
			return nil, fmt.Errorf("flag %s requires a value", name)
		}
		i++
		*def.strPtr = args[i]
	}

	return pos, nil
}
