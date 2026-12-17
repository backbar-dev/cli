package cli

import "strings"

// Origins select reading material only. They never change the detected kind,
// command capabilities, or the checks run by the repository.
func originTopic(origin string) string {
	for _, prefix := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
		if name, ok := strings.CutPrefix(origin, prefix); ok {
			return componentTopics[strings.TrimSuffix(strings.TrimSuffix(name, "/"), ".git")]
		}
	}
	return ""
}

const learn = `

Record the user action, version and observed outcome in the existing item.
Run backbar guide engineering for the shared workflow and examples.`

const maintain = `

Use the component's own build and review instructions. Verify the change
in a consumer.` + learn
