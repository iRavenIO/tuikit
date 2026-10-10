// Package cli holds what the tools' commands share.
package cli

import (
	"flag"
	"io"
	"strings"
)

// ParseArgs reads flags wherever they stand, so "add Lunch with Ali --at
// mon 1pm" works as well as the usual order. The words that are not flags
// are returned.
func ParseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var flags, words []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, _, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if !strings.HasPrefix(arg, "-") || arg == "-" || fs.Lookup(name) == nil {
			if arg == "--" {
				words = append(words, args[i+1:]...)
				break
			}
			words = append(words, arg)
			continue
		}
		flags = append(flags, arg)
		if _, isBool := fs.Lookup(name).Value.(interface{ IsBoolFlag() bool }); !isBool && !hasValue && i+1 < len(args) {
			flags = append(flags, args[i+1])
			i++
		}
	}
	if err := fs.Parse(flags); err != nil {
		return nil, err
	}
	return words, nil
}

// Strings is a flag that can be given more than once (--phone A --phone B).
type Strings []string

func (s *Strings) String() string     { return strings.Join(*s, ", ") }
func (s *Strings) Set(v string) error { *s = append(*s, v); return nil }
