package cli

import "strings"

// Starter describes a choice for the owner. Listing it does not create a repository.
type Starter struct {
	ProjectType string `json:"project_type"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Purpose     string `json:"purpose"`
}

var starters = []Starter{
	{"app", "Gas", "https://github.com/backbar-dev/gas", "Build an app where people enter and update records, such as room bookings."},
	{"site", "Block", "https://github.com/backbar-dev/block", "Publish pages people read, such as a club handbook or event calendar."},
	{"server", "Theatre", "https://github.com/backbar-dev/theatre", "Set up a server to host apps and sites. You can try an app locally first."},
}

const newServerGuide = `Setting up a new server on a Mac? Start with Theatre’s guide.
It lists what you need and walks you through each step.
https://github.com/backbar-dev/theatre/blob/main/SETTING-UP.md`

const firstTask = `For an app, try this prompt with Claude or another coding assistant.

"Read the README and AGENTS.md at https://github.com/backbar-dev/gas.
Our club hires out a room. Ask me how we handle overlapping bookings.
Help me create my own copy. Show me a local example with two fictional
groups and let me reopen both saved requests. Keep it on my computer."`

func startingSteps() []string {
	steps := []string{"What would you like to do?"}
	for _, s := range starters {
		steps = append(steps, s.Name+" — "+s.Purpose+"\n"+s.URL)
	}
	return append(steps,
		firstTask,
		newServerGuide,
		"For an app or site, open the template on GitHub and select Use this template, then Create a new repository.",
		"Clone your own repository into a fresh folder. If cloning Theatre yourself, include --recurse-submodules.",
		"In your app or site folder, run backbar guide and preview setup with backbar init --plan.")
}

func startingGuide() string { return strings.Join(startingSteps(), "\n\n") }
