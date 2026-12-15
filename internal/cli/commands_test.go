package cli

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Help is the first thing anyone reads, so every command says what it does in
// words a person would use, and shows one real command line. A Short that
// restates the flag or says "manage" tells the reader nothing.
func TestEveryCommandHasAPlainShortAndAnExample(t *testing.T) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		name := c.CommandPath()
		if c.Short == "" {
			t.Errorf("%s has no Short line", name)
		} else {
			if len(c.Short) > 76 {
				t.Errorf("%s Short is %d characters, too long for one help column: %q", name, len(c.Short), c.Short)
			}
			if strings.Contains(strings.ToLower(c.Short), "manage") {
				t.Errorf("%s Short says \"manage\", which describes nothing: %q", name, c.Short)
			}
			if strings.HasSuffix(c.Short, ".") {
				t.Errorf("%s Short ends in a full stop, like every other line does not: %q", name, c.Short)
			}
		}
		if c.Example == "" {
			t.Errorf("%s has no Example, so the only way to learn its flags is the flag list", name)
		} else if !strings.Contains(c.Example, "omniharness") {
			t.Errorf("%s Example is not a command line: %q", name, c.Example)
		}
		for _, sub := range c.Commands() {
			if sub.Name() == "help" || sub.Name() == "completion" {
				continue
			}
			walk(sub)
		}
	}
	walk(NewRootCmd())
}

// A flag whose help text repeats its own name teaches nothing. This was true of
// several before this pass ("task prompt", "loopback port").
func TestFlagsDoNotMerelyRestateTheirNames(t *testing.T) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		c.Flags().VisitAll(func(f *pflag.Flag) {
			if f.Usage == "" {
				t.Errorf("%s --%s has no help", c.CommandPath(), f.Name)
			}
			if strings.EqualFold(strings.ReplaceAll(f.Usage, "-", " "), strings.ReplaceAll(f.Name, "-", " ")) {
				t.Errorf("%s --%s only repeats its name: %q", c.CommandPath(), f.Name, f.Usage)
			}
		})
		for _, sub := range c.Commands() {
			if sub.Name() == "help" || sub.Name() == "completion" {
				continue
			}
			walk(sub)
		}
	}
	walk(NewRootCmd())
}
