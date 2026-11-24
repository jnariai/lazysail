package main

import (
	"fmt"
	"strings"

	"github.com/jnariai/lazysail/internal/laravel"
	"github.com/jnariai/lazysail/internal/sites"
	"github.com/jnariai/lazysail/internal/state"
)

// printNextSteps is for projects that aren't Sail: lazysail only prints
// what to change there.
func printNextSteps(p *laravel.Project, site state.Site) {
	steps := sites.NextSteps(p, site)
	fmt.Println()
	if len(steps) == 0 {
		fmt.Printf("✓ %s is already configured for https://%s\n", p.Name(), site.Domain())
		return
	}
	fmt.Printf("Manual changes for %s (not a Sail project, so lazysail doesn't edit it):\n\n", tildify(p.Dir))
	printSteps(steps)
	fmt.Println("  Then restart your containers and the Vite dev server.")
}

func printSteps(steps []sites.Step) {
	for i, s := range steps {
		fmt.Printf("  %d. %s:\n", i+1, s.Title)
		for _, line := range strings.Split(s.Body, "\n") {
			fmt.Println("       " + line)
		}
		fmt.Println()
	}
}
