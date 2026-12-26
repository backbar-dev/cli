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
	{"app", "Gas", gasURL, "Build an app where people enter and update records, such as room bookings."},
	{"site", "Block", blockURL, "Publish pages people read, such as a club handbook or event calendar."},
	{"server", "Theatre", theatreURL, "Set up a server to host apps and sites. You can try an app locally first."},
}

const newServerGuide = `Setting up a new server from macOS or Linux? Start with Theatre’s guide.
It lists what you need and walks you through each step.
` + theatreURL + `/blob/main/SETTING-UP.md`

const existingImage = `If you already have a container image, look for the author's backbar.yaml.
If the author supplies no file, run backbar declare --help for a local
image. Check which folders the app writes to and save the reviewed draft
as backbar.yaml. Run backbar lint in the folder containing the file.
If the app is running, ask the operator to check the existing data
volumes and backup settings before switching.`

const firstTask = `For a new Gas app, try this prompt with Claude or another coding assistant.

"Read the README and AGENTS.md at ` + gasURL + `.
Our club hires out a room. Ask me how we handle overlapping bookings.
Help me create my own copy. Show me a local example with two fictional
groups and let me reopen both saved requests. Keep it on my computer."`

func startingSteps() []string {
	steps := []string{"What would you like to do?"}
	for _, s := range starters {
		steps = append(steps, s.Name+" — "+s.Purpose+"\n"+s.URL)
	}
	return append(steps,
		existingImage,
		firstTask,
		newServerGuide,
		"For a new app or site, open the template on GitHub and select Use this template, then Create a new repository.",
		"Clone your own repository into a fresh folder. If cloning Theatre yourself, include --recurse-submodules.",
		"In your app or site folder, run backbar guide and preview setup with backbar init --plan.")
}

func startingGuide() string { return strings.Join(startingSteps(), "\n\n") }
