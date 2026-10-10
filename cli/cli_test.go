package cli

import (
	"flag"
	"strings"
	"testing"
)

func TestParseArgsAnywhere(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	at := fs.String("at", "", "")
	all := fs.Bool("all", false, "")
	var phones Strings
	fs.Var(&phones, "phone", "")
	words, err := ParseArgs(fs, []string{"Lunch", "with", "--at", "mon 1pm", "Ali", "--all", "--phone", "a", "--phone=b", "--", "--literal"})
	if err != nil || strings.Join(words, " ") != "Lunch with Ali --literal" || *at != "mon 1pm" || !*all || len(phones) != 2 {
		t.Fatalf("%q %v %q %v %v", words, err, *at, *all, phones)
	}
}
